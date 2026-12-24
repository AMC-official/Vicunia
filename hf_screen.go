package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// --- Hugging Face download screen ---
//
// Steps: type a repository -> pick a GGUF file -> pick a destination folder ->
// download (streamed) -> for Ollama: import, verify, then maybe remove the
// source. For llama.cpp the file stays where it is and becomes a model.

type hfPhase int

const (
	hfRepoInput hfPhase = iota
	hfLoadingFiles
	hfPickFile
	hfPickDest
	hfDownloading
	hfDone
)

type hfSession struct {
	phase  hfPhase
	input  textinput.Model
	repo   string
	files  []hfFile
	cursor int
	target hfFile
	dest   string
	err    string
	status string
	done   int64
	total  int64
	cancel context.CancelFunc
	ch     chan hfEvent
	res    *hfDownloaded
}

func newHFSession() hfSession {
	in := textinput.New()
	in.Prompt = "┃ "
	in.CharLimit = 256
	return hfSession{input: in}
}

// hfEvent is one update from the download goroutine.
type hfEvent struct {
	done, total int64
	status      string
	err         string
	res         *hfDownloaded
	model       string
	deleted     bool
}

type hfEventMsg struct {
	ch chan hfEvent
	ev hfEvent
}
type hfDoneMsg struct{ ch chan hfEvent }

type hfRepoMsg struct {
	repo hfRepo
	err  error
}

// fetchHFRepoCmd loads the file list off the UI goroutine.
func fetchHFRepoCmd(repo string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r, err := fetchHFRepo(ctx, repo, hfToken())
		return hfRepoMsg{repo: r, err: err}
	}
}

func waitHF(ch chan hfEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return hfDoneMsg{ch: ch}
		}
		return hfEventMsg{ch: ch, ev: ev}
	}
}

// startHFDownload starts the download (and, for Ollama, the import) on a
// background goroutine and reports progress through ch. The UI reads ch with
// waitHF.
func startHFDownload(ctx context.Context, ch chan hfEvent, repoID string, f hfFile, dest, token string, cfg Config, host string, toOllama bool) tea.Cmd {
	return func() tea.Msg {
		go func() {
			defer close(ch)
			progress := func(done, total int64) {
				select {
				case ch <- hfEvent{done: done, total: total}:
				case <-ctx.Done():
				}
			}
			status := func(s string) {
				select {
				case ch <- hfEvent{status: s}:
				case <-ctx.Done():
				}
			}
			res, err := hfFetchAndImport(ctx, cfg, host, repoID, f, dest, token, toOllama, progress, status)
			if err != nil {
				select {
				case ch <- hfEvent{err: err.Error()}:
				case <-ctx.Done():
				}
				return
			}
			dl := res.Download
			if res.Model != "" {
				statusText := "Imported " + res.Model + " into Ollama"
				if res.SourceDeleted {
					statusText += " (source GGUF removed)"
				}
				ch <- hfEvent{res: &dl, model: res.Model, deleted: res.SourceDeleted, status: statusText}
				return
			}
			ch <- hfEvent{res: &dl, status: "Saved " + dl.Path}
		}()
		return nil
	}
}

// openHF starts a fresh Hugging Face session.
func (m *model) openHF() {
	m.hf = newHFSession()
	m.hf.phase = hfRepoInput
	m.hf.input.Placeholder = "owner/repo, e.g. TheBloke/Llama-2-7B-GGUF"
	m.hf.input.SetValue("")
	m.hf.input.Focus()
	m.hf.dest = m.defaultHFDir()
	m.state = stateHF
}

// defaultHFDir is where a download goes unless the user types another folder.
func (m model) defaultHFDir() string {
	if m.isLlamaCpp() {
		return llamacppModelsDir(m.config)
	}
	return modelsDir()
}

// openDownloadSource shows the Ctrl+E source chooser.
func (m *model) openDownloadSource() tea.Cmd {
	m.downloadSourceCursor = 0
	m.state = stateDownloadSource
	return nil
}

func (m model) hfScreen() string {
	gray := lipgloss.NewStyle().Foreground(colorGray)
	red := lipgloss.NewStyle().Foreground(colorRed)
	green := lipgloss.NewStyle().Foreground(colorGreen)
	innerW := m.pageInnerWidth()

	rows := []string{aiLabelStyle.Render(appName + " • Hugging Face"), ""}
	switch m.hf.phase {
	case hfRepoInput:
		rows = append(rows,
			"Repository:",
			m.hf.input.View(),
			"")
		if m.hf.err != "" {
			rows = append(rows, red.Render("✗ "+m.hf.err), "")
		}
		rows = append(rows, gray.Render("Enter owner/name. The file list shows only GGUF files."), "",
			keyHelp([][2]string{{"Enter", "list files"}, {"Esc", "back"}}, innerW))
	case hfLoadingFiles:
		rows = append(rows, "Loading the file list of "+m.hf.repo+"...", "",
			keyHelp([][2]string{{"Esc", "cancel"}}, innerW))
	case hfPickFile:
		rows = append(rows, aiLabelStyle.Render(m.hf.repo), gray.Render(fmt.Sprintf("%d GGUF files", len(m.hf.files))), "")
		if len(m.hf.files) == 0 {
			rows = append(rows, "This repository has no GGUF files.", "",
				keyHelp([][2]string{{"Esc", "back"}}, innerW))
			break
		}
		items := make([]string, len(m.hf.files))
		for i, f := range m.hf.files {
			label := f.Path
			if f.Size > 0 {
				label += " (" + humanBytes(f.Size) + ")"
			}
			items[i] = shorten(label, innerW-2)
		}
		rows = append(rows, m.renderScrollableList(items, m.hf.cursor, m.pageInnerHeight()-10))
		rows = append(rows, "", keyHelp([][2]string{
			{"j/k", "move"}, {"Enter", "choose"}, {"Esc", "back"},
		}, innerW))
	case hfPickDest:
		rows = append(rows,
			aiLabelStyle.Render(m.hf.repo+" • "+m.hf.target.Path), "")
		rows = append(rows,
			"Destination folder:",
			m.hf.input.View(), "")
		if m.hf.err != "" {
			rows = append(rows, red.Render("✗ "+m.hf.err), "")
		}
		rows = append(rows, gray.Render("The folder is created if it does not exist."), "",
			keyHelp([][2]string{{"Enter", "download"}, {"Esc", "back"}}, innerW))
	case hfDownloading:
		rows = append(rows, aiLabelStyle.Render(m.hf.target.Path), "")
		rows = append(rows, m.hfProgressBar(innerW), "")
		rows = append(rows, gray.Render(m.hf.status), "",
			keyHelp([][2]string{{"Esc", "cancel"}}, innerW))
	case hfDone:
		color := green
		if m.hf.err != "" {
			color = red
		}
		rows = append(rows, color.Render(m.hf.status), "")
		if m.hf.dest != "" {
			rows = append(rows, gray.Render("Folder: "+m.hf.dest))
		}
		rows = append(rows, "", keyHelp([][2]string{{"Enter/Esc", "done"}}, innerW))
	}
	if sl := m.statusLine(); sl != "" && m.hf.phase != hfDone {
		rows = append(rows, "", sl)
	}
	return m.clampToWindow(m.pageStyle().Render(lipgloss.JoinVertical(lipgloss.Left, rows...)))
}

func (m model) hfProgressBar(width int) string {
	if width < 10 {
		width = 10
	}
	pct := 0.0
	if m.hf.total > 0 {
		pct = float64(m.hf.done) / float64(m.hf.total)
	}
	barW := width - 24
	if barW < 6 {
		barW = 6
	}
	filled := int(pct * float64(barW))
	if filled > barW {
		filled = barW
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
	text := fmt.Sprintf("%.0f%%  %s", pct*100, humanBytes(m.hf.done))
	if m.hf.total > 0 {
		text += " / " + humanBytes(m.hf.total)
	}
	return lipgloss.NewStyle().Foreground(colorCyan).Render(bar) + " " + text
}

// updateHFKey handles the keys of the Hugging Face screen.
func (m model) updateHFKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	key := msg.String()
	switch m.hf.phase {
	case hfRepoInput:
		switch key {
		case "esc":
			m.state = stateDownloadSource
			return m, nil, true
		case "enter":
			repo := strings.TrimSpace(m.hf.input.Value())
			if !validHFRepo(repo) {
				m.hf.err = "enter a repository like owner/name"
				return m, nil, true
			}
			m.hf.repo = repo
			m.hf.err = ""
			m.hf.phase = hfLoadingFiles
			return m, fetchHFRepoCmd(repo), true
		}
		var cmd tea.Cmd
		m.hf.input, cmd = m.hf.input.Update(msg)
		return m, cmd, true
	case hfPickFile:
		switch key {
		case "esc":
			m.hf.phase = hfRepoInput
			m.hf.input.SetValue(m.hf.repo)
			m.hf.input.Focus()
			return m, nil, true
		case "up", "k":
			if m.hf.cursor > 0 {
				m.hf.cursor--
			}
		case "down", "j":
			if m.hf.cursor < len(m.hf.files)-1 {
				m.hf.cursor++
			}
		case "enter":
			if len(m.hf.files) == 0 {
				return m, nil, true
			}
			m.hf.target = m.hf.files[m.hf.cursor]
			m.hf.phase = hfPickDest
			m.hf.input.SetValue(m.hf.dest)
			m.hf.input.Focus()
			m.hf.err = ""
			return m, nil, true
		}
		return m, nil, true
	case hfPickDest:
		switch key {
		case "esc":
			m.hf.phase = hfPickFile
			m.hf.input.Blur()
			return m, nil, true
		case "enter":
			dest := expandHome(strings.TrimSpace(m.hf.input.Value()))
			if dest == "" {
				m.hf.err = "choose a destination folder"
				return m, nil, true
			}
			m.hf.dest = dest
			m.hf.err = ""
			m.hf.phase = hfDownloading
			m.hf.status = "Starting download..."
			m.hf.done, m.hf.total = 0, m.hf.target.Size
			m.hf.input.Blur()
			ctx, cancel := context.WithCancel(context.Background())
			m.hf.cancel = cancel
			ch := make(chan hfEvent)
			m.hf.ch = ch
			toOllama := m.isOllama()
			return m, tea.Batch(
				startHFDownload(ctx, ch, m.hf.repo, m.hf.target, dest, hfToken(), m.config, m.host, toOllama),
				waitHF(ch),
			), true
		}
		var cmd tea.Cmd
		m.hf.input, cmd = m.hf.input.Update(msg)
		return m, cmd, true
	case hfDownloading:
		if key == "esc" {
			if m.hf.cancel != nil {
				m.hf.cancel()
			}
			m.hf.ch = nil
			m.hf.phase = hfDone
			m.hf.err = "download cancelled"
			m.hf.status = "Cancelled. A partial file is kept and resumes next time."
			return m, nil, true
		}
		return m, nil, true
	case hfDone:
		switch key {
		case "enter", "esc":
			m.state = stateSelectModel
			if m.hf.res != nil {
				if m.isOllama() {
					return m, fetchModels(m.host), true
				}
				if m.isLlamaCpp() {
					return m, fetchLlamaCppModels(m.config), true
				}
			}
			return m, nil, true
		}
	}
	return m, nil, true
}

// downloadSourceScreen is the Ctrl+E chooser. It lists only the sources the
// active backend supports, so Ollama and llama.cpp models never mix.
func (m model) downloadSourceScreen() string {
	gray := lipgloss.NewStyle().Foreground(colorGray)
	innerW := m.pageInnerWidth()
	rows := []string{aiLabelStyle.Render(appName + " • download a model"),
		gray.Render("Backend: " + backendLabel(m.backend)), ""}
	sources := m.downloadSources()
	items := make([]string, len(sources))
	for i, s := range sources {
		switch s {
		case sourceHuggingFace:
			items[i] = "Hugging Face  (a GGUF file from a repository)"
		default:
			items[i] = "Ollama Library  (pull an Ollama model)"
		}
	}
	if len(items) == 0 {
		rows = append(rows, "No download source for this backend.", "")
	} else {
		rows = append(rows, m.renderScrollableList(items, m.downloadSourceCursor, m.pageInnerHeight()-8), "")
	}
	rows = append(rows, keyHelp([][2]string{
		{"j/k", "move"}, {"Enter", "open"}, {"Esc", "back"},
	}, innerW))
	return m.clampToWindow(m.pageStyle().Render(lipgloss.JoinVertical(lipgloss.Left, rows...)))
}

// updateDownloadSourceKey handles the Ctrl+E chooser.
func (m model) updateDownloadSourceKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	key := msg.String()
	sources := m.downloadSources()
	switch key {
	case "esc":
		m.state = stateSelectModel
		return m, nil, true
	case "up", "k":
		if m.downloadSourceCursor > 0 {
			m.downloadSourceCursor--
		}
		return m, nil, true
	case "down", "j":
		if m.downloadSourceCursor < len(sources)-1 {
			m.downloadSourceCursor++
		}
		return m, nil, true
	case "enter":
		if len(sources) == 0 {
			return m, nil, true
		}
		switch sources[m.downloadSourceCursor] {
		case sourceHuggingFace:
			m.openHF()
			return m, nil, true
		default:
			m.openExplorer()
			return m, fetchExplorerList(""), true
		}
	}
	return m, nil, true
}

// expandHome turns a leading ~ into the home folder.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~"+string(os.PathSeparator)) {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
