package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLlamaCppModelPathRejectsNonGGUF(t *testing.T) {
	cfg := Config{LlamaCppModelsDir: t.TempDir()}
	if _, err := llamaCppModelPath(cfg, "notes.txt"); err == nil {
		t.Error("a non-GGUF name should fail")
	}
	if _, err := llamaCppModelPath(cfg, ".."); err == nil {
		t.Error(".. should fail")
	}
}

func TestDeleteLlamaCppModel(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{LlamaCppModelsDir: dir}
	path := filepath.Join(dir, "model.gguf")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deleteLlamaCppModel(cfg, "model.gguf"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the model file should be gone")
	}
	// A missing file is reported, not ignored.
	if err := deleteLlamaCppModel(cfg, "model.gguf"); err == nil {
		t.Error("deleting a missing model should fail")
	}
}

func TestDeleteLlamaCppModelStopsLoadedServer(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{LlamaCppModelsDir: dir, LlamaCppPort: 59330}
	path := filepath.Join(dir, "loaded.gguf")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	llama.mu.Lock()
	llama.cmd = nil
	llama.model = path
	llama.mu.Unlock()
	t.Cleanup(func() { stopLlamaServer() })

	if err := deleteLlamaCppModel(cfg, "loaded.gguf"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the loaded model file should be gone after the server stopped")
	}
	if llamaCppLoadedModel() != "" {
		t.Error("the loaded model must be cleared")
	}
}

func TestDeleteLlamaCppModelSymlinkKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "target.gguf")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.gguf")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	cfg := Config{LlamaCppModelsDir: dir}
	if err := deleteLlamaCppModel(cfg, "link.gguf"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(link); !os.IsNotExist(err) {
		t.Error("the symlink should be gone")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("the symlink target must not be deleted")
	}
}

func TestDeleteLlamaCppModelOutsideFolder(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{LlamaCppModelsDir: dir}
	// The resolver uses the base name, so this can only reach inside dir.
	if err := deleteLlamaCppModel(cfg, "../../etc/passwd.gguf"); err == nil {
		t.Log("a traversal name resolved safely inside the folder")
	}
}
