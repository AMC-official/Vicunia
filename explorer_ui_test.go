package main

import (
	"strings"
	"testing"
)

func TestExplorerSearchAndEscBack(t *testing.T) {
	fakeExplorerServer(t)
	m := model{state: stateSelectModel, host: "http://localhost:11434", width: 100, height: 30}
	m.expInput = newExplorerInput()

	next, _ := updateExplorer(t, m, keyMsg("ctrl+e"))
	m = next
	if m.state != stateDownloadSource {
		t.Fatalf("ctrl+e: state=%v, want the source chooser", m.state)
	}
	// The first source is the Ollama Library.
	next, cmd := updateExplorer(t, m, keyMsg("enter"))
	m = next
	m, _ = updateExplorer(t, m, runExplorerCmd(t, cmd))

	// "/" starts typing; typing a query and Enter reloads the list.
	next, _ = updateExplorer(t, m, keyMsg("/"))
	m = next
	if !m.expTyping {
		t.Fatal("slash did not start the search box")
	}
	for _, r := range "llama" {
		next, _ = updateExplorer(t, m, keyMsg(string(r)))
		m = next
	}
	next, cmd = updateExplorer(t, m, keyMsg("enter"))
	m = next
	if m.expQuery != "llama" || m.expPhase != expLoadingList {
		t.Fatalf("query=%q phase=%v, want llama + loading", m.expQuery, m.expPhase)
	}
	m, _ = updateExplorer(t, m, runExplorerCmd(t, cmd))
	if m.expPhase != expBrowse || len(m.expModels) != 2 {
		t.Fatalf("after search: phase=%v models=%d err=%q", m.expPhase, len(m.expModels), m.expErr)
	}

	// Esc from browse returns to the model screen.
	next, _ = updateExplorer(t, m, keyMsg("esc"))
	m = next
	if m.state != stateSelectModel {
		t.Fatalf("esc: state=%v, want model screen", m.state)
	}
}

func TestExplorerCloudBackendRefused(t *testing.T) {
	m := model{state: stateSelectModel, backend: backendOpenRouter, width: 100, height: 30}
	next, cmd := updateExplorer(t, m, keyMsg("ctrl+e"))
	m = next
	if m.state == stateExplorer {
		t.Fatalf("ctrl+e opened the explorer for a cloud backend (state=%v)", m.state)
	}
	_ = cmd
}

func TestExplorerTagBlockLines(t *testing.T) {
	blk := explorerTagBlock(explorerTag{Tag: "8b-instruct-q4_K_M", SizeStr: "4.9GB", Params: "8b", Quant: "Q4_K_M", Context: "8K"}, "llama3:8b-instruct-q4_K_M", 40)
	for _, want := range []string{"Name: llama3:8b-instruct-q4_K_M", "Parameters: /8b", "Quantization: /Q4_K_M", "Size: 4.9GB", "Context: 8K"} {
		if !strings.Contains(blk, want) {
			t.Errorf("block missing %q:\n%s", want, blk)
		}
	}
	// A tag with no parsed part still gets its lines, marked with /-.
	blk = explorerTagBlock(explorerTag{Tag: "latest"}, "llama3:latest", 40)
	for _, want := range []string{"Name: llama3:latest", "Parameters: /-", "Quantization: /-", "Size: -"} {
		if !strings.Contains(blk, want) {
			t.Errorf("bare block missing %q:\n%s", want, blk)
		}
	}
	if strings.Contains(blk, "Parameters: 8b") {
		t.Errorf("parsed values must start with /:\n%s", blk)
	}
}

func TestExplorerViewRenders(t *testing.T) {
	m := model{state: stateExplorer, expPhase: expBrowse, width: 100, height: 30,
		expModels: []explorerModel{{Name: "llama3", Desc: "Meta Llama 3", Pulls: "26.1M", Params: []string{"8b"}, Tags: 68}}}
	if v := m.explorerScreen(); !strings.Contains(v, "llama3") || !strings.Contains(v, "Meta Llama 3") {
		t.Errorf("browse view missing content:\n%s", v)
	}
	m.expPhase = expBlocked
	m.expSelRef = "llama3:70b"
	m.expSize = 40_000_000_000
	m.expFree = 5_000_000_000
	m.host = "http://localhost:11434"
	if v := m.explorerScreen(); !strings.Contains(v, "Not enough disk space") {
		t.Errorf("blocked view missing warning:\n%s", v)
	}
}
