package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const maxConsoleLines = 4000 // a conversation dump (:chat, :dump) can be long

type consoleOutMsg struct{ lines []string }
type consoleKilledMsg struct{ lines []string }

func newConsoleInput() textinput.Model {
	ti := textinput.New()
	ti.Prompt = ": "
	ti.Placeholder = "help"
	ti.CharLimit = 200
	return ti
}

// parseConsole splits ":switch gemma3:4b" into "switch" and "gemma3:4b".
// The leading colon is optional.
func parseConsole(line string) (cmd, arg string) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ":"))
	if line == "" {
		return "", ""
	}
	parts := strings.SplitN(line, " ", 2)
	cmd = strings.ToLower(parts[0])
	if len(parts) == 2 {
		arg = strings.TrimSpace(parts[1])
	}
	return cmd, arg
}

// resolveModel finds a model by its exact name, or by a part of the name as
// long as only one model contains it.
func resolveModel(name string, models []string) (int, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return -1, fmt.Errorf("usage: :switch <model name>")
	}
	for i, candidate := range models {
		if strings.ToLower(candidate) == name {
			return i, nil
		}
	}
	var hits []int
	for i, candidate := range models {
		if strings.Contains(strings.ToLower(candidate), name) {
			hits = append(hits, i)
		}
	}
	switch len(hits) {
	case 0:
		return -1, fmt.Errorf("no model matches %q", name)
	case 1:
		return hits[0], nil
	}
	shown := make([]string, 0, 6)
	for _, i := range hits {
		if len(shown) == 5 {
			shown = append(shown, "...")
			break
		}
		shown = append(shown, models[i])
	}
	return -1, fmt.Errorf("%q matches several models: %s", name, strings.Join(shown, ", "))
}

// capLines keeps only the last max lines (and lets go of the old ones).
func capLines(lines []string, max int) []string {
	if len(lines) > max {
		return append([]string(nil), lines[len(lines)-max:]...)
	}
	return lines
}

func consoleHelp() []string {
	return []string{
		"Commands (the leading : is optional):",
		"  :help             this list",
		"  :status           backend, model, server and chat summary",
		"  :chat <prompt>    ask the current model one question: shows what was sent, the reply token by token, and the stats",
		"  :chat             (no prompt) the whole chat as the model receives it, with the tokens coloured",
		"  :dump [full]      like :chat without a prompt; :dump full shows every line of long messages",
		"  :ctx              what fills the context window: the size of every message",
		"  :compact [keep]   sum up the older part of the chat and keep the last few messages (6 by default)",
		"  :cost             tokens of this run, and what they cost at your prices",
		"  :price [in out]   show or set your prices (dollars per million tokens; :price clear), or just :price 3 15",
		"  :budget [amount]  show or set a cost warning for this run (:budget 2, or :budget clear)",
		"  :colors [on|off]  yellow/green token colours",
		"  :tokens           token usage of this run and the context window",
		"  :top              CPU, RAM, swap and GPU usage right now, with bars",
		"  :images           list the pictures of this chat",
		"  :view [n|path]    show a picture (inline in kitty, Ghostty, WezTerm, iTerm2; otherwise in the default viewer)",
		"  :copy             copy the last AI reply to the clipboard",
		"  :export [name]    save the chat as a Markdown file",
		"  :limits [on|off]  size caps for attachments and calculator expressions (on by default; :limits alone shows the state)",
		"  :vulkan [on|off]  optional Vulkan acceleration for a local Ollama server (off by default; needs a server restart)",
		"  :writes [on|off]  experimental: let the model create and edit files, each change behind a y/n question (:writes alone shows the state)",
		"  :set [key value]  show or change temp, top_p, top_k or ctx",
		"  :system [text]    show, set or clear the system prompt (:system clear)",
		"  :models [text]    list the models (optionally only those containing text)",
		"  :show [model]     details about a model (default: the current one)",
		"  :ps               models loaded in memory right now (Ollama)",
		"  :unload [model]   free a model from memory (Ollama; all of them by default)",
		"  :instant-unload [on|off]  unload the previous model when switching models (automatic, on or off; saved)",
		"  :idle-timeout [min]  how long Ollama keeps a model loaded after its last request (1-1440; saved)",
		"  :cpp-dir [path]  model folder of the llama.cpp backend",
		"  :cpp-server [path]  llama-server binary (empty = from PATH)",
		"  :cpp-port [n]  local llama.cpp server port (default 8080)",
		"  :cpp-gpu [n]  GPU layers for llama.cpp (0 = CPU only)",
		"  :keep-gguf [on|off]  keep the source GGUF after a verified Ollama import",
		"  :switch <name>    switch to another model (a part of the name is enough)",
		"  :start            start the local Ollama server",
		"  :stop             stop the reply that is being generated",
		"  :kill             stop the Ollama server, if ollama-tui started it",
		"  :save [name]      save this console log as a .json file",
		"  :logs             where chats and console logs are saved, and the latest files",
		"  :trash [restore|empty]  deleted chats: list them, put one back, or empty the folder",
		"  :clear            clear this screen",
		"  :exit             close the console (Esc or Ctrl+G work too)",
	}
}

// styleConsoleLine colours one console line, the way the console draws it.
func styleConsoleLine(l string) string {
	switch {
	case strings.HasPrefix(l, "> "):
		return barUserStyle.Render(l)
	case strings.HasPrefix(l, "✗"):
		return redStyle.Render(l)
	case strings.HasPrefix(l, "✓"):
		return greenStyle.Render(l)
	}
	return l
}

// styleConsoleLines colours a whole slice of lines.
func styleConsoleLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = styleConsoleLine(l)
	}
	return out
}

func (m *model) consolePrint(lines ...string) {
	for _, l := range lines {
		m.consoleLines = append(m.consoleLines, l)
		m.consoleStyled = append(m.consoleStyled, styleConsoleLine(l))
	}
	if len(m.consoleLines) > maxConsoleLines {
		m.consoleLines = capLines(m.consoleLines, maxConsoleLines)
		m.consoleStyled = capLines(m.consoleStyled, maxConsoleLines)
	}
	m.refreshConsole()
}

func (m *model) refreshConsole() {
	// The coloured lines are kept as they are printed, so a :chat reply that
	// streams in does not restyle every line of the screen for every token.
	if len(m.consoleStyled) != len(m.consoleLines) {
		m.consoleStyled = styleConsoleLines(m.consoleLines)
	}
	styled := m.consoleStyled
	if m.ccChan != nil && m.ccText != "" {
		// The reply of a :chat prompt, shown while it streams in (one colour per token).
		toks := m.ccTokens
		if len(toks) == 0 {
			toks = splitTokens(m.ccText)
		}
		live, _ := paintTokens(toks, 0, m.plainTokens)
		styled = append(append(make([]string, 0, len(styled)+1), styled...), "AI: "+live)
	}
	m.consoleVP.SetContent(lipgloss.NewStyle().Width(m.consoleVP.Width).Render(strings.Join(styled, "\n")))
	m.consoleVP.GotoBottom()
}

func (m *model) openConsole() {
	m.console = true
	m.consoleIn.SetValue("")
	m.consoleIn.Focus()
	if len(m.consoleLines) == 0 {
		m.consolePrint("Ollama-TUI console. Type :help for the commands, Esc goes back.", "")
	}
}

func (m *model) closeConsole() {
	m.console = false
	m.consoleIn.Blur()
}

func (m model) consoleView() string {
	gray := lipgloss.NewStyle().Foreground(colorGray)
	w := m.pageInnerWidth()
	rule := gray.Render(strings.Repeat("─", w-2))
	title := aiLabelStyle.Render("Console") + gray.Render(" • "+backendLabel(m.backend)+" • "+m.currentModelName())
	hint := keyHelp([][2]string{
		{":help", "for commands"}, {"Up/Down", "command history"}, {"PgUp/PgDn", "scroll"}, {"Esc/Ctrl+G", "closes"},
	}, w)
	return m.clampToWindow(m.pageStyle().Render(lipgloss.JoinVertical(lipgloss.Left, title, "", rule, m.consoleVP.View(), rule, m.consoleIn.View(), "", hint)))
}

// updateConsoleKey handles one key press while the console is open.
func (m *model) updateConsoleKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+g":
		m.closeConsole()
		return nil
	case "enter":
		line := strings.TrimSpace(m.consoleIn.Value())
		m.consoleIn.SetValue("")
		if line == "" {
			return nil
		}
		m.consoleHist = capLines(append(m.consoleHist, line), 100)
		m.consoleHistPos = len(m.consoleHist)
		m.consolePrint("> " + line)
		return m.runConsole(line)
	case "up":
		if m.consoleHistPos > 0 {
			m.consoleHistPos--
			m.consoleIn.SetValue(m.consoleHist[m.consoleHistPos])
			m.consoleIn.CursorEnd()
		}
		return nil
	case "down":
		if m.consoleHistPos < len(m.consoleHist)-1 {
			m.consoleHistPos++
			m.consoleIn.SetValue(m.consoleHist[m.consoleHistPos])
			m.consoleIn.CursorEnd()
		} else {
			m.consoleHistPos = len(m.consoleHist)
			m.consoleIn.SetValue("")
		}
		return nil
	case "pgup":
		m.consoleVP.LineUp(m.consoleVP.Height / 2)
		return nil
	case "pgdown":
		m.consoleVP.LineDown(m.consoleVP.Height / 2)
		return nil
	}
	var cmd tea.Cmd
	m.consoleIn, cmd = m.consoleIn.Update(msg)
	return cmd
}

func (m *model) runConsole(line string) tea.Cmd {
	cmd, arg := parseConsole(line)
	switch cmd {
	case "":
	case "help", "h", "?":
		m.consolePrint(consoleHelp()...)
	case "exit", "quit", "q", "back":
		m.closeConsole()
	case "clear", "cls":
		m.consoleLines = nil
		m.consoleStyled = nil
		m.refreshConsole()
	case "status":
		m.consolePrint(m.statusLines()...)
	case "tokens", "usage":
		m.consolePrint(m.tokenLines()...)
	case "stop":
		switch {
		case m.stopGeneration():
			m.consolePrint("✓ Stopped the reply.")
		case m.cancelConsoleChat():
			m.consolePrint("✓ Stopped the :chat reply.")
		default:
			m.consolePrint("Nothing is being generated right now.")
		}
	case "switch", "model":
		return m.consoleSwitch(arg)
	case "models", "ls":
		return m.consoleModels(arg)
	case "show", "info":
		return m.consoleShow(arg)
	case "ps":
		if !m.isOllama() {
			m.consolePrint("✗ :ps only works with local Ollama (press Ctrl+B on the model screen to switch).")
			return nil
		}
		return consolePS(m.host)
	case "unload":
		if !m.isOllama() {
			m.consolePrint("✗ :unload only works with local Ollama (press Ctrl+B on the model screen to switch).")
			return nil
		}
		return consoleUnload(m.host, arg)
	case "instant-unload", "instantunload":
		m.consoleInstantUnload(arg)
	case "idle-timeout", "idletimeout", "keep-alive", "keepalive":
		m.consoleIdleTimeout(arg)
	case "kill":
		return m.consoleKill()
	case "start":
		return consoleStart(m.host, m.config)
	case "chat", "ask":
		if arg == "" { // no prompt: show the whole chat instead
			m.consolePrint(m.dumpLines(dumpOptions{bodies: true})...)
			return nil
		}
		return m.consoleChat(arg)
	case "dump":
		m.consolePrint(m.dumpLines(dumpOptions{bodies: true, full: strings.EqualFold(arg, "full")})...)
	case "ctx", "context":
		m.consolePrint(m.dumpLines(dumpOptions{})...)
	case "writes", "write":
		m.consoleWrites(arg)
	case "cost", "spend", "money":
		m.consoleCost()
	case "price", "prices":
		m.consolePrice(arg)
	case "budget", "limit":
		m.consoleBudget(arg)
	case "compact", "summarise", "summarize":
		m.consolePrint(fmt.Sprintf("Summing up the older part of the chat (keeping the last %d messages)…", compactKeepFromArg(arg)))
		return m.compactCmd(compactKeepFromArg(arg))
	case "colors", "colours", "color":
		m.consoleColors(arg)
	case "images", "imgs":
		m.consoleImages()
	case "view", "img", "image":
		return m.consoleViewImage(arg)
	case "copy":
		m.consoleCopy()
	case "export":
		m.consoleExport(arg)
	case "limits":
		m.consoleLimits(arg)
	case "vulkan":
		m.consoleVulkan(arg)
	case "cpp-dir", "cpp-models", "llamacpp-dir", "llamacpp-models":
		m.consoleLlamaCppDir(arg)
	case "cpp-server", "llamacpp-server":
		m.consoleLlamaCppServer(arg)
	case "cpp-port", "llamacpp-port":
		m.consoleLlamaCppPort(arg)
	case "cpp-gpu", "cpp-ngl", "llamacpp-gpu", "llamacpp-ngl":
		m.consoleLlamaCppGPU(arg)
	case "keep-gguf", "keepgguf":
		m.consoleKeepGGUF(arg)
	case "set":
		m.consoleSet(arg)
	case "system", "sys":
		m.consoleSystem(arg)
	case "top":
		return consoleTop()
	case "save":
		m.consoleSave(arg)
	case "logs", "path":
		m.consoleLogs()
	case "trash", "deleted":
		m.consoleTrash(arg)
	case "sudo":
		m.consolePrint("Nice try.")
	case "doas":
		m.consolePrint("Nice try (Secure Edition ™)")
	case "llama":
		m.consolePrint("cpp")
	default:
		m.consolePrint(fmt.Sprintf("✗ Unknown command %q. Type :help.", cmd))
	}
	return nil
}

func (m model) statusLines() []string {
	used, pct, _ := m.tokenMeter()
	lines := []string{
		"Backend:    " + backendLabel(m.backend),
		"Server:     " + m.endpointLabel(),
		"Model:      " + m.currentModelName(),
		fmt.Sprintf("Abilities:  vision=%v  thinking=%v  tools=%v", m.supportsVision, m.supportsThinking, m.supportsTools),
		fmt.Sprintf("Context:    ~%d / %d tokens (%.0f%%)", used, m.effectiveCtx(), pct),
		fmt.Sprintf("Chat:       %d messages", len(m.messages)),
	}
	switch {
	case m.isCloud() && m.apiKey() != "":
		lines = append(lines, "API key:    set")
	case m.isCloud():
		lines = append(lines, "API key:    missing (press Ctrl+K on the model screen)")
	case m.ollamaCmd != nil && m.ollamaCmd.Process != nil:
		lines = append(lines, fmt.Sprintf("Ollama:     started by ollama-tui (pid %d)", m.ollamaCmd.Process.Pid))
	case m.isOllama():
		lines = append(lines, "Ollama:     not started by ollama-tui")
	case m.isLlamaCpp():
		if llamaCppServerRunning() {
			lines = append(lines, "llama.cpp:  llama-server started by Vicunia")
		} else {
			lines = append(lines, "llama.cpp:  llama-server is not running")
		}
	}
	if m.config.Vulkan {
		lines = append(lines, "Vulkan:     on (restart Ollama for it to take effect)")
	} else {
		lines = append(lines, "Vulkan:     off")
	}
	if m.isLlamaCpp() {
		lines = append(lines, "llama.cpp:  models "+llamacppModelsDir(m.config))
		lines = append(lines, fmt.Sprintf("llama.cpp:  server %s, port %d, GPU layers %d", m.config.LlamaCppServerPath, llamacppPort(m.config), m.config.LlamaCppGPULayers))
	}
	if m.isThinking {
		lines = append(lines, "Reply:      being generated...")
	}
	return lines
}

func (m model) tokenLines() []string {
	used, pct, _ := m.tokenMeter()
	lines := []string{}
	if m.usageReplies == 0 {
		lines = append(lines, "No token counts yet: send a message first.")
	} else {
		lines = append(lines,
			"Token usage in this run (as reported by the server):",
			fmt.Sprintf("  model calls:       %d", m.usageReplies),
			fmt.Sprintf("  prompt tokens:     %d", m.usagePrompt),
			fmt.Sprintf("  generated tokens:  %d", m.usageCompletion),
			fmt.Sprintf("  total:             %d", m.usagePrompt+m.usageCompletion),
		)
		if t := m.costText(); t != "" {
			lines = append(lines, "Cost of this run at your prices: "+t+" (:cost for the details)")
		}
		last := fmt.Sprintf("Last reply: %d prompt + %d generated tokens", m.lastUsage.Prompt, m.lastUsage.Completion)
		if m.lastUsage.TokensPerSec > 0 {
			last += fmt.Sprintf(", %.1f tokens/s", m.lastUsage.TokensPerSec)
		}
		lines = append(lines, last)
	}
	lines = append(lines, fmt.Sprintf("Context window: ~%d / %d tokens (%.0f%%), estimated at 4 characters per token", used, m.effectiveCtx(), pct))
	return lines
}

func (m *model) consoleSwitch(arg string) tea.Cmd {
	idx, err := resolveModel(arg, m.models)
	if err != nil {
		m.consolePrint("✗ " + err.Error())
		return nil
	}
	if m.isThinking {
		m.consolePrint("✗ A reply is being generated. Use :stop first.")
		return nil
	}
	name := m.models[idx]
	if m.isCloud() && m.apiKey() == "" {
		m.consolePrint("✗ No " + backendLabel(m.backend) + " API key yet (press Ctrl+K on the model screen).")
		return nil
	}

	prev := m.currentModelName() // the model the user leaves
	m.cursor = idx
	m.rememberModel(name)
	m.filter = ""
	m.filterMode = false
	m.filterInput.SetValue("")
	note := "Switched model to: " + name
	if len(m.messages) == 0 {
		note = "Loaded model: " + name
	}
	m.messages = append(m.messages, ChatMessage{Role: "System", Content: note})
	if m.state == stateSelectModel { // like pressing Enter on the model screen
		m.state = stateChat
		m.focusMode = "textarea"
		m.textarea.Focus()
	}
	m.isSwitchingModel = false
	m.updateViewport()
	m.consolePrint("✓ " + note)

	switch {
	case m.isCloud():
		m.applyCaps(m.cloudCaps(name))
		return nil
	case m.isLlamaCpp():
		m.applyCaps(modelCapabilitiesMsg{model: name})
		return m.modelSwitchUnload(prev, name)
	default:
		return tea.Batch(fetchCapabilities(m.host, name), m.modelSwitchUnload(prev, name))
	}
}
