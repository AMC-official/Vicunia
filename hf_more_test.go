package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadSourcesByBackend(t *testing.T) {
	ollama := model{backend: backendOllama}
	src := ollama.downloadSources()
	if len(src) != 2 || src[0] != sourceOllamaLibrary || src[1] != sourceHuggingFace {
		t.Errorf("ollama sources = %v", src)
	}
	llama := model{backend: backendLlamaCpp}
	src = llama.downloadSources()
	if len(src) != 1 || src[0] != sourceHuggingFace {
		t.Errorf("llama.cpp sources = %v", src)
	}
	cloud := model{backend: backendOpenRouter}
	if len(cloud.downloadSources()) != 0 || cloud.canDownloadModels() {
		t.Errorf("cloud should not offer download sources")
	}
}

func TestCtrlEOnLlamaCppOpensHuggingFace(t *testing.T) {
	m := model{state: stateSelectModel, backend: backendLlamaCpp, width: 100, height: 30}
	m.hf = newHFSession()
	next, _ := m.Update(keyMsg("ctrl+e"))
	got := next.(model)
	if got.state != stateHF || got.hf.phase != hfRepoInput {
		t.Fatalf("state=%v phase=%v, want the Hugging Face repo prompt", got.state, got.hf.phase)
	}
}

func TestWriteOllamaModelfile(t *testing.T) {
	dir := t.TempDir()
	gguf := filepath.Join(dir, "model.gguf")
	if err := os.WriteFile(gguf, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := writeOllamaModelfile(gguf)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	if filepath.Dir(path) != dir {
		t.Errorf("Modelfile written to %s, want %s", filepath.Dir(path), dir)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "FROM ./model.gguf" {
		t.Errorf("Modelfile = %q", data)
	}
}

func TestFetchHFRepoGated(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	hfBaseURL = srv.URL
	_, err := fetchHFRepo(context.Background(), "owner/repo", "")
	if err == nil || !strings.Contains(err.Error(), "gated") {
		t.Fatalf("expected a gated-repo error, got %v", err)
	}
}

func TestFetchHFRepoOK(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models/owner/repo" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"id":"owner/repo","sha":"s","siblings":[{"rfilename":"a.gguf","size":1}]}`))
	}))
	defer srv.Close()
	hfBaseURL = srv.URL
	repo, err := fetchHFRepo(context.Background(), "owner/repo", "")
	if err != nil {
		t.Fatal(err)
	}
	if repo.ID != "owner/repo" || len(hfGGUFFiles(repo)) != 1 {
		t.Errorf("repo = %+v", repo)
	}
}

func TestUniqueOllamaModelName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"models":[{"name":"model.gguf:latest"},{"name":"model-2.gguf:latest"}]}`))
	}))
	defer srv.Close()
	got := uniqueOllamaModelName(context.Background(), srv.URL, "model.gguf")
	if got != "model-3.gguf" {
		t.Errorf("unique name = %q, want model-3.gguf", got)
	}
}

func TestDownloadHFCancel(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()
	chunk := make([]byte, 4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 50; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	_, err := downloadHF(ctx, "owner/repo", "", hfFile{Path: "slow.gguf"}, dir, "", func(done, total int64) {
		if done > 0 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("a cancelled download should return an error")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "slow.gguf")); !os.IsNotExist(statErr) {
		t.Error("a cancelled download must not leave a final file")
	}
}

func TestOllamaHasModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"models":[{"name":"tiny.gguf:latest"}]}`))
	}))
	defer srv.Close()
	ok, err := ollamaHasModel(context.Background(), srv.URL, "tiny.gguf")
	if err != nil || !ok {
		t.Errorf("ok=%v err=%v, want the model found", ok, err)
	}
	ok, err = ollamaHasModel(context.Background(), srv.URL, "other")
	if err != nil || ok {
		t.Errorf("ok=%v err=%v, want the model missing", ok, err)
	}
}

func TestHFJobCancellationRemainsCancelled(t *testing.T) {
	oldBase := hfBaseURL
	defer func() { hfBaseURL = oldBase }()

	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		flusher, _ := w.(http.Flusher)
		for {
			if _, err := w.Write(make([]byte, 1024)); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(10 * time.Millisecond)
			select {
			case <-r.Context().Done():
				return
			default:
			}
		}
	}))
	defer srv.Close()
	hfBaseURL = srv.URL

	store := newHFJobStore()
	job, err := store.start(Config{}, defaultHost, "owner/repo", hfFile{Path: "model.gguf"}, t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	if !store.cancel(job.ID) {
		t.Fatal("cancel returned false for an active job")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if payload := job.payload(); payload["finished"] == true {
			if payload["status"] != "cancelled" || payload["error"] != "" {
				t.Fatalf("cancelled job payload = %#v", payload)
			}
			if store.cancel(job.ID) {
				t.Fatal("cancel returned true for a finished job")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cancelled job did not finish")
}
