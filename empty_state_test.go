package main

import (
	"strings"
	"testing"
)

// The llama.cpp empty-state note belongs to the model screen only: it must
// not show under the chat input, and it must follow the llama.cpp list.
func TestLlamaCppEmptyStateOnlyOnModelScreen(t *testing.T) {
	const note = "No llama.cpp models yet - press Ctrl+E to download a GGUF."

	m := screenFitModel(100, 30)
	m.backend = backendLlamaCpp
	next, _ := m.Update(noModelsMsg{})
	m = next.(model)

	if m.state != stateSelectModel {
		t.Fatalf("state = %v, want the model screen", m.state)
	}
	if strings.Contains(m.statusMsg, "llama.cpp") {
		t.Errorf("status message %q would also show under the chat input", m.statusMsg)
	}
	if !strings.Contains(m.View(), note) {
		t.Errorf("model screen does not show %q:\n%s", note, m.View())
	}

	// One model: the note goes away.
	m.models = []string{"tiny.gguf"}
	if strings.Contains(m.View(), note) {
		t.Error("model screen still shows the empty state with a model")
	}

	// Another backend: the llama.cpp note must not appear.
	o := screenFitModel(100, 30)
	o.backend = backendOllama
	next, _ = o.Update(noModelsMsg{})
	o = next.(model)
	if strings.Contains(o.View(), note) {
		t.Error("Ollama model screen shows the llama.cpp note")
	}

	// The chat screen: never, whatever the status message is.
	m.models = nil
	m.cursor = 0
	m.state = stateChat
	if strings.Contains(m.statusView(), note) {
		t.Error("chat status area shows the llama.cpp note")
	}
}
