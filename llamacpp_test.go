package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLlamaCppModelsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if got := llamacppModelsDir(Config{}); !strings.Contains(got, filepath.Join(".local", "share", "ollama-tui")) {
		t.Errorf("default dir = %q, want the Vicunia data folder", got)
	}
	custom := filepath.Join(home, "ggufs")
	if got := llamacppModelsDir(Config{LlamaCppModelsDir: custom}); got != custom {
		t.Errorf("configured dir = %q, want %q", got, custom)
	}
}

func TestListLlamaCppModels(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.gguf", "a.GGUF", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.gguf"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := listLlamaCppModels(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "a.GGUF" || got[1] != "b.gguf" {
		t.Errorf("models = %v, want [a.GGUF b.gguf]", got)
	}
}

func TestListLlamaCppModelsMissingDir(t *testing.T) {
	got, err := listLlamaCppModels(filepath.Join(t.TempDir(), "nope"))
	if err != nil || got != nil {
		t.Errorf("missing dir: got %v, %v; want nil, nil", got, err)
	}
}

func TestResolveLlamaCppModel(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{LlamaCppModelsDir: dir}
	got, err := resolveLlamaCppModel(cfg, "model.gguf")
	if err != nil || got != filepath.Join(dir, "model.gguf") {
		t.Errorf("got %q, %v", got, err)
	}
	// A name that tries to climb out is cut to its base name.
	got, err = resolveLlamaCppModel(cfg, "../../etc/passwd.gguf")
	if err != nil || got != filepath.Join(dir, "passwd.gguf") {
		t.Errorf("escape name resolved to %q, %v", got, err)
	}
}

func TestLlamaCppBaseURLAndArgs(t *testing.T) {
	cfg := Config{LlamaCppPort: 9099, LlamaCppCtx: 4096, LlamaCppGPULayers: 20}
	if got := llamacppBaseURL(cfg); got != "http://127.0.0.1:9099/v1" {
		t.Errorf("base URL = %q", got)
	}
	args := strings.Join(llamacppArgs(cfg, "/models/x.gguf"), " ")
	for _, want := range []string{"-m /models/x.gguf", "--port 9099", "--ctx-size 4096", "-ngl 20"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	// CPU only: no -ngl flag and the default port.
	plain := strings.Join(llamacppArgs(Config{}, "/m.gguf"), " ")
	if strings.Contains(plain, "-ngl") {
		t.Errorf("CPU args should not force GPU layers: %q", plain)
	}
	if !strings.Contains(plain, "--port 8080") {
		t.Errorf("default port missing: %q", plain)
	}
	// The Ollama context setting must not leak into llama.cpp.
	ollamaCtx := strings.Join(llamacppArgs(Config{NumCtx: 8192}, "/m.gguf"), " ")
	if strings.Contains(ollamaCtx, "--ctx-size") {
		t.Errorf("NumCtx changed the llama.cpp args: %q", ollamaCtx)
	}
}

func TestFindLlamaServerSavedPath(t *testing.T) {
	if got, err := findLlamaServer(Config{LlamaCppServerPath: "/opt/llama-server"}); err != nil || got != "/opt/llama-server" {
		t.Errorf("got %q, %v", got, err)
	}
}
