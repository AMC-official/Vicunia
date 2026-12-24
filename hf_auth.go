package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
)

// --- Hugging Face credentials ---
//
// Priority: a token saved in the app > HF_TOKEN > HUGGING_FACE_HUB_TOKEN.
//
// No OS keyring library is used (that would add a platform-specific
// dependency). The token is kept in its own file next to the config, readable
// only by the user (0600), and never written into config.json. Settings says
// this plainly. Tokens are never logged or returned by the API.

// hfTokenPath is the private file that holds the saved token.
func hfTokenPath() string {
	return filepath.Join(filepath.Dir(getConfigPath()), "hf_token")
}

// storedHFToken returns the token saved by the app ("" if none).
func storedHFToken() string {
	data, err := os.ReadFile(hfTokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// saveHFToken writes or clears the saved token. An empty token removes the
// file.
func saveHFToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		err := os.Remove(hfTokenPath())
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(hfTokenPath()), 0o700); err != nil {
		return fmt.Errorf("could not create the config folder: %w", err)
	}
	if err := os.WriteFile(hfTokenPath(), []byte(token+"\n"), 0o600); err != nil {
		return fmt.Errorf("could not save the token: %w", err)
	}
	if err := os.Chmod(hfTokenPath(), 0o600); err != nil {
		return err
	}
	return nil
}

// hfTokenSource names where the current token comes from: "saved", an
// environment variable name, or "".
func hfTokenSource() string {
	if storedHFToken() != "" {
		return "saved"
	}
	if v := strings.TrimSpace(os.Getenv("HF_TOKEN")); v != "" {
		return "HF_TOKEN"
	}
	if v := strings.TrimSpace(os.Getenv("HUGGING_FACE_HUB_TOKEN")); v != "" {
		return "HUGGING_FACE_HUB_TOKEN"
	}
	return ""
}

// hfTokenConfigured reports whether any token is available.
func hfTokenConfigured() bool { return hfTokenSource() != "" }

// newHFTokenInput is the masked Settings field for a new token.
func newHFTokenInput() textinput.Model {
	ti := textinput.New()
	ti.Placeholder = "paste a token to save"
	ti.EchoMode = textinput.EchoPassword
	ti.EchoCharacter = '•'
	ti.CharLimit = 512
	ti.Prompt = "┃ "
	return ti
}

// hfTokenStorageNote is shown in Settings, so the user knows where the token
// lives and that it is not in the OS keyring.
func hfTokenStorageNote() string {
	return "The token is saved in " + hfTokenPath() + " (only you can read it), not in the OS keyring. Env vars HF_TOKEN and HUGGING_FACE_HUB_TOKEN still work."
}
