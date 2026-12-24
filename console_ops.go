package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// httpJSON makes a short API call and decodes the JSON answer into out (if given).
func httpJSON(method, url string, body, out interface{}) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s: %s", resp.Status, apiErrorDetail(b))
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type runningModel struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SizeVRAM  int64     `json:"size_vram"`
	ExpiresAt time.Time `json:"expires_at"`
}

func listRunning(host string) ([]runningModel, error) {
	var res struct {
		Models []runningModel `json:"models"`
	}
	if err := httpJSON("GET", host+"/api/ps", nil, &res); err != nil {
		return nil, err
	}
	return res.Models, nil
}

func consolePS(host string) tea.Cmd {
	return func() tea.Msg {
		models, err := listRunning(host)
		if err != nil {
			return consoleOutMsg{[]string{"✗ " + err.Error()}}
		}
		if len(models) == 0 {
			return consoleOutMsg{[]string{"No model is loaded in memory."}}
		}
		lines := []string{fmt.Sprintf("%d model(s) loaded:", len(models))}
		for _, r := range models {
			where := "CPU"
			if r.Size > 0 && r.SizeVRAM > 0 {
				where = fmt.Sprintf("%.0f%% in GPU memory", float64(r.SizeVRAM)/float64(r.Size)*100)
			}
			expires := ""
			if !r.ExpiresAt.IsZero() {
				if left := time.Until(r.ExpiresAt); left > 0 {
					expires = "  unloads in " + formatDuration(left)
				}
			}
			lines = append(lines, fmt.Sprintf("  %-30s %9s  %s%s", r.Name, humanBytes(r.Size), where, expires))
		}
		return consoleOutMsg{lines}
	}
}

func consoleUnload(host, arg string) tea.Cmd {
	return func() tea.Msg {
		models, err := listRunning(host)
		if err != nil {
			return consoleOutMsg{[]string{"✗ " + err.Error()}}
		}
		var lines []string
		for _, r := range models {
			if arg != "" && !strings.Contains(strings.ToLower(r.Name), strings.ToLower(arg)) {
				continue
			}
			body := map[string]interface{}{"model": r.Name, "keep_alive": 0, "stream": false}
			if err := httpJSON("POST", host+"/api/generate", body, nil); err != nil {
				lines = append(lines, "✗ "+r.Name+": "+err.Error())
			} else {
				lines = append(lines, "✓ Unloaded "+r.Name)
			}
		}
		if len(lines) == 0 {
			lines = []string{"No loaded model matches."}
		}
		return consoleOutMsg{lines}
	}
}

func (m *model) consoleKill() tea.Cmd {
	if m.ollamaCmd == nil {
		m.consolePrint("ollama-tui did not start the Ollama server, so it will not stop it.", "Use :unload to free the memory of the loaded models instead.")
		return nil
	}
	server := m.ollamaCmd
	m.consolePrint("Stopping the Ollama server...")
	return func() tea.Msg {
		stopOllama(server)
		return consoleKilledMsg{[]string{"✓ Ollama server stopped. Ctrl+R on the model screen starts it again."}}
	}
}

// --- Console: one-off questions, starting Ollama, saved logs ---

type consoleChatChunkMsg struct {
	ch       chan OllamaGenerateRes
	Response string
	Thinking string
	Error    string
	Usage    *UsageInfo
}
type consoleChatDoneMsg struct{ ch chan OllamaGenerateRes }

// consoleStartedMsg is the result of :start.
type consoleStartedMsg struct {
	cmd   *exec.Cmd // set if we had to start the server
	ready bool
	lines []string
}

func waitForConsoleChat(ch chan OllamaGenerateRes) tea.Cmd {
	return func() tea.Msg {
		res, ok := <-ch
		if !ok {
			return consoleChatDoneMsg{ch: ch}
		}
		return consoleChatChunkMsg{ch: ch, Response: res.Response, Thinking: res.Thinking, Error: res.Error, Usage: res.Usage}
	}
}

// consoleChat asks the current model a single question, without touching the
// chat, and reports token counts and speed when the answer is complete.
func (m *model) consoleChat(prompt string) tea.Cmd {
	prompt = strings.TrimSpace(prompt)
	switch {
	case prompt == "":
		m.consolePrint("usage: :chat <your question>")
		return nil
	case m.isThinking:
		m.consolePrint("✗ A reply is being generated in the chat. Use :stop first.")
		return nil
	case m.ccChan != nil:
		m.consolePrint("✗ Another :chat reply is still running (:stop cancels it).")
		return nil
	case len(m.models) == 0 || m.cursor < 0 || m.cursor >= len(m.models):
		m.consolePrint("✗ No model selected yet. Use :switch <name> or pick one on the model screen.")
		return nil
	case m.isCloud() && m.apiKey() == "":
		m.consolePrint("✗ No " + backendLabel(m.backend) + " API key yet (press Ctrl+K on the model screen).")
		return nil
	}

	name := m.models[m.cursor]
	msgs := buildChatMessages([]ChatMessage{{Role: "You", Content: prompt}}, m.systemPrompt, nil)
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan OllamaGenerateRes)
	m.ccChan, m.ccCancel = ch, cancel
	m.ccPrompt, m.ccText, m.ccThinking, m.ccTokens = prompt, "", "", nil
	m.ccStart, m.ccFirst, m.ccUsage = time.Now(), time.Time{}, nil
	m.consolePrint(fmt.Sprintf("Asking %s (%s)...", name, backendLabel(m.backend)))

	var gen tea.Cmd
	switch {
	case m.isCloud():
		gen = startGenerateCloud(ctx, m.backend, m.apiKey(), m.cloudBaseURL(), name, msgs, nil, buildOptions(m.config, 0), nil, ch)
	case m.isLlamaCpp():
		gen = startGenerateLlamaCpp(ctx, m.config, name, msgs, buildOptions(m.config, 0), nil, ch)
	default:
		gen = startGenerate(ctx, m.host, name, msgs, nil, buildOptions(m.config, m.numCtxSetting()), ollamaKeepAlive(m.config), nil, ch)
	}
	return tea.Batch(gen, waitForConsoleChat(ch))
}

// endConsoleChat lets go of a :chat request without printing its result.
func (m *model) endConsoleChat() {
	if m.ccCancel != nil {
		m.ccCancel()
	}
	m.ccChan, m.ccCancel = nil, nil
	m.ccText, m.ccThinking, m.ccTokens = "", "", nil
	m.refreshConsole()
}

func (m *model) cancelConsoleChat() bool {
	if m.ccChan == nil {
		return false
	}
	m.endConsoleChat()
	return true
}

// finishConsoleChat prints the answer of a :chat prompt and its statistics.
func (m *model) finishConsoleChat() {
	total := time.Since(m.ccStart)
	text, thinking, u := m.ccText, m.ccThinking, m.ccUsage

	promptTokens, completion := 0, 0
	if u != nil {
		promptTokens, completion = u.Prompt, u.Completion
	}
	estimated := false
	if completion == 0 {
		completion = (len(text) + len(thinking)) / 4
		estimated = true
	}
	if promptTokens == 0 {
		promptTokens = (len(m.ccPrompt) + len(m.systemPrompt)) / 4
		estimated = true
	}

	speed := 0.0
	if u != nil && u.TokensPerSec > 0 {
		speed = u.TokensPerSec
	} else if !m.ccFirst.IsZero() {
		if gen := time.Since(m.ccFirst).Seconds(); gen > 0 {
			speed = float64(completion) / gen
		}
	}

	// What was sent, then the reply with one colour per token.
	sent := buildChatMessages([]ChatMessage{{Role: "You", Content: m.ccPrompt}}, m.systemPrompt, nil)
	lines := requestBlockLines(sent, m.plainTokens)
	lines = append(lines, "", "AI:")
	if strings.TrimSpace(thinking) != "" {
		lines = append(lines, fmt.Sprintf("  (thought for %d characters first)", len(thinking)))
	}
	toks := m.ccTokens
	exact := len(toks) > 0
	if !exact {
		toks = splitTokens(text)
	}
	painted, _ := paintTokens(toks, 0, m.plainTokens)
	body := trimBlankLines(strings.Split(painted, "\n"))
	if len(body) == 0 {
		body = []string{"(empty reply)"}
	}
	lines = append(lines, indentLines(body, "  ")...)
	if !exact {
		lines = append(lines, "  (the server sent no separate tokens, so the colours are a rough guess)")
	}
	mark := ""
	if estimated {
		mark = "~"
	}
	lines = append(lines,
		"",
		"Reply stats:",
		"  model:             "+m.currentModelName()+" ("+backendLabel(m.backend)+")",
		fmt.Sprintf("  prompt tokens:     %s%d", mark, promptTokens),
		fmt.Sprintf("  generated tokens:  %s%d", mark, completion),
	)
	if speed > 0 {
		lines = append(lines, fmt.Sprintf("  speed:             %.1f tokens/s", speed))
	}
	if !m.ccFirst.IsZero() {
		lines = append(lines, "  first token after: "+formatDuration(m.ccFirst.Sub(m.ccStart)))
	}
	lines = append(lines, "  total time:        "+formatDuration(total))
	if estimated {
		lines = append(lines, "  (~ means estimated at 4 characters per token: the server gave no count)")
	}

	if u != nil {
		m.addUsage(*u)
	} else if promptTokens > 0 || completion > 0 {
		// The server counts go to the run totals only. (addUsage also writes
		// them on the last AI reply, which is wrong for a :chat answer: it
		// did not go into the chat.)
		m.usagePrompt += promptTokens
		m.usageCompletion += completion
		m.usageReplies++
		m.lastUsage = UsageInfo{Prompt: promptTokens, Completion: completion, TokensPerSec: speed}
		m.checkBudget()
	}
	if m.ccCancel != nil {
		m.ccCancel()
	}
	m.ccChan, m.ccCancel = nil, nil // before printing, so the live copy disappears
	m.ccText, m.ccThinking, m.ccTokens = "", "", nil
	m.consolePrint(lines...)
}

// consoleStart starts the local Ollama server (like launching Ollama-TUI would).
func consoleStart(host string, cfg Config) tea.Cmd {
	return func() tea.Msg {
		if host != defaultHost {
			return consoleStartedMsg{lines: []string{"✗ I can only start a server on this computer (the current host is " + host + ")."}}
		}
		if ollamaReachable(host) {
			return consoleStartedMsg{ready: true, lines: []string{"✓ Ollama is already running at " + host + "."}}
		}
		path, err := exec.LookPath("ollama")
		if err != nil {
			return consoleStartedMsg{lines: []string{"✗ The ollama command was not found in your PATH. Install Ollama first."}}
		}
		cmd := ollamaServeCommand(path, cfg)
		if err := cmd.Start(); err != nil {
			return consoleStartedMsg{lines: []string{"✗ Could not start Ollama: " + err.Error()}}
		}
		for i := 0; i < 20 && !ollamaReachable(host); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if !ollamaReachable(host) {
			return consoleStartedMsg{cmd: cmd, lines: []string{"Started `ollama serve`, but it is not answering yet. Try :models in a moment."}}
		}
		return consoleStartedMsg{cmd: cmd, ready: true, lines: []string{fmt.Sprintf("✓ Started the Ollama server (pid %d). :kill stops it again.", cmd.Process.Pid)}}
	}
}

// consoleTop prints the load of this computer, with bars.
func consoleTop() tea.Cmd {
	return func() tea.Msg {
		_, first := readSystemStats(cpuTimes{}, false) // the CPU load needs two readings
		time.Sleep(300 * time.Millisecond)
		stats, _ := readSystemStats(first, true)
		lines := append([]string{"System load right now:"}, stats.Lines(24)...)
		return consoleOutMsg{lines}
	}
}

// --- Saved console logs ---

type consoleLogFile struct {
	SavedAt string `json:"saved_at"`
	Backend string `json:"backend"`
	Model   string `json:"model"`
	Usage   struct {
		ModelCalls      int `json:"model_calls"`
		PromptTokens    int `json:"prompt_tokens"`
		GeneratedTokens int `json:"generated_tokens"`
	} `json:"usage"`
	Lines []string `json:"lines"`
}

// sanitizeFileName keeps letters, digits, - _ and . and turns the rest into _.
func sanitizeFileName(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// consoleSave writes the console log to a .json file in the console folder.
func (m *model) consoleSave(name string) {
	dir := consoleLogDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		m.consolePrint("✗ " + err.Error())
		return
	}
	file := sanitizeFileName(name)
	if file == "" {
		file = "console_" + time.Now().Format("20060102_150405")
	}
	if !strings.HasSuffix(file, ".json") {
		file += ".json"
	}

	var log consoleLogFile
	log.SavedAt = time.Now().Format(time.RFC3339)
	log.Backend = backendLabel(m.backend)
	log.Model = m.currentModelName()
	log.Usage.ModelCalls = m.usageReplies
	log.Usage.PromptTokens = m.usagePrompt
	log.Usage.GeneratedTokens = m.usageCompletion
	log.Lines = stripANSILines(m.consoleLines)

	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		m.consolePrint("✗ " + err.Error())
		return
	}
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, data, 0600); err != nil {
		m.consolePrint("✗ " + err.Error())
		return
	}
	m.consolePrint("✓ Saved the console log to " + path)
}

// recentFiles returns the names of the newest .json files in dir (at most n).
func recentFiles(dir string, n int) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	if len(names) > n {
		names = names[:n]
	}
	return names
}

func (m *model) consoleLogs() {
	lines := []string{"Saved chats:        " + historyDir()}
	for _, f := range recentFiles(historyDir(), 5) {
		lines = append(lines, "  "+f)
	}
	lines = append(lines, "Saved console logs: "+consoleLogDir())
	for _, f := range recentFiles(consoleLogDir(), 5) {
		lines = append(lines, "  "+f)
	}
	lines = append(lines, "(:save [name] writes a console log, Shift+J in the chat saves the chat)")
	m.consolePrint(lines...)
}

// --- A hidden key sequence on the settings screen ---

var konamiCode = []string{"up", "up", "down", "down", "left", "right", "left", "right", "b", "a"}

// konamiStep feeds one key to the sequence tracker. swallow means the key was
// one of the letters and must not be typed into a field; open means the whole
// sequence and Enter were entered.
func konamiStep(progress int, key string) (next int, swallow, open bool) {
	if progress == len(konamiCode) {
		if key == "enter" {
			return 0, true, true
		}
		progress = 0
	}
	if key == konamiCode[progress] {
		progress++
		return progress, key == "b" || key == "a", false
	}
	if key == konamiCode[0] {
		return 1, false, false
	}
	return 0, false, false
}
