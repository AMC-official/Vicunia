package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidHFRepo(t *testing.T) {
	good := []string{"owner/model", "TheBloke/Llama-2-7B-GGUF", "meta-llama/Llama-3.1-8B-Instruct"}
	for _, r := range good {
		if !validHFRepo(r) {
			t.Errorf("%q should be valid", r)
		}
	}
	bad := []string{"", "model", "a/b/c", "owner//name", "../x", "owner/na me"}
	for _, r := range bad {
		if validHFRepo(r) {
			t.Errorf("%q should be invalid", r)
		}
	}
}

func TestParseHFRepoAndGGUF(t *testing.T) {
	body := `{
		"id": "owner/repo",
		"sha": "abc123",
		"siblings": [
			{"rfilename": "README.md", "size": 20},
			{"rfilename": "model-q4.gguf", "size": 100, "lfs": {"sha256": "ABC", "size": 100}},
			{"rfilename": "model-q8.GGUF", "size": 200},
			{"rfilename": "config.json", "size": 10}
		]
	}`
	repo, err := parseHFRepo([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if repo.ID != "owner/repo" || repo.Revision != "abc123" {
		t.Errorf("repo = %+v", repo)
	}
	gguf := hfGGUFFiles(repo)
	if len(gguf) != 2 {
		t.Fatalf("gguf files = %d, want 2", len(gguf))
	}
	if gguf[0].Path != "model-q4.gguf" || gguf[0].SHA256 != "abc" || gguf[0].Size != 100 || gguf[0].Revision != "abc123" {
		t.Errorf("first gguf = %+v", gguf[0])
	}
}

func TestHFResolveURL(t *testing.T) {
	got := hfResolveURL("owner/repo", "", "sub/model gguf.gguf")
	want := "https://huggingface.co/owner/repo/resolve/main/sub/model%20gguf.gguf"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestOllamaModelNameFromFile(t *testing.T) {
	cases := map[string]string{
		"Meta-Llama-3-8B.Q4_K_M.gguf": "meta-llama-3-8b.q4_k_m.gguf",
		"tiny.gguf":                   "tiny.gguf",
		"weird name!.gguf":            "weird-name-.gguf",
		"!!!.gguf":                    "vicunia-model",
		"":                            "vicunia-model",
	}
	for in, want := range cases {
		if got := ollamaModelNameFromFile(in); got != want {
			t.Errorf("ollamaModelNameFromFile(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDownloadHF(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	data := []byte("GGUF test payload that is streamed to disk")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	var gotRange string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/owner/repo/resolve/main/model.gguf" {
			http.NotFound(w, r)
			return
		}
		gotRange = r.Header.Get("Range")
		if gotRange != "" {
			start := 0
			if _, err := fmtSscanfRange(gotRange, &start); err == nil {
				w.Header().Set("Content-Range", "bytes "+gotRange[6:])
				w.WriteHeader(http.StatusPartialContent)
				w.Write(data[start:])
				return
			}
		}
		w.Write(data)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	dir := t.TempDir()
	file := hfFile{Path: "model.gguf", Size: int64(len(data)), SHA256: hexSum}
	var lastDone int64
	res, err := downloadHF(context.Background(), "owner/repo", "", file, dir, "", func(done, total int64) {
		lastDone = done
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified || res.SHA256 != hexSum {
		t.Errorf("result = %+v", res)
	}
	if lastDone != int64(len(data)) {
		t.Errorf("progress last = %d, want %d", lastDone, len(data))
	}
	got, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Errorf("downloaded content mismatch")
	}
	if gotRange != "" {
		t.Errorf("unexpected range request on a fresh download: %q", gotRange)
	}
}

func TestDownloadHFResumes(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	data := []byte("0123456789ABCDEF")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	rangeSeen := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rh := r.Header.Get("Range"); rh != "" {
			rangeSeen = true
			start := 0
			fmtSscanfRange(rh, &start)
			w.Header().Set("Content-Range", "bytes "+rh[6:])
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[start:])
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	dir := t.TempDir()
	part := filepath.Join(dir, "model.gguf.part")
	if err := os.WriteFile(part, data[:6], 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := downloadHF(context.Background(), "owner/repo", "", hfFile{Path: "model.gguf", Size: int64(len(data)), SHA256: hexSum}, dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !rangeSeen {
		t.Error("expected a range request for the partial file")
	}
	got, _ := os.ReadFile(res.Path)
	if string(got) != string(data) {
		t.Errorf("resumed content = %q, want %q", got, data)
	}
}

func TestDownloadHFIntegrityFailure(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	data := []byte("payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	dir := t.TempDir()
	_, err := downloadHF(context.Background(), "owner/repo", "", hfFile{Path: "model.gguf", Size: int64(len(data)), SHA256: strings.Repeat("0", 64)}, dir, "", nil)
	if err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("expected an integrity error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "model.gguf")); !os.IsNotExist(err) {
		t.Error("a corrupt file must not be kept under its final name")
	}
}

func TestDownloadHFNotFound(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL
	_, err := downloadHF(context.Background(), "owner/repo", "", hfFile{Path: "missing.gguf"}, t.TempDir(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found, got %v", err)
	}
}

// fmtSscanfRange reads "bytes=6-" into start.
func fmtSscanfRange(h string, start *int) (int, error) {
	h = strings.TrimPrefix(h, "bytes=")
	h = strings.TrimSuffix(h, "-")
	if h == "" {
		return 0, nil
	}
	n := 0
	for _, r := range h {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	*start = n
	return 1, nil
}

func TestDownloadHFUsesRepositoryRevision(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	data := []byte("revision-pinned GGUF")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/owner/repo/resolve/commit-sha/model.gguf" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	_, err := downloadHF(context.Background(), "owner/repo", "", hfFile{
		Path: "model.gguf", Size: int64(len(data)), Revision: "commit-sha",
	}, t.TempDir(), "", nil)
	if err != nil {
		t.Fatalf("revision-pinned download failed: %v", err)
	}
}

func TestDownloadHFFinalizesCompletePartialWithoutRangeRequest(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	data := []byte("already-complete partial file")
	sum := sha256.Sum256(data)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Write(data)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	dir := t.TempDir()
	part := filepath.Join(dir, "model.gguf.part")
	if err := os.WriteFile(part, data, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := downloadHF(context.Background(), "owner/repo", "", hfFile{
		Path: "model.gguf", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	}, dir, "", nil)
	if err != nil {
		t.Fatalf("finalizing complete partial file: %v", err)
	}
	if requests != 0 {
		t.Fatalf("made %d network requests; complete partial should be verified locally", requests)
	}
	if !res.Verified || res.Size != int64(len(data)) {
		t.Fatalf("result = %+v", res)
	}
}
