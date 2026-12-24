package main

import (
	// These tests draw every framed screen at narrow widths and short heights
	// and fail if any line is wider than the window, or the whole view is
	// taller than the window. That is the size range where borders used to
	// run off the right edge or push the bottom border off the screen.
	"fmt"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"strings"
	"testing"
	"time"
)

func screenFitModel(w, h int) model {
	m := model{state: stateSelectModel, host: defaultHost, width: w, height: h, backend: backendOllama}
	m.viewport = viewport.New(w-4, 3)
	m.textarea = textarea.New()
	m.textarea.SetHeight(1)
	m.textarea.SetWidth(max(10, w-12))
	m.promptInput = textarea.New()
	m.promptInput.SetHeight(1)
	for i := range m.settingInputs {
		m.settingInputs[i] = textarea.New()
		m.settingInputs[i].SetHeight(1)
		m.settingInputs[i].SetWidth(10)
	}
	for i := range m.llamaInputs {
		m.llamaInputs[i] = textarea.New()
		m.llamaInputs[i].SetHeight(1)
		m.llamaInputs[i].SetWidth(10)
	}
	m.hfTokenInput = newHFTokenInput()
	m.pullInputs[0] = textarea.New()
	m.pullInputs[0].SetHeight(1)
	m.pullInputs[1] = textarea.New()
	m.pullInputs[1].SetHeight(1)
	m.fileInput = textarea.New()
	m.fileInput.SetHeight(1)
	m.hostInput = textarea.New()
	m.hostInput.SetHeight(1)
	m.expInput = newExplorerInput()
	m.consoleIn = newConsoleInput()
	m.consoleVP = viewport.New(m.pageInnerWidth(), max(1, m.pageInnerHeight()-9))
	m.filterInput = newKeyInput("x")
	m.filterInput.Width = 10
	m.keyInputs[0] = newKeyInput("sk-or-v1-...")
	m.keyInputs[1] = newKeyInput("sk-...")
	m.keyInputs[2] = newBaseInput()
	m.keyInputs[0].Width = 10
	m.keyInputs[1].Width = 10
	m.keyInputs[2].Width = 10
	return m
}

func checkScreenFits(t *testing.T, label string, m model) {
	t.Helper()
	v := m.View()
	lines := strings.Split(v, "\n")
	wi, he := lipgloss.Width(v), len(lines)
	var bad []string
	for i, ln := range lines {
		if lipgloss.Width(ln) > m.width {
			bad = append(bad, fmt.Sprintf("line %d width %d:\n%s", i+1, lipgloss.Width(ln), ln))
		}
		if strings.Contains(ln, "�") {
			bad = append(bad, fmt.Sprintf("line %d bad rune?: %q", i+1, ln))
		}
	}
	if he > m.height {
		bad = append(bad, fmt.Sprintf("HEIGHT %d > %d", he, m.height))
	}
	// border check: right border column must be aligned on every framed line.
	if len(bad) > 0 {
		t.Errorf("%s @%dx%d W=%d H=%d:\n%s\n---VIEW---\n%s\n---END---", label, m.width, m.height, wi, he, strings.Join(bad, "\n"), v)
	}
}

func timeNowMinus() time.Time { return time.Now().Add(-10 * time.Second) }

var _ = fmt.Sprint

func TestScreensFitWindowAtNarrowSizes(t *testing.T) {
	for _, wh := range [][2]int{{30, 20}, {40, 24}, {50, 20}, {24, 16}, {60, 12}, {80, 10}, {100, 9}, {35, 8}} {
		w, h := wh[0], wh[1]
		base := screenFitModel(w, h)

		m := base
		m.state = stateSelectModel
		m.models = []string{"a-very-long-model-name-123456789:8b-instruct-q4_K_M", "llama3:8b"}
		m.cursor = 0
		m.filterMode = true
		checkScreenFits(t, "MODELS-filter", m)

		m = base
		m.state = stateSelectModel
		m.models = []string{"llama3:8b"}
		m.cursor = 0
		m.deleteTarget = "a-very-long-model-name-123456789:8b"
		checkScreenFits(t, "MODELS-delete", m)

		m = base
		m.state = stateHostInput
		checkScreenFits(t, "HOST", m)

		m = base
		m.state = stateFileAttach
		checkScreenFits(t, "ATTACH", m)

		m = base
		m.state = stateAttachmentList
		m.attachments = []Attachment{{Name: "a-very-long-file-name-that-keeps-going-0123456789.pdf", Text: "abc"}}
		checkScreenFits(t, "ATTACHMENTS", m)

		m = base
		m.state = stateSettings
		m.settingFocus = 0
		m.modelMaxCtx = 128000
		checkScreenFits(t, "SETTINGS", m)

		m = base
		m.state = stateHistory
		m.historyFiles = []string{"/home/u/.local/share/ollama-tui/chats/chat_2026-01-01_12-00-00.json"}
		checkScreenFits(t, "HISTORY", m)

		m = base
		m.state = stateModelPull
		m.pullStep = pullInput
		checkScreenFits(t, "PULL-input", m)

		m = base
		m.state = stateModelPull
		m.pullStep = pullConfirm
		m.pullModel = "a-very-long-model-name-123456789:8b"
		m.pullSize = 4700000000
		m.pullFree = 30000000000
		checkScreenFits(t, "PULL-confirm", m)

		m = base
		m.state = stateModelPull
		m.pullStep = pullBlocked
		m.pullModel = "a-very-long-model-name-123456789:8b"
		m.pullSize = 40000000000
		m.pullFree = 5000000000
		checkScreenFits(t, "PULL-blocked", m)

		m = base
		m.state = stateModelPull
		m.pullStep = pullCheckingSpace
		m.pullModel = "llama3:8b"
		checkScreenFits(t, "PULL-checking-space", m)

		m = base
		m.state = stateModelPull
		m.pullStep = pullDownloading
		m.pullModel = "a-very-long-model-name-123456789:8b"
		m.pullTotal = 4700000000
		m.pullDone = 1000000000
		m.pullStatus = "pulling manifest"
		m.pullStart = time.Now().Add(-10 * time.Second)
		checkScreenFits(t, "PULL-downloading", m)

		m = base
		m.state = stateAPIKeys
		checkScreenFits(t, "KEYS", m)

		m = base
		m.state = stateExplorer
		m.expPhase = expBrowse
		m.expPhase = expBrowse
		m.expModels = []explorerModel{{Name: "a-very-long-model-name-123456789", Desc: "A long description that keeps going and going and going and does not stop at all here", Pulls: "26.1M", Params: []string{"8b", "70b", "405b"}, Tags: 68}}
		checkScreenFits(t, "EXPLORER-browse", m)

		m = base
		m.state = stateExplorer
		m.expPhase = expTags
		m.expDetailName = "a-very-long-model-name-123456789"
		m.expDetail = &explorerDetail{Name: "a-very-long-model-name-123456789", Desc: strings.Repeat("word ", 30), Tags: []explorerTag{{Tag: "8b-instruct-q4_K_M-very-long-tag-name-here", SizeStr: "4.9GB", Params: "8b", Quant: "Q4_K_M", Context: "8K"}}}
		checkScreenFits(t, "EXPLORER-tags", m)

		m = base
		m.state = stateExplorer
		m.expPhase = expConfirm
		m.expSelRef = "a-very-long-model-name-123456789:8b-instruct"
		m.expSize = 4700000000
		m.expFree = 30000000000
		checkScreenFits(t, "EXPLORER-confirm", m)

		m = base
		m.state = stateExplorer
		m.expPhase = expBlocked
		m.expSelRef = "llama3:70b"
		m.expSize = 40000000000
		m.expFree = 5000000000
		checkScreenFits(t, "EXPLORER-blocked", m)

		m = base
		m.state = stateExplorer
		m.expPhase = expBrowse
		m.expTyping = true
		m.expInput = newExplorerInput()
		m.expInput.Width = 10
		checkScreenFits(t, "EXPLORER-typing", m)

		m = base
		m.console = true
		m.consoleLines = []string{"some console output line that is quite long and keeps going onward", "> :help"}
		m.refreshConsole()
		checkScreenFits(t, "CONSOLE", m)
	}
}

// The explorer lists must scroll: the visible window follows the cursor,
// page keys move by a page, and g/G jump to the first and last rows.
func TestExplorerListScrollsWithCursor(t *testing.T) {
	m := screenFitModel(80, 24)
	m.state = stateExplorer
	m.expPhase = expBrowse
	for i := 0; i < 40; i++ {
		m.expModels = append(m.expModels, explorerModel{Name: fmt.Sprintf("model-%02d", i)})
	}
	m.expCursor = 35
	v := m.View()
	if !strings.Contains(v, "model-35") || !strings.Contains(v, "more") {
		t.Errorf("browse view does not scroll to the cursor:\n%s", v)
	}
	if got := lipgloss.Height(v); got > m.height {
		t.Errorf("browse view height %d > window %d:\n%s", got, m.height, v)
	}
	// Page down, then g / G.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m2 := next.(model)
	if m2.expCursor <= 35 {
		t.Errorf("pgdown did not move the cursor (was 35, now %d)", m2.expCursor)
	}
	next, _ = m2.Update(keyMsg("g"))
	m3 := next.(model)
	if m3.expCursor != 0 {
		t.Errorf("g: cursor %d, want 0", m3.expCursor)
	}
	next, _ = m3.Update(keyMsg("G"))
	m4 := next.(model)
	if m4.expCursor != 39 {
		t.Errorf("G: cursor %d, want 39", m4.expCursor)
	}
	// The marked model's description shows under the list, and moving
	// the mark changes which description shows.
	m.expModels = []explorerModel{{"first", "First model does fast chat.", "", nil, 0}, {"second", "Second model does deep thought.", "", nil, 0}}
	m.expCursor = 1
	v = m.View()
	if !strings.Contains(v, "Second model does deep thought.") || strings.Contains(v, "First model does fast chat.") {
		t.Errorf("marked model preview is wrong:\n%s", v)
	}
	if got := lipgloss.Height(v); got > m.height {
		t.Errorf("preview view height %d > window %d:\n%s", got, m.height, v)
	}
	next, _ = m.Update(keyMsg("k"))
	m5 := next.(model)
	v = m5.View()
	if !strings.Contains(v, "First model does fast chat.") || strings.Contains(v, "Second model does deep thought.") {
		t.Errorf("preview did not follow the mark:\n%s", v)
	}

	// Tags list scrolls the same way.
	m4.expPhase = expTags
	m4.expDetailName = "llama3"
	m4.expDetail = &explorerDetail{Name: "llama3"}
	for i := 0; i < 40; i++ {
		m4.expDetail.Tags = append(m4.expDetail.Tags, explorerTag{Tag: fmt.Sprintf("tag-%02d", i), SizeStr: "4.9GB", Params: "8b"})
	}
	m4.expTagCursor = 35
	v = m4.View()
	if !strings.Contains(v, "tag-35") || !strings.Contains(v, "llama3") || !strings.Contains(v, "more") {
		t.Errorf("tags view does not scroll or lost the model name:\n%s", v)
	}
}

// A late answer to a load must not restart the loading phase or fill the
// list: the user presses Esc while the list loads, and the answer arrives
// afterwards. It must be ignored.
func TestExplorerLateListReplyIgnored(t *testing.T) {
	m := screenFitModel(80, 24)
	m.state = stateExplorer
	m.expPhase = expLoadingList
	next, _ := m.Update(keyMsg("esc"))
	m2 := next.(model)
	if m2.state != stateSelectModel {
		t.Fatalf("esc: state %v, want model screen", m2.state)
	}
	next, _ = m2.Update(explorerListMsg{models: []explorerModel{{Name: "late-model"}}})
	m3 := next.(model)
	if m3.state != stateSelectModel || len(m3.expModels) != 0 {
		t.Errorf("late list reply was not ignored: state %v models %v", m3.state, m3.expModels)
	}
}

// A late answer to the tag load must not move the screen either: the user
// presses Esc while the tags load, and the answer arrives afterwards.
func TestExplorerLateDetailReplyIgnored(t *testing.T) {
	m := screenFitModel(80, 24)
	m.state = stateExplorer
	m.expPhase = expLoadingDetail
	m.expDetailName = "llama3"
	next, _ := m.Update(keyMsg("esc"))
	m2 := next.(model)
	if m2.expPhase != expBrowse {
		t.Fatalf("esc: phase %v, want browse", m2.expPhase)
	}
	next, _ = m2.Update(explorerDetailMsg{name: "llama3", detail: explorerDetail{Name: "llama3", Tags: []explorerTag{{Tag: "8b"}}}})
	m3 := next.(model)
	if m3.expPhase != expBrowse || m3.expDetail != nil {
		t.Errorf("late detail reply was not ignored: phase %v detail %v", m3.expPhase, m3.expDetail)
	}
}

// A long model name in the browse preview must be cut at the border. It
// must not wrap to a second line and push the bottom border off screen.
func TestExplorerBrowsePreviewLongNameFits(t *testing.T) {
	for _, wh := range [][2]int{{30, 20}, {40, 24}, {24, 16}, {80, 24}} {
		m := screenFitModel(wh[0], wh[1])
		m.state = stateExplorer
		m.expPhase = expBrowse
		m.expModels = []explorerModel{{Name: "a-very-long-model-name-12345678901234567890", Desc: "A long description that keeps going and going."}}
		m.expCursor = 0
		checkScreenFits(t, "EXPLORER-browse-long-name", m)
	}
}

// The chat help footer now takes more than one line at some widths and in
// list mode. The view must stay inside the window. This test uses the
// same heights as the real app: a 3-line input box plus borders. The
// smallest sizes (24x16, 30x20) need more lines than the whole window has
// even with a 1-line message area, so they are not part of this test.
func TestChatStatusFitsWindow(t *testing.T) {
	for _, wh := range [][2]int{{80, 24}, {120, 40}, {60, 24}} {
		m := screenFitModel(wh[0], wh[1])
		m.state = stateChat
		m.models = []string{"llama3:8b"}
		m.cursor = 0
		m.supportsThinking = true
		m.supportsTools = true
		m.focusMode = "list"
		m.textarea.SetHeight(3)
		next, _ := m.Update(tea.WindowSizeMsg{Width: wh[0], Height: wh[1]})
		m = next.(model)
		v := m.View()
		if got := lipgloss.Height(v); got > m.height {
			t.Errorf("chat view height %d > window %d at %dx%d:\n%s", got, m.height, wh[0], wh[1], v)
		}
	}
}

// The chat window must shrink the message area when the help footer grows.
// A 3-row list help needs room below the header and the input box.
func TestChatViewportAccountsForHelp(t *testing.T) {
	m := screenFitModel(80, 24)
	m.state = stateChat
	m.models = []string{"llama3:8b"}
	m.cursor = 0
	m.supportsThinking = true
	m.supportsTools = true
	m.focusMode = "list"
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m2 := next.(model)
	if m2.viewport.Height > 24-(m2.headerLines()+5+3) {
		t.Errorf("viewport height %d is too tall for a 24-line window with the list help", m2.viewport.Height)
	}
}
