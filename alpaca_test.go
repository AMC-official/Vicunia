package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/lexers"
	tea "github.com/charmbracelet/bubbletea"
)

func key(t tea.KeyType, r ...rune) tea.KeyMsg {
	return tea.KeyMsg{Type: t, Runes: r}
}

func typeText(m AlpacaModel, s string) AlpacaModel {
	for _, r := range s {
		next, _ := m.Update(key(tea.KeyRunes, r))
		m = next.(AlpacaModel)
	}
	return m
}

func TestLanguageTable(t *testing.T) {
	for _, c := range alpacaLanguages {
		l := lexers.Get(c.name)
		if l == nil {
			t.Errorf("no lexer for %q", c.name)
			continue
		}
		if c.name == "plaintext" {
			continue
		}
		if strings.EqualFold(l.Config().Name, "plaintext") {
			t.Errorf("%q resolves to the plaintext lexer", c.name)
		}
	}
}

func TestHiddenNameKeepsAName(t *testing.T) {
	m := NewAlpacaBuffer(".bashrc")
	m.chooseLanguage(alpacaLanguages[11]) // Shell
	if m.Name != "untitled.sh" {
		t.Fatalf("name = %q", m.Name)
	}
}

func TestPickChangesFormat(t *testing.T) {
	m := NewAlpacaBuffer("untitled.txt").WithSize(80, 24)
	m = typeText(m, "package main")

	idx := -1
	for i, c := range alpacaLanguages {
		if c.name == "Go" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("Go not in the list")
	}
	m.pick, m.pickSel = true, idx
	next, _ := m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)

	if m.Name != "untitled.go" {
		t.Fatalf("name = %q, want untitled.go", m.Name)
	}
	if !strings.EqualFold(m.lang, "Go") {
		t.Fatalf("lang = %q, want Go", m.lang)
	}
	if m.pick {
		t.Fatal("list stayed open")
	}
	m.View() // must not panic or lose cells

	// A save now asks for a name that already has the new extension.
	next, _ = m.Update(key(tea.KeyCtrlS))
	m = next.(AlpacaModel)
	if !m.saveAs || m.saveName != "untitled.go" {
		t.Fatalf("saveAs=%v saveName=%q", m.saveAs, m.saveName)
	}

	// Plain text goes back to plain.
	m.pick, m.pickSel = true, 0
	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if m.lang != "" || m.Name != "untitled.txt" {
		t.Fatalf("back to plain: lang=%q name=%q", m.lang, m.Name)
	}
}

func TestPickViewFits(t *testing.T) {
	for _, size := range [][2]int{{24, 8}, {40, 10}, {80, 24}, {120, 40}} {
		m := NewAlpacaBuffer("a.txt").WithSize(size[0], size[1])
		m.pick, m.pickSel = true, 3
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines", size[0], size[1], len(lines))
		}
		for _, l := range lines {
			if w := len([]rune(l)); w > size[0] {
				t.Fatalf("%dx%d: line too wide: %q", size[0], size[1], l)
			}
		}
	}
}

func TestFindMovesAndMarks(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(40, 10)
	m.lines = strings.Split("alpha\nbeta foo\nalpha foo foo", "\n")
	m.highlight()

	next, _ := m.Update(key(tea.KeyCtrlF))
	m = next.(AlpacaModel)
	if !m.find {
		t.Fatal("find line did not open")
	}
	m = typeText(m, "foo")
	if m.findQuery != "foo" {
		t.Fatalf("query = %q", m.findQuery)
	}

	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if m.cy != 1 || m.cx != 5 {
		t.Fatalf("first hit at %d,%d, want 1,5", m.cy, m.cx)
	}

	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if m.cy != 2 || m.cx != 6 {
		t.Fatalf("second hit at %d,%d, want 2,6", m.cy, m.cx)
	}

	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if m.cy != 2 || m.cx != 10 {
		t.Fatalf("third hit at %d,%d, want 2,10", m.cy, m.cx)
	}

	// The last hit leads back to the first one.
	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if m.cy != 1 || m.cx != 5 {
		t.Fatalf("wrap hit at %d,%d, want 1,5", m.cy, m.cx)
	}

	// The view must still be exactly as tall as the window here.
	if lines := strings.Split(m.View(), "\n"); len(lines) != 10 {
		t.Fatalf("view has %d lines, want 10", len(lines))
	}

	// No match is reported.
	next, _ = m.Update(key(tea.KeyCtrlU))
	m = next.(AlpacaModel)
	m = typeText(m, "zzz")
	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(AlpacaModel)
	if !m.findErr {
		t.Fatal("no-match flag missing")
	}
	if !strings.Contains(m.View(), "No match") {
		t.Fatal("no-match note missing from the view")
	}

	// Esc closes the line and drops the marks.
	next, _ = m.Update(key(tea.KeyEsc))
	m = next.(AlpacaModel)
	if m.find || m.findQuery != "" {
		t.Fatalf("find=%v query=%q", m.find, m.findQuery)
	}
	if spans := m.matchSpans(2); spans != nil {
		t.Fatalf("marks left behind: %v", spans)
	}
}

func TestMatchSpansWithTabs(t *testing.T) {
	m := NewAlpacaBuffer("a.txt")
	m.lines = []string{"\tx foo"}
	m.findQuery = "foo"
	spans := m.matchSpans(0)
	// The tab takes four cells, so the word starts at column 6.
	if len(spans) != 1 || spans[0][0] != 6 || spans[0][1] != 9 {
		t.Fatalf("spans = %v, want [[6 9]]", spans)
	}
	if !inMatch(spans, 6) || inMatch(spans, 9) {
		t.Fatal("inMatch is wrong")
	}
}

func TestMarkFollowsSoftWrap(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(12, 8)
	m.lines = []string{"aaaa bbbb cccc"}
	m.findQuery = "cccc"
	_, textW := m.colWidths()
	rows := m.rows(textW)
	if len(rows) != 2 || rows[1].start != textW {
		t.Fatalf("rows = %+v", rows)
	}
	view := m.View()
	if !strings.Contains(view, alpacaMatchStyle.Render("cccc")) {
		t.Fatalf("the mark is missing from the wrapped row: %q", view)
	}
}

func TestPickViewShortWindow(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(20, 4)
	m.pick = true
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines", len(lines))
	}
}

func TestHelpViewFits(t *testing.T) {
	for _, size := range [][2]int{{12, 6}, {24, 8}, {32, 12}, {40, 20}, {120, 40}} {
		m := NewAlpacaBuffer("a.txt").WithSize(size[0], size[1])
		m.showHelp = true
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines", size[0], size[1], len(lines))
		}
		for _, l := range lines {
			if w := len([]rune(l)); w > size[0] {
				t.Fatalf("%dx%d: line too wide (%d): %q", size[0], size[1], w, l)
			}
		}
	}
}

func TestEditorFrameFits(t *testing.T) {
	for _, size := range [][2]int{{10, 5}, {24, 8}, {40, 12}, {80, 24}, {120, 40}} {
		m := NewAlpacaBuffer("a.txt").WithSize(size[0], size[1])
		m.lines = strings.Split(strings.Repeat("some text here\n", 6), "\n")
		m.showHelp = false
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines", size[0], size[1], len(lines))
		}
		for _, l := range lines {
			if w := len([]rune(l)); w > size[0] {
				t.Fatalf("%dx%d: line too wide (%d): %q", size[0], size[1], w, l)
			}
		}
		if lines[0] == "" {
			t.Fatalf("%dx%d: the frame is missing", size[0], size[1])
		}
	}
}

// Ctrl+Z takes a change back and Ctrl+Y puts it back. A new change after an
// undo clears the redo steps.
func TestUndoRedo(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(40, 10)
	m = typeText(m, "hello")

	next, _ := m.Update(key(tea.KeyCtrlZ))
	m = next.(AlpacaModel)
	if m.Content() != "hell" {
		t.Fatalf("after undo = %q, want hell", m.Content())
	}
	next, _ = m.Update(key(tea.KeyCtrlY))
	m = next.(AlpacaModel)
	if m.Content() != "hello" {
		t.Fatalf("after redo = %q, want hello", m.Content())
	}

	next, _ = m.Update(key(tea.KeyCtrlZ))
	m = next.(AlpacaModel)
	m = typeText(m, "!")
	next, _ = m.Update(key(tea.KeyCtrlY))
	m = next.(AlpacaModel)
	if m.Content() != "hell!" {
		t.Fatalf("redo should do nothing after a new change, got %q", m.Content())
	}

	// Backspace that joins two lines is one step too.
	m = NewAlpacaBuffer("a.txt").WithSize(40, 10)
	m.lines = []string{"ab", "cd"}
	m.cy, m.cx = 1, 0
	m.highlight()
	next, _ = m.Update(key(tea.KeyBackspace))
	m = next.(AlpacaModel)
	if m.Content() != "abcd" {
		t.Fatalf("after backspace = %q", m.Content())
	}
	next, _ = m.Update(key(tea.KeyCtrlZ))
	m = next.(AlpacaModel)
	if m.Content() != "ab\ncd" || m.cy != 1 || m.cx != 0 {
		t.Fatalf("undo of a join = %q at %d,%d", m.Content(), m.cy, m.cx)
	}
}

// A whole paste is one undo step, and undo goes back to the saved text, so the
// Modified mark goes away again.
func TestPasteUndoAndDirty(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(40, 12)
	m = typeText(m, "keep")
	m.savedText = m.Content()
	m.dirty = false

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("one\ntwo\nthree")})
	m = next.(AlpacaModel)
	if len(m.lines) != 3 {
		t.Fatalf("%d lines after the paste, want 3", len(m.lines))
	}
	next, _ = m.Update(key(tea.KeyCtrlZ))
	m = next.(AlpacaModel)
	if m.Content() != "keep" || len(m.lines) != 1 {
		t.Fatalf("one undo should take the whole paste back: %q", m.Content())
	}
	if m.dirty {
		t.Fatal("the text is back at the saved text, so it is not modified")
	}
	if m.status != "Undo" {
		t.Fatalf("status = %q", m.status)
	}

	// A key with nothing behind it says so and leaves the text alone.
	m.undo, m.redo = nil, nil
	next, _ = m.Update(key(tea.KeyCtrlZ))
	m = next.(AlpacaModel)
	if m.Content() != "keep" || m.status != "Nothing to undo" {
		t.Fatalf("empty undo: %q, status %q", m.Content(), m.status)
	}
}

func TestHelpListsUndoKeys(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(80, 24)
	m.showHelp = true
	view := m.View()
	for _, want := range []string{"Ctrl+Z", "Ctrl+Y"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the help screen does not list %s", want)
		}
	}
}

// Ctrl+B takes the frame and the line numbers away, and puts them back.
func TestCleanViewToggles(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(30, 8)
	m.lines = []string{"hello"}
	if !strings.HasPrefix(m.View(), "╭") {
		t.Fatal("the frame should be on at the start")
	}

	next, _ := m.Update(key(tea.KeyCtrlB))
	m = next.(AlpacaModel)
	if !m.clean {
		t.Fatal("Ctrl+B did not turn on the clean view")
	}
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 8 {
		t.Fatalf("%d lines, want 8", len(lines))
	}
	for _, l := range lines {
		if strings.Contains(l, "╭") || strings.Contains(l, "│") {
			t.Fatalf("the frame is still there: %q", l)
		}
		if len([]rune(l)) > 30 {
			t.Fatalf("line too wide: %q", l)
		}
	}
	if lines[0] != "hello" {
		t.Fatalf("first line = %q, want the text without a number", lines[0])
	}

	next, _ = m.Update(key(tea.KeyCtrlB))
	m = next.(AlpacaModel)
	if m.clean || !strings.HasPrefix(m.View(), "╭") {
		t.Fatal("a second Ctrl+B should bring the frame back")
	}
}

// A line with no text shows the vim mark. Typing removes it, and the mark
// comes back when the line is empty again.
func TestEmptyLineTilde(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(30, 10)
	m.lines = []string{"one", "", "three"}
	row := func(view string, i int) string {
		lines := strings.Split(view, "\n")
		if i < 0 || i >= len(lines) {
			return ""
		}
		return lines[i]
	}
	if !strings.Contains(row(m.View(), 2), "~") {
		t.Fatalf("the empty line has no mark: %q", row(m.View(), 2))
	}

	// The cursor sits on the empty line: no mark, the cursor is drawn.
	m.cy, m.cx = 1, 0
	if strings.Contains(row(m.View(), 2), "~") {
		t.Fatalf("the mark should hide under the cursor: %q", row(m.View(), 2))
	}

	m = typeText(m, "x")
	if strings.Contains(row(m.View(), 2), "~") {
		fatal := row(m.View(), 2)
		t.Fatalf("the mark stayed after typing: %q", fatal)
	}
	next, _ := m.Update(key(tea.KeyBackspace))
	m = next.(AlpacaModel)
	m.cy, m.cx = 0, 0 // move away from the empty line
	if !strings.Contains(row(m.View(), 2), "~") {
		t.Fatalf("the mark did not come back: %q", row(m.View(), 2))
	}

	// Rows past the last line carry the mark too, with the clean view on.
	m.clean = true
	if !strings.Contains(row(m.View(), 5), "~") {
		t.Fatalf("the row past the text has no mark: %q", row(m.View(), 5))
	}
}

// A paste arrives as one key message with many runes. Its line breaks must
// make new lines, not stay inside one line.
func TestPasteMakesLines(t *testing.T) {
	code := "#include <iostream>\r\n\nint main() {\n\treturn 0;\n}\n"
	m := NewAlpacaBuffer("t.cpp").WithSize(60, 20)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(code)})
	m = next.(AlpacaModel)

	want := []string{"#include <iostream>", "", "int main() {", "\treturn 0;", "}", ""}
	if len(m.lines) != len(want) {
		t.Fatalf("%d lines, want %d: %q", len(m.lines), len(want), m.lines)
	}
	for i, l := range want {
		if m.lines[i] != l {
			t.Fatalf("line %d = %q, want %q", i, m.lines[i], l)
		}
	}
	if m.cy != len(want)-1 || m.cx != 0 {
		t.Fatalf("cursor at %d,%d, want %d,0", m.cy, m.cx, len(want)-1)
	}
	if !m.dirty {
		t.Fatal("a paste must mark the text as changed")
	}
	for _, l := range m.lines {
		if strings.ContainsRune(l, '\n') {
			t.Fatalf("a line still holds a line break: %q", l)
		}
	}
}

// A paste in the middle of a line keeps the text before and after the cursor.
func TestPasteInsideALine(t *testing.T) {
	m := NewAlpacaBuffer("t.txt").WithSize(60, 20)
	m.lines = []string{"abcd"}
	m.cx = 2
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1\n2\n3")})
	m = next.(AlpacaModel)
	if got := strings.Join(m.lines, "|"); got != "ab1|2|3cd" {
		t.Fatalf("text = %q", got)
	}
	if m.cy != 2 || m.cx != 1 {
		t.Fatalf("cursor at %d,%d, want 2,1", m.cy, m.cx)
	}
}

// The find text is one line: a pasted block must not put line breaks in it.
func TestFindPasteStaysOneLine(t *testing.T) {
	m := NewAlpacaBuffer("t.txt").WithSize(40, 10)
	next, _ := m.Update(key(tea.KeyCtrlF))
	m = next.(AlpacaModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("foo\nbar\t")})
	m = next.(AlpacaModel)
	if m.findQuery != "foobar" {
		t.Fatalf("query = %q", m.findQuery)
	}
}

// A new file that is saved must go into the Attachment Manager, and the list
// must open on it. This holds when the save and the close arrive together, and
// also when the editor saved and closed later.
func TestSavedNewFileAttaches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("hello from alpaca"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := model{}
	for _, saved := range []bool{true, false} {
		next, _ := m.Update(AlpacaClosedMsg{Path: path, Content: "hello from alpaca", Saved: saved})
		m = next.(model)
		if m.state != stateAttachmentList {
			t.Fatalf("saved=%v: state = %v, want the attachment list", saved, m.state)
		}
		if len(m.attachments) != 1 {
			t.Fatalf("saved=%v: %d attachments, want 1", saved, len(m.attachments))
		}
		if m.attachments[0].Path != path || !strings.Contains(m.attachments[0].Text, "hello from alpaca") {
			t.Fatalf("saved=%v: attachment = %+v", saved, m.attachments[0])
		}
		if m.attachCursor != 0 {
			t.Fatalf("saved=%v: cursor = %d, want 0", saved, m.attachCursor)
		}
	}
}

// The first save of a new text writes the typed name and leaves nothing
// unsaved behind.
func TestNewFileSaveAsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	m := NewAlpacaBuffer("untitled.txt").WithSize(40, 10)
	m = typeText(m, "hello")
	m.saveName = path
	if cmd := m.confirmSaveAs(); cmd == nil {
		t.Fatal("no command after the save")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "hello" {
		t.Fatalf("file = %q, %v", data, err)
	}
	if m.Path != path || m.dirty || m.saveAs || m.statusErr {
		t.Fatalf("path=%q dirty=%v saveAs=%v err=%v", m.Path, m.dirty, m.saveAs, m.statusErr)
	}
}

func TestCursorRowStillRightWithFind(t *testing.T) {
	m := NewAlpacaBuffer("a.txt").WithSize(20, 6)
	m.lines = strings.Split(strings.Repeat("word ", 20), "\n")
	m.findQuery = "word"
	m.cy, m.cx = 0, 15
	rows := m.rows(10)
	if got := m.cursorRow(rows, 10); got != 1 {
		t.Fatalf("cursorRow = %d, want 1", got)
	}
}
