package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// --- Hugging Face: repository listing and GGUF discovery ---
//
// The Hub API is documented at https://huggingface.co/docs/hub/api. A model
// page is /api/models/{repo}. With blobs=true it also reports file sizes and
// LFS metadata (which carries the SHA-256 of big files such as GGUF).

var hfBaseURL = "https://huggingface.co"

// hfHTTPClient is used for the (short) metadata calls. Downloads use the
// request context for their deadline instead of a fixed client timeout.
var hfHTTPClient = &http.Client{}

// hfFile is one file inside a repository.
type hfFile struct {
	Path     string
	Size     int64  // 0 = unknown
	SHA256   string // from LFS metadata; "" = unknown
	Revision string // repository commit returned by the Hub API
}

// hfRepo is a model repository.
type hfRepo struct {
	ID       string
	Revision string // commit sha ("" = main)
	Files    []hfFile
}

// hfRepoJSON is the shape of GET /api/models/{repo}?blobs=true.
type hfRepoJSON struct {
	ID       string `json:"id"`
	SHA      string `json:"sha"`
	Siblings []struct {
		RFilename string `json:"rfilename"`
		Size      int64  `json:"size"`
		LFS       *struct {
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"lfs"`
	} `json:"siblings"`
}

// parseHFRepo reads the Hub API reply.
func parseHFRepo(data []byte) (hfRepo, error) {
	var raw hfRepoJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return hfRepo{}, fmt.Errorf("invalid Hugging Face reply: %w", err)
	}
	if strings.TrimSpace(raw.ID) == "" {
		return hfRepo{}, fmt.Errorf("repository not found")
	}
	repo := hfRepo{ID: raw.ID, Revision: raw.SHA}
	for _, s := range raw.Siblings {
		if strings.TrimSpace(s.RFilename) == "" {
			continue
		}
		f := hfFile{Path: s.RFilename, Size: s.Size, Revision: raw.SHA}
		if s.LFS != nil {
			f.SHA256 = strings.ToLower(strings.TrimSpace(s.LFS.SHA256))
			if f.Size == 0 {
				f.Size = s.LFS.Size
			}
		}
		repo.Files = append(repo.Files, f)
	}
	sort.Slice(repo.Files, func(i, j int) bool { return repo.Files[i].Path < repo.Files[j].Path })
	return repo, nil
}

// hfGGUFFiles returns the GGUF files of a repository. A repository can hold
// many; the caller must let the user pick one.
func hfGGUFFiles(repo hfRepo) []hfFile {
	var out []hfFile
	for _, f := range repo.Files {
		if strings.EqualFold(filepath.Ext(f.Path), ".gguf") {
			out = append(out, f)
		}
	}
	return out
}

// hfToken is the optional access token for gated repositories. Priority:
// saved token, HF_TOKEN, HUGGING_FACE_HUB_TOKEN (see hf_auth.go).
func hfToken() string {
	if v := storedHFToken(); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("HF_TOKEN")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("HUGGING_FACE_HUB_TOKEN"))
}

// validHFRepo checks a "owner/name" repository identifier.
func validHFRepo(repo string) bool {
	repo = strings.TrimSpace(repo)
	if strings.Count(repo, "/") != 1 {
		return false
	}
	for _, part := range strings.Split(repo, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for _, r := range part {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}

// fetchHFRepo loads the file list of a repository.
func fetchHFRepo(ctx context.Context, repoID, token string) (hfRepo, error) {
	repoID = strings.TrimSpace(repoID)
	if !validHFRepo(repoID) {
		return hfRepo{}, fmt.Errorf("enter a repository like owner/name")
	}
	u := hfBaseURL + "/api/models/" + hfEscapePath(repoID) + "?blobs=true"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return hfRepo{}, err
	}
	req.Header.Set("Accept", "application/json")
	setHFAuth(req, token)
	resp, err := hfHTTPClient.Do(req)
	if err != nil {
		return hfRepo{}, fmt.Errorf("could not reach huggingface.co: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return hfRepo{}, fmt.Errorf("this repository is gated: set HF_TOKEN to a token that can read it")
	case http.StatusNotFound:
		return hfRepo{}, fmt.Errorf("repository %s was not found", repoID)
	default:
		return hfRepo{}, fmt.Errorf("huggingface.co answered %s: %s", resp.Status, hfAPIError(body))
	}
	repo, err := parseHFRepo(body)
	if err != nil {
		return hfRepo{}, err
	}
	if repo.ID == "" {
		repo.ID = repoID
	}
	return repo, nil
}

// hfAPIError pulls a message out of an error reply when there is one.
func hfAPIError(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(body))
}

// hfEscapePath escapes each path segment, keeping the slashes.
func hfEscapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// hfResolveURL is the download URL of one file at one revision.
func hfResolveURL(repoID, revision, file string) string {
	if strings.TrimSpace(revision) == "" {
		revision = "main"
	}
	return hfBaseURL + "/" + hfEscapePath(strings.TrimSpace(repoID)) +
		"/resolve/" + url.PathEscape(revision) + "/" + hfEscapePath(file)
}

func setHFAuth(req *http.Request, token string) {
	if token == "" {
		token = hfToken()
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

// --- Hugging Face: streaming download with resume and verification ---

var hfDownloadClient = &http.Client{}

// downloadProgress is called while bytes arrive. total is the expected size
// (0 when unknown).
type downloadProgress func(done, total int64)

// hfDownloaded is the result of a completed download.
type hfDownloaded struct {
	Path     string
	Size     int64
	SHA256   string
	Verified bool // the SHA-256 matched the trusted metadata
}

// downloadHF downloads one file to destDir, streaming it to disk. It resumes
// a partial ".part" file when the server supports range requests, verifies
// the size and the SHA-256 when the repository gives them, and only then
// renames the file to its final name.
func downloadHF(ctx context.Context, repoID, revision string, f hfFile, destDir, token string, progress downloadProgress) (hfDownloaded, error) {
	if strings.TrimSpace(repoID) == "" || strings.TrimSpace(f.Path) == "" {
		return hfDownloaded{}, fmt.Errorf("missing repository or file name")
	}
	if strings.TrimSpace(revision) == "" {
		revision = f.Revision
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return hfDownloaded{}, fmt.Errorf("could not create %s: %w", destDir, err)
	}
	finalPath := filepath.Join(destDir, filepath.Base(f.Path))
	partPath := finalPath + ".part"

	// A known size lets us check the disk before we start.
	if f.Size > 0 {
		if free, err := freeSpaceFn(existingDir(destDir)); err == nil {
			if ok, need := enoughSpace(f.Size, free); !ok {
				return hfDownloaded{}, fmt.Errorf("not enough disk space: need %s, free %s", humanBytes(need), humanBytes(free))
			}
		}
	}

	offset := int64(0)
	if st, err := os.Stat(partPath); err == nil {
		offset = st.Size()
	}
	if f.Size > 0 && offset == f.Size {
		// A previous run may have finished writing but stopped before hashing
		// and renaming. Verify the complete partial file locally; requesting
		// bytes=f.Size- would normally receive HTTP 416 and strand the file.
		return finalizeHFDownload(partPath, finalPath, f)
	}
	if f.Size > 0 && offset > f.Size {
		// The partial file cannot belong to this revision/size. Start cleanly.
		if err := os.Truncate(partPath, 0); err != nil {
			return hfDownloaded{}, fmt.Errorf("could not reset the partial download: %w", err)
		}
		offset = 0
	}

	fh, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return hfDownloaded{}, fmt.Errorf("could not write %s: %w", partPath, err)
	}
	defer fh.Close()

	req, err := http.NewRequestWithContext(ctx, "GET", hfResolveURL(repoID, revision, f.Path), nil)
	if err != nil {
		return hfDownloaded{}, err
	}
	setHFAuth(req, token)
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := hfDownloadClient.Do(req)
	if err != nil {
		return hfDownloaded{}, fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		// The server ignored the range: start over.
		if offset > 0 {
			if err := fh.Truncate(0); err != nil {
				return hfDownloaded{}, err
			}
			if _, err := fh.Seek(0, io.SeekStart); err != nil {
				return hfDownloaded{}, err
			}
			offset = 0
		}
	case http.StatusPartialContent:
		if offset == 0 {
			return hfDownloaded{}, fmt.Errorf("server sent a partial reply without a range request")
		}
		if _, err := fh.Seek(offset, io.SeekStart); err != nil {
			return hfDownloaded{}, err
		}
	case http.StatusUnauthorized, http.StatusForbidden:
		return hfDownloaded{}, fmt.Errorf("this file is gated: set HF_TOKEN to a token that can read it")
	case http.StatusNotFound:
		return hfDownloaded{}, fmt.Errorf("file %s was not found", f.Path)
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return hfDownloaded{}, fmt.Errorf("huggingface.co answered %s: %s", resp.Status, hfAPIError(body))
	}

	total := f.Size
	if total == 0 && resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}

	buf := make([]byte, 128*1024)
	done := offset
	for {
		if ctx.Err() != nil {
			return hfDownloaded{}, ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := fh.Write(buf[:n]); werr != nil {
				return hfDownloaded{}, fmt.Errorf("could not write the download: %w", werr)
			}
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return hfDownloaded{}, fmt.Errorf("download interrupted: %w", rerr)
		}
	}
	if err := fh.Sync(); err != nil {
		return hfDownloaded{}, err
	}
	if err := fh.Close(); err != nil {
		return hfDownloaded{}, err
	}

	return finalizeHFDownload(partPath, finalPath, hfFile{Path: f.Path, Size: total, SHA256: f.SHA256})
}

// finalizeHFDownload verifies a completed .part file and atomically promotes
// it to the final name. It is also used when a previous run downloaded every
// byte but did not reach the verification/rename step.
func finalizeHFDownload(partPath, finalPath string, f hfFile) (hfDownloaded, error) {
	st, err := os.Stat(partPath)
	if err != nil {
		return hfDownloaded{}, err
	}
	if f.Size > 0 && st.Size() != f.Size {
		return hfDownloaded{}, fmt.Errorf("download is incomplete: got %d of %d bytes", st.Size(), f.Size)
	}
	sum, err := fileSHA256(partPath)
	if err != nil {
		return hfDownloaded{}, err
	}
	verified := false
	if f.SHA256 != "" {
		if !strings.EqualFold(sum, f.SHA256) {
			// A corrupt file must never look like a good one.
			_ = os.Remove(partPath)
			return hfDownloaded{}, fmt.Errorf("integrity check failed: sha256 %s, expected %s", sum, f.SHA256)
		}
		verified = true
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return hfDownloaded{}, err
	}
	return hfDownloaded{Path: finalPath, Size: st.Size(), SHA256: sum, Verified: verified}, nil
}

// fileSHA256 hashes a file without loading it into memory.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hfImportResult is the outcome of one download (and optional Ollama import).
type hfImportResult struct {
	Download      hfDownloaded
	Model         string // Ollama model name ("" for llama.cpp)
	SourceDeleted bool
}

// hfFetchAndImport is the one download+import path shared by the TUI and the
// HTTP API. It streams the file, verifies it, imports it into Ollama when
// toOllama is true, checks the registration, and only then removes the source
// (unless the user keeps it). onStatus reports import steps; it may be nil.
func hfFetchAndImport(ctx context.Context, cfg Config, host, repoID string, f hfFile, dest, token string, toOllama bool, progress downloadProgress, onStatus func(string)) (hfImportResult, error) {
	res, err := downloadHF(ctx, repoID, f.Revision, f, dest, token, progress)
	if err != nil {
		return hfImportResult{}, err
	}
	out := hfImportResult{Download: res}
	if !toOllama {
		return out, nil
	}
	model := ollamaModelNameFromFile(res.Path)
	exists, eerr := ollamaHasModel(ctx, host, model)
	if eerr != nil {
		return out, fmt.Errorf("Ollama is not reachable: %v. The GGUF is kept at %s", eerr, res.Path)
	}
	if exists {
		model = uniqueOllamaModelName(ctx, host, model)
	}
	if onStatus != nil {
		onStatus("Importing " + filepath.Base(res.Path) + " into Ollama as " + model + "...")
	}
	if _, ierr := importGGUFToOllama(ctx, host, model, res.Path); ierr != nil {
		return out, fmt.Errorf("import failed: %v. The GGUF is kept at %s", ierr, res.Path)
	}
	ok, verr := ollamaHasModel(ctx, host, model)
	if verr != nil || !ok {
		return out, fmt.Errorf("could not verify the Ollama model %s (it may not be registered). The GGUF is kept at %s", model, res.Path)
	}
	out.Model = model
	if !cfg.KeepDownloadedGGUF {
		// Only the exact file that was just verified is removed.
		if os.Remove(res.Path) == nil {
			out.SourceDeleted = true
		}
	}
	return out, nil
}

// --- GGUF import into Ollama ---

var ollamaNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ollamaModelNameFromFile derives an Ollama model name from a GGUF filename.
// Ollama permits lowercase letters, digits, '.', '_' and '-'. The original
// filename (with its .gguf extension) is kept where those rules permit it;
// other characters become '-'. An empty or unusable result gets a fixed name.
func ollamaModelNameFromFile(filename string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(filename)))
	if base == "" {
		return "vicunia-model"
	}
	// A name that is only punctuation plus ".gguf" would shrink to "gguf".
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	hasAlnum := false
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			hasAlnum = true
			break
		}
	}
	if !hasAlnum {
		return "vicunia-model"
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-._")
	// Collapse runs of dashes so the name stays readable.
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	if name == "" || !ollamaNameRe.MatchString(name) {
		return "vicunia-model"
	}
	if len(name) > 96 {
		name = strings.TrimRight(name[:96], "-._")
	}
	return name
}

// writeOllamaModelfile writes a temporary Modelfile that imports one GGUF.
// It returns the path; the caller removes it after the import.
func writeOllamaModelfile(ggufPath string) (string, error) {
	dir := filepath.Dir(ggufPath)
	f, err := os.CreateTemp(dir, "vicunia-modelfile-*.Modelfile")
	if err != nil {
		return "", fmt.Errorf("could not create a Modelfile next to the model: %w", err)
	}
	defer f.Close()
	// FROM ./name.gguf resolves next to the Modelfile.
	content := "FROM ./" + filepath.Base(ggufPath) + "\n"
	if _, err := f.WriteString(content); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// importGGUFToOllama asks the ollama CLI to create a model from a GGUF file.
// It uses the documented Modelfile mechanism, captures the output, and sets
// OLLAMA_HOST so it talks to the server this app uses.
func importGGUFToOllama(ctx context.Context, host, modelName, ggufPath string) (string, error) {
	path, err := exec.LookPath("ollama")
	if err != nil {
		return "", fmt.Errorf("the ollama command was not found in PATH")
	}
	modelfile, err := writeOllamaModelfile(ggufPath)
	if err != nil {
		return "", err
	}
	defer os.Remove(modelfile)

	cmd := exec.CommandContext(ctx, path, "create", modelName, "-f", modelfile)
	cmd.Dir = filepath.Dir(ggufPath)
	if strings.TrimSpace(host) != "" {
		cmd.Env = append(os.Environ(), "OLLAMA_HOST="+host)
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			return "", fmt.Errorf("ollama create failed: %w", err)
		}
		return text, fmt.Errorf("ollama create failed: %s", text)
	}
	return text, nil
}

// uniqueOllamaModelName returns base, or base with a number added before the
// extension, so an import never overwrites an existing model. It stops at the
// first free name and falls back to base when the server cannot be asked.
func uniqueOllamaModelName(ctx context.Context, host, base string) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i <= 50; i++ {
		cand := fmt.Sprintf("%s-%d", stem, i)
		if strings.EqualFold(ext, ".gguf") {
			cand += ext
		}
		ok, err := ollamaHasModel(ctx, host, cand)
		if err != nil {
			return base
		}
		if !ok {
			return cand
		}
	}
	return base
}

// ollamaHasModel reports whether the Ollama server lists a model (with or
// without the ":latest" tag).
func ollamaHasModel(ctx context.Context, host, name string) (bool, error) {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	if host == "" {
		host = defaultHost
	}
	req, err := http.NewRequestWithContext(ctx, "GET", host+"/api/tags", nil)
	if err != nil {
		return false, err
	}
	resp, err := hfHTTPClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("could not reach Ollama: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return false, fmt.Errorf("Ollama answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var tags OllamaTags
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return false, err
	}
	want := name
	if !strings.Contains(want, ":") {
		want += ":latest"
	}
	for _, m := range tags.Models {
		if m.Name == name || m.Name == want {
			return true, nil
		}
	}
	return false, nil
}
