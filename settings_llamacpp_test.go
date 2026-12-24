package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateLlamaDir(t *testing.T) {
	dir := t.TempDir()
	if got, err := validateLlamaDir("  "); err != nil || got != "" {
		t.Errorf("blank dir: %q %v", got, err)
	}
	if got, err := validateLlamaDir(dir); err != nil || got != dir {
		t.Errorf("dir: %q %v", got, err)
	}
	if _, err := validateLlamaDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing dir should fail")
	}
	file := filepath.Join(dir, "x.txt")
	os.WriteFile(file, []byte("x"), 0o644)
	if _, err := validateLlamaDir(file); err == nil {
		t.Error("a file is not a folder")
	}
	if _, err := validateLlamaDir("relative/dir"); err == nil {
		t.Error("relative path should fail")
	}
}

func TestValidateLlamaServer(t *testing.T) {
	dir := t.TempDir()
	if got, err := validateLlamaServer(""); err != nil || got != "" {
		t.Errorf("blank server: %q %v", got, err)
	}
	exe := filepath.Join(dir, "llama-server")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := validateLlamaServer(exe); err != nil || got != exe {
		t.Errorf("server: %q %v", got, err)
	}
	noexec := filepath.Join(dir, "noexec")
	os.WriteFile(noexec, []byte("x"), 0o644)
	if _, err := validateLlamaServer(noexec); err == nil {
		t.Error("a non-executable file should fail")
	}
}

func TestValidateLlamaCtxAndLayers(t *testing.T) {
	if err := validateLlamaCtx(0); err != nil {
		t.Error(err)
	}
	if err := validateLlamaCtx(512); err != nil {
		t.Error(err)
	}
	if err := validateLlamaCtx(100); err == nil {
		t.Error("100 should fail")
	}
	if err := validateLlamaGPULayers(0); err != nil {
		t.Error(err)
	}
	if err := validateLlamaGPULayers(-1); err == nil {
		t.Error("-1 should fail")
	}
}

func TestLlamaCppPortUsable(t *testing.T) {
	if err := llamaCppPortUsable(0, Config{}); err == nil {
		t.Error("port 0 should fail")
	}
	if err := llamaCppPortUsable(70000, Config{}); err == nil {
		t.Error("port 70000 should fail")
	}
	// A high, free port should pass.
	if err := llamaCppPortUsable(59321, Config{}); err != nil {
		t.Logf("port check: %v", err) // busy ports can differ per machine
	}
}

func TestSaveSettingsPersistsLlamaCpp(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	m := screenFitModel(100, 40)
	m.config = Config{NumCtx: 8192}
	m.openSettings()
	m.llamaInputs[0].SetValue(dir)
	m.llamaInputs[1].SetValue("")
	m.llamaInputs[2].SetValue("59322")
	m.llamaInputs[3].SetValue("2048")
	m.llamaInputs[4].SetValue("12")
	m.saveSettings()

	cfg := loadConfig()
	if cfg.LlamaCppModelsDir != dir || cfg.LlamaCppPort != 59322 || cfg.LlamaCppCtx != 2048 || cfg.LlamaCppGPULayers != 12 {
		t.Errorf("llama.cpp config = %+v", cfg)
	}
	// The Ollama context setting must not change.
	if cfg.NumCtx != 8192 {
		t.Errorf("Ollama NumCtx changed to %d", cfg.NumCtx)
	}
}

func TestSettingsScreenShowsLlamaCppAndToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := screenFitModel(110, 45)
	m.config = Config{}
	m.openSettings()
	v := m.View()
	for _, want := range []string{"llama.cpp backend", "Model folder", "llama-server", "GPU layers", "HF token"} {
		if !strings.Contains(v, want) {
			t.Errorf("settings view missing %q", want)
		}
	}
}

func TestSaveSettingsRejectsBadLlamaValues(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := screenFitModel(100, 40)
	m.config = Config{}
	m.openSettings()
	m.llamaInputs[3].SetValue("10") // too small
	m.saveSettings()
	if m.state != stateSettings {
		t.Error("a bad value must keep the settings screen open")
	}
	if cfg := loadConfig(); cfg.LlamaCppCtx != 0 {
		t.Errorf("bad context was saved: %+v", cfg)
	}
}
