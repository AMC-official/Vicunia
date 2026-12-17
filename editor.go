package main

import (
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
)

// alpacaOpenMsg hands the ready editor to the app, which switches to it.
type alpacaOpenMsg struct {
	index  int
	editor AlpacaModel
	cmd    tea.Cmd
}

// newAttachment opens the built-in Alpaca editor on an empty text. The user
// writes the text, the first save asks for a file name, and the app then
// attaches the new file. The path never needs to exist before the save.
func newAttachment() tea.Cmd {
	return func() tea.Msg {
		return alpacaOpenMsg{index: -1, editor: NewAlpacaBuffer("untitled.txt")}
	}
}

// editAttachment opens the built-in Alpaca editor on a copy of the file, so
// the original stays as it is until the edited text is attached.
func editAttachment(path string, index int) tea.Cmd {
	return func() tea.Msg {
		tmpPath, err := CopyToTemp(path)
		if err != nil {
			return fileErrorMsg{err: err.Error()}
		}
		editor, cmd := NewAlpacaModel(tmpPath)
		if err := editor.Err(); err != nil {
			os.Remove(tmpPath)
			return fileErrorMsg{err: err.Error()}
		}
		// The bar shows the name the user knows, not the temporary name.
		editor.Name = filepath.Base(path)
		return alpacaOpenMsg{index: index, editor: editor, cmd: cmd}
	}
}
