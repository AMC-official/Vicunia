package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newExtraAPI(t *testing.T) (*apiServer, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	a := &apiServer{
		m:         model{backend: backendLlamaCpp, host: defaultHost, config: Config{LlamaCppModelsDir: dir}},
		hfJobs:    newHFJobStore(),
		approveCh: make(chan apiApproveReq, 1),
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return a, srv.URL
}

func doJSON(t *testing.T, method, url string, body interface{}) (int, map[string]interface{}) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAPIBackendsPayload(t *testing.T) {
	_, base := newExtraAPI(t)
	code, out := doJSON(t, "GET", base+"/backends", nil)
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if out["active"] != backendLlamaCpp {
		t.Errorf("active = %v", out["active"])
	}
	if _, ok := out["llama_server_running"]; !ok {
		t.Error("llama_server_running missing")
	}
}

func TestAPIBackendSwitchValidation(t *testing.T) {
	a, base := newExtraAPI(t)
	code, _ := doJSON(t, "POST", base+"/backend", map[string]string{"backend": "bogus"})
	if code != http.StatusBadRequest {
		t.Errorf("bad backend status = %d, want 400", code)
	}
	code, out := doJSON(t, "POST", base+"/backend", map[string]string{"backend": "llamacpp"})
	if code != 200 {
		t.Fatalf("switch status = %d: %v", code, out)
	}
	a.mu.Lock()
	got := a.m.backend
	a.mu.Unlock()
	if got != backendLlamaCpp {
		t.Errorf("backend = %q", got)
	}
}

func TestAPIConfigAcceptsLlamaCppBackend(t *testing.T) {
	a, base := newExtraAPI(t)
	code, out := doJSON(t, "POST", base+"/config", map[string]string{"backend": "llamacpp"})
	if code != 200 {
		t.Fatalf("status = %d: %v", code, out)
	}
	a.mu.Lock()
	got := a.m.backend
	a.mu.Unlock()
	if got != backendLlamaCpp {
		t.Errorf("backend = %q", got)
	}
}

func TestAPILlamaModelsAndDelete(t *testing.T) {
	a, base := newExtraAPI(t)
	a.mu.Lock()
	dir := a.m.config.LlamaCppModelsDir
	a.mu.Unlock()
	path := filepath.Join(dir, "tiny.gguf")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := doJSON(t, "GET", base+"/llamacpp/models", nil)
	if code != 200 {
		t.Fatalf("models status = %d", code)
	}
	models, _ := out["models"].([]interface{})
	if len(models) != 1 || models[0] != "tiny.gguf" {
		t.Errorf("models = %v", models)
	}

	code, _ = doJSON(t, "DELETE", base+"/llamacpp/model?model=..%2F..%2Fetc%2Fpasswd", nil)
	if code == 200 {
		t.Error("a traversal name must be refused")
	}
	code, _ = doJSON(t, "DELETE", base+"/llamacpp/model?model=tiny.gguf", nil)
	if code != 200 {
		t.Fatalf("delete status = %d", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the file should be gone")
	}
}

func TestAPIAuthNeverReturnsToken(t *testing.T) {
	t.Setenv("HF_TOKEN", "")
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "")
	_, base := newExtraAPI(t)
	secret := "hf_very_secret_value"
	code, _ := doJSON(t, "POST", base+"/hf/auth", map[string]string{"token": secret})
	if code != 200 {
		t.Fatalf("set token status = %d", code)
	}
	resp, err := http.Get(base + "/hf/auth")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), secret) {
		t.Error("the API returned the token")
	}
	var out map[string]interface{}
	json.Unmarshal(body, &out)
	if out["configured"] != true {
		t.Errorf("configured = %v", out["configured"])
	}
	code, _ = doJSON(t, "POST", base+"/hf/auth", map[string]bool{"clear": true})
	if code != 200 {
		t.Fatalf("clear token status = %d", code)
	}
	if hfTokenConfigured() {
		t.Error("the token should be cleared")
	}
}

func TestAPHFRepoAndDownload(t *testing.T) {
	data := []byte("tiny gguf payload")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	hfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/models/owner/repo":
			w.Write([]byte(`{"id":"owner/repo","sha":"abc","siblings":[{"rfilename":"tiny.gguf","size":` +
				itoa(len(data)) + `,"lfs":{"sha256":"` + hexSum + `"}}]}`))
		case strings.HasPrefix(r.URL.Path, "/owner/repo/resolve/main/"):
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer hfSrv.Close()
	oldBase := hfBaseURL
	hfBaseURL = hfSrv.URL
	defer func() { hfBaseURL = oldBase }()

	_, base := newExtraAPI(t)
	code, out := doJSON(t, "POST", base+"/hf/repo", map[string]string{"repo": "owner/repo"})
	if code != 200 {
		t.Fatalf("repo status = %d: %v", code, out)
	}
	files, _ := out["files"].([]interface{})
	if len(files) != 1 {
		t.Fatalf("files = %v", files)
	}

	dest := t.TempDir()
	code, out = doJSON(t, "POST", base+"/hf/download", map[string]interface{}{
		"repo": "owner/repo", "file": "tiny.gguf", "dest": dest, "to_ollama": false,
	})
	if code != 200 {
		t.Fatalf("download status = %d: %v", code, out)
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("no job id: %v", out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, out = doJSON(t, "GET", base+"/hf/status?id="+id, nil)
		if code != 200 {
			t.Fatalf("status = %d", code)
		}
		if out["finished"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download did not finish: %v", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if out["status"] != "done" {
		t.Errorf("job status = %v err=%v", out["status"], out["error"])
	}
	if _, err := os.Stat(filepath.Join(dest, "tiny.gguf")); err != nil {
		t.Error("the downloaded file is missing")
	}

	// A file that is not in the repository is refused.
	code, _ = doJSON(t, "POST", base+"/hf/download", map[string]interface{}{
		"repo": "owner/repo", "file": "other.gguf", "dest": dest,
	})
	if code != http.StatusBadRequest {
		t.Errorf("foreign file status = %d, want 400", code)
	}
}

func TestAPHFDownloadValidation(t *testing.T) {
	_, base := newExtraAPI(t)
	code, _ := doJSON(t, "POST", base+"/hf/download", map[string]interface{}{
		"repo": "not a repo", "file": "x.gguf", "dest": t.TempDir(),
	})
	if code != http.StatusBadRequest {
		t.Errorf("bad repo status = %d", code)
	}
	code, _ = doJSON(t, "POST", base+"/hf/download", map[string]interface{}{
		"repo": "owner/repo", "file": "x.gguf", "dest": "relative/path",
	})
	if code != http.StatusBadRequest {
		t.Errorf("relative dest status = %d", code)
	}
	code, _ = doJSON(t, "POST", base+"/hf/cancel?id=nope", nil)
	if code != http.StatusNotFound {
		t.Errorf("cancel unknown status = %d", code)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
