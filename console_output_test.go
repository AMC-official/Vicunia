package main

import (
	"github.com/charmbracelet/bubbles/viewport"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The coloured console lines are kept beside the plain ones, so they must
// always line up: a line set from outside must be coloured again, not paired
// with the colour of another line.
func TestConsoleColoursStayWithTheirLines(t *testing.T) {
	m := model{consoleVP: viewport.New(60, 10)}
	m.consolePrint("first line", "> :help", "✓ done")
	if len(m.consoleStyled) != len(m.consoleLines) {
		t.Fatalf("styled lines %d, plain lines %d", len(m.consoleStyled), len(m.consoleLines))
	}
	if got, want := m.consoleStyled[1], styleConsoleLine("> :help"); got != want {
		t.Errorf("line 2 is coloured as %q, want %q", got, want)
	}

	// A line put in from outside: the colours are made again for all lines.
	m.consoleLines = []string{"✗ broken"}
	m.refreshConsole()
	if len(m.consoleStyled) != 1 || m.consoleStyled[0] != styleConsoleLine("✗ broken") {
		t.Errorf("the new line was not coloured right: %q", m.consoleStyled)
	}

	// :clear empties both lists.
	m.runConsole(":clear")
	if len(m.consoleLines) != 0 || len(m.consoleStyled) != 0 {
		t.Errorf("clear left %d lines and %d coloured", len(m.consoleLines), len(m.consoleStyled))
	}
}

func TestConsoleSystem(t *testing.T) {
	isolate(t)
	m := model{}
	m.consoleSystem("")
	if !strings.Contains(lastLine(m), "No system prompt") {
		t.Errorf("got %q", lastLine(m))
	}
	m.consoleSystem("Be brief.")
	if m.systemPrompt != "Be brief." || m.config.SystemPrompt != "Be brief." {
		t.Errorf("the prompt should be set in both places: %q / %q", m.systemPrompt, m.config.SystemPrompt)
	}
	m.consoleSystem("")
	if !strings.Contains(strings.Join(m.consoleLines, "\n"), "Be brief.") {
		t.Error("the prompt should be shown")
	}
	m.consoleSystem("clear")
	if m.systemPrompt != "" || m.config.SystemPrompt != "" {
		t.Error("clear should remove the prompt")
	}
}

func TestChatMarkdown(t *testing.T) {
	call := ToolCall{Function: ToolCallFunction{Name: "calculate"}}
	md := chatMarkdown([]ChatMessage{
		{Role: "You", Content: "What is 2+2?", Context: "Context from attached files:\nnotes\n"},
		{Role: "AI", Content: "Let me check.", Thinking: "hmm", ToolCalls: []ToolCall{call}, Elapsed: "1.2s"},
		{Role: "Tool", ToolName: "calculate", Content: "4"},
		{Role: "AI", Content: "It is 4."},
		{Role: "System", Content: "a note"},
	}, "gemma3:4b", "Ollama")
	for _, want := range []string{"# Vicunia chat", "gemma3:4b", "## You", "What is 2+2?", "Attached text", "notes", "## AI", "Thinking", "calculate", "Reply took 1.2s", "### Tool result: calculate", "It is 4.", "> a note"} {
		if !strings.Contains(md, want) {
			t.Errorf("the export should contain %q:\n%s", want, md)
		}
	}
}

func TestConsoleExport(t *testing.T) {
	isolate(t)
	m := model{}
	m.consoleExport("")
	if !strings.Contains(lastLine(m), "empty") {
		t.Errorf("an empty chat has nothing to export: %q", lastLine(m))
	}
	m.messages = []ChatMessage{{Role: "You", Content: "hello export"}}
	m.consoleExport("My chat")
	data, err := os.ReadFile(filepath.Join(exportDir(), "My_chat.md"))
	if err != nil {
		t.Fatalf("the export should be written: %v", err)
	}
	if !strings.Contains(string(data), "hello export") {
		t.Errorf("unexpected export:\n%s", data)
	}
	if !strings.Contains(lastLine(m), "Exported") {
		t.Errorf("the console should say where it saved: %q", lastLine(m))
	}
}

func TestConsoleSaveStripsColours(t *testing.T) {
	isolate(t)
	m := model{}
	m.consolePrint("  \x1b[38;5;220mhello\x1b[0m")
	m.consoleSave("colours")
	data, err := os.ReadFile(filepath.Join(consoleLogDir(), "colours.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "38;5;220") || !strings.Contains(string(data), "hello") {
		t.Errorf("saved logs must be plain text: %s", data)
	}
}

func TestImageNotesAndLookup(t *testing.T) {
	m := model{messages: []ChatMessage{
		{Role: "System", Content: imageNotePrefix + "cat.png"},
		{Role: "System", Content: "just a note"},
	}}
	m.rememberImages([]Attachment{
		{Name: "cat.png", Path: "/tmp/cat.png", IsImage: true},
		{Name: "doc.txt", Path: "/tmp/doc.txt"},
	})
	imgs := m.chatImages()
	if len(imgs) != 1 || imgs[0].Path != "/tmp/cat.png" {
		t.Fatalf("expected the one sent picture, got %+v", imgs)
	}

	ref, ok := m.imageForMessage(0)
	if !ok || ref.Name != "cat.png" || ref.Path != "/tmp/cat.png" {
		t.Errorf("the note should lead to its picture: %+v %v", ref, ok)
	}
	if ref, ok := m.imageForMessage(1); !ok || ref.Name != "cat.png" {
		t.Errorf("another message falls back to the newest picture: %+v %v", ref, ok)
	}
	if _, ok := (model{}).imageForMessage(0); ok {
		t.Error("a chat without pictures has nothing to show")
	}

	// Attached but not sent yet.
	m.attachments = []Attachment{{Name: "new.jpg", Path: "/x/new.jpg", IsImage: true}}
	imgs = m.chatImages()
	if len(imgs) != 2 || imgs[1].Name != "new.jpg" {
		t.Errorf("pending pictures come last: %+v", imgs)
	}

	// A note from a chat loaded from disk: the picture is known by name only.
	old := model{messages: []ChatMessage{{Role: "System", Content: imageNotePrefix + "ghost.png"}}}
	if ref, ok := old.imageFromNote(old.messages[0].Content); !ok || ref.Path != "" || ref.Name != "ghost.png" {
		t.Errorf("unexpected: %+v %v", ref, ok)
	}
}

func TestRememberImagesIsCapped(t *testing.T) {
	m := model{}
	for i := 0; i < maxSeenImages+10; i++ {
		m.rememberImages([]Attachment{{Name: "p.png", Path: "/p.png", IsImage: true}})
	}
	if len(m.seenImages) != maxSeenImages {
		t.Errorf("expected %d, got %d", maxSeenImages, len(m.seenImages))
	}
}
