package main

import (
	"os"
	"strings"
	"testing"
)

func TestHFTokenSaveLoadClear(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HF_TOKEN", "")
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "")

	if hfTokenConfigured() {
		t.Fatal("no token should be configured at the start")
	}
	if err := saveHFToken("hf_secret_123"); err != nil {
		t.Fatal(err)
	}
	if got := storedHFToken(); got != "hf_secret_123" {
		t.Errorf("stored token = %q", got)
	}
	if hfTokenSource() != "saved" || hfToken() != "hf_secret_123" {
		t.Errorf("source=%q token=%q", hfTokenSource(), hfToken())
	}
	info, err := os.Stat(hfTokenPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("token file mode = %v, want 0600", info.Mode().Perm())
	}
	if err := saveHFToken(""); err != nil {
		t.Fatal(err)
	}
	if hfTokenConfigured() || storedHFToken() != "" {
		t.Error("token should be cleared")
	}
}

func TestHFTokenPriority(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "hub-token")
	t.Setenv("HF_TOKEN", "env-token")

	if hfToken() != "env-token" || hfTokenSource() != "HF_TOKEN" {
		t.Fatalf("env priority wrong: %q %q", hfToken(), hfTokenSource())
	}
	if err := saveHFToken("saved-token"); err != nil {
		t.Fatal(err)
	}
	if hfToken() != "saved-token" || hfTokenSource() != "saved" {
		t.Fatalf("saved token must win: %q %q", hfToken(), hfTokenSource())
	}
	// The saved token is never written into config.json.
	cfgData, _ := os.ReadFile(getConfigPath())
	if len(cfgData) > 0 && strings.Contains(string(cfgData), "saved-token") {
		t.Error("the token leaked into config.json")
	}
}
