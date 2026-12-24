package main

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// renderScrollableList draws at most maxHeight rows of a list and keeps the
// picked row in view: the window of rows moves with the cursor while the
// user moves with j/k or the arrow keys. The "more" lines above and below
// are part of the budget, so the result never has more lines than maxHeight
// (one row is the minimum). This is what makes the lists scroll.
func (m model) renderScrollableList(items []string, cursor int, maxHeight int) string {
	if maxHeight < 1 {
		maxHeight = 1
	}
	if len(items) == 0 {
		return ""
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(items) {
		cursor = len(items) - 1
	}
	// Rows to show, with room for the "more" lines above and below.
	// The window follows the cursor: it puts the picked row at the bottom
	// edge when the cursor moves down past it, and at the top when it
	// moves up past it.
	show := maxHeight
	start := 0
	if cursor >= show {
		start = cursor - show + 1
	}
	// Trim until the rows plus the needed indicator lines fit the budget.
	for start+show > len(items) && show > 1 {
		show--
	}
	for {
		need := show
		if start > 0 {
			need++
		}
		if start+show < len(items) {
			need++
		}
		if need <= maxHeight || show <= 1 {
			break
		}
		show--
		if cursor >= start+show {
			start = cursor - show + 1
		}
	}
	if start < 0 {
		start = 0
	}
	end := start + show
	if end > len(items) {
		end = len(items)
	}
	// The "more" lines are dropped when the budget is too small for them (below 3).
	showAbove := start > 0 && maxHeight >= 3
	showBelow := end < len(items) && maxHeight >= 3
	// Every item stays on one row: a wrapped row broke the height budget,
	// and the clamp could then cut the picked row off the screen.
	// The room is the frame's width less its padding and the 2-column marker.
	row := func(i int) string {
		line := strings.ReplaceAll(items[i], "\n", " ")
		if m.width > 8 {
			line = ansi.Truncate(line, max(1, m.pageInnerWidth()-4), "…")
		}
		return line
	}
	var s strings.Builder
	if showAbove {
		s.WriteString(fmt.Sprintf("  \u2191 (%d more)\n", start))
	}
	for i := start; i < end; i++ {
		if i == cursor {
			s.WriteString(listCursorStyle.Render("> " + row(i)))
			s.WriteString("\n")
			continue
		}
		s.WriteString("  ")
		s.WriteString(row(i))
		s.WriteString("\n")
	}
	if showBelow {
		s.WriteString(fmt.Sprintf("  \u2193 (%d more)\n", len(items)-end))
	}
	return s.String()
}

// chatHelpText is the shortcut help line under the chat input, in
// [LIST] and [CHAT] mode. It shows only the most used keys; the full
// list is in the cheatsheet (Ctrl+H, see shortcutsView below). keyHelp
// lays it out; at narrow widths it takes more lines, which is why the
// window handler sizes the message area with chatHelpLines below.
func (m model) chatHelpText() string {
	if m.focusMode == "list" {
		pairs := [][2]string{
			{"w/z/s", "scroll"}, {"S", "switch"}, {"C", "copy"}, {"Tab", "for chat"},
			{"Ctrl+H", "shortcuts"},
		}
		return m.taggedHelp(aiLabelStyle.Render("[LIST]")+" ", pairs)
	}
	prefix := ""
	if len(m.attachments) > 0 {
		prefix = lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(fmt.Sprintf("[%d Attached]", len(m.attachments))) + " "
	}
	pairs := [][2]string{
		{"Tab", "for list"},
	}
	if m.supportsThinking {
		pairs = append(pairs, [2]string{"Alt+T", "view thoughts"})
	}
	pairs = append(pairs,
		[2]string{"Ctrl+F", "attach file"}, [2]string{"Alt+Enter", "new line"},
		[2]string{"Ctrl+H", "shortcuts"})
	return m.taggedHelp(prefix+aiLabelStyle.Render("[CHAT]")+" ", pairs)
}

// taggedHelp puts the mode tag before the shortcut columns and indents the
// following rows by the tag's width, so the columns line up.
func (m model) taggedHelp(tag string, pairs [][2]string) string {
	tagW := lipgloss.Width(tag)
	help := keyHelp(pairs, max(1, m.width-4-tagW))
	return tag + strings.ReplaceAll(help, "\n", "\n"+strings.Repeat(" ", tagW))
}

// chatHelpLines is how many rows the area under the input takes now,
// measured from what is really drawn (wrapped status messages included).
func (m model) chatHelpLines() int {
	return lipgloss.Height(m.statusView())
}

// statusView draws the area under the chat input.
func (m model) statusView() string {
	var statusText string
	yellow := lipgloss.NewStyle().Foreground(colorYellow).Bold(true)
	if m.searchMode {
		tag := yellow.Render("[FIND]") + " "
		hint := grayText("  Enter keep • Esc clear")
		in := m.searchInput // a copy: only the drawn width changes
		room := m.width - 4 - lipgloss.Width(tag) - lipgloss.Width(in.Prompt) - 1
		if w := room - lipgloss.Width(hint); w >= 10 {
			in.Width = w
		} else {
			in.Width = max(1, room)
			hint = "\n" + strings.TrimLeft(hint, " ")
		}
		statusText = tag + in.View() + hint
	} else if m.missedNew && !m.autoScroll {
		statusText = yellow.Render("↓ New messages") + grayText("  PgDn to follow")
	} else if m.statusMsg != "" {
		color := colorGreen
		if m.statusIsError {
			color = colorRed
		}
		statusText = lipgloss.NewStyle().Foreground(color).Render(m.statusMsg)
	} else if m.isThinking {
		statusText = lipgloss.NewStyle().Foreground(colorRed).Render(m.generatingStatus())
	} else {
		statusText = m.chatHelpText()
	}
	return statusStyle.Width(m.width - 2).Render(statusText)
}

// fitChat gives the message area exactly the rows that the header, the input
// box and the status area leave. It runs after every update, because the
// status area changes height without a window resize.
func (m *model) fitChat() {
	if m.state != stateChat || m.width <= 0 || m.height <= 0 || m.cursor < 0 || m.cursor >= len(m.models) {
		return
	}
	h := m.height - lipgloss.Height(m.headerView(m.models[m.cursor])) -
		lipgloss.Height(textareaStyle.Render(m.textarea.View())) - m.chatHelpLines()
	h = max(1, h)
	if h == m.viewport.Height {
		return
	}
	m.viewport.Height = h
	m.updateViewport()
	if m.autoScroll {
		m.viewport.GotoBottom()
	}
}

// --- Ctrl+H cheatsheet ---

// shortcutsText is the whole cheatsheet, one line per key. It is split
// into sections so a wide window can put Chat and List side by side:
// the first section is the Chat keys, the rest follow below it. The
// order matches the old bottom bar, plus the keys it never showed.
func (m model) shortcutsSections() [][]string {
	chat := [][2]string{
		{"Enter", "send"},
		{"Alt+Enter / Ctrl+J", "new line"},
		{"Tab / Esc", "list mode"},
		{"Ctrl+F", "attach file"},
		{"Ctrl+L", "manage attachments"},
		{"Alt+C", "copy last answer"},
		{"Ctrl+U", "snippets"},
		{"PgUp/PgDn", "scroll"},
		{"Alt+S", "stop reply"},
		{"Ctrl+G", "console"},
		{"Ctrl+H", "this cheatsheet"},
		{"Ctrl+C", "quit (asks first)"},
	}
	if m.supportsThinking {
		chat = append(chat,
			[2]string{"Ctrl+T", "thinking on/off"},
			[2]string{"Alt+T", "show thoughts"})
	}
	if m.supportsTools {
		chat = append(chat, [2]string{"Ctrl+Y", "tools on/off"})
	}
	list := [][2]string{
		{"Tab / Esc", "chat mode"},
		{"w/z/s", "scroll"},
		{"↑/↓ or j/k", "select message"},
		{"C", "copy message"},
		{"T", "select text"},
		{"V", "view image"},
		{"R", "ask again"},
		{"E", "edit question"},
		{"/", "find in chat"},
		{"n/p", "next/prev match"},
		{"N", "new chat"},
		{"S", "switch model"},
		{"P", "settings"},
		{"J", "save chat"},
		{"B", "branch here"},
		{"Ctrl+O", "history"},
		{":", "console"},
		{"Ctrl+L", "manage attachments"},
	}
	if m.supportsThinking {
		list = append(list, [2]string{"Ctrl+T", "thinking on/off"})
	}
	if m.supportsTools {
		list = append(list, [2]string{"Ctrl+Y", "tools on/off"})
	}
	console := [][2]string{
		{"Ctrl+G or :", "open console"},
		{"Esc / Ctrl+G", "close console"},
		{":help", "console commands"},
		{":vulkan on|off", "optional Vulkan acceleration"},
		{":instant-unload on|off", "unload the previous model on a switch"},
		{":idle-timeout <min>", "how long Ollama keeps a model loaded"},
		{":cpp-dir <path>", "llama.cpp model folder"},
		{":keep-gguf on|off", "keep the GGUF after an Ollama import"},
		{"↑/↓", "command history"},
		{"PgUp/PgDn", "scroll"},
	}
	toLines := func(title string, pairs [][2]string) []string {
		lines := []string{aiLabelStyle.Render(title)}
		for _, p := range pairs {
			lines = append(lines, shortcutRow(p[0], p[1]))
		}
		return lines
	}
	return [][]string{
		toLines("Chat mode", chat),
		toLines("List mode", list),
		toLines("Console", console),
	}
}

// shortcutRow is one cheatsheet line: the key in cyan, the fixed spaces,
// then what it does in grey.
func shortcutRow(key, what string) string {
	k := lipgloss.NewStyle().Foreground(colorCyan).Bold(true).Render(key)
	pad := 18 - lipgloss.Width(k)
	if pad < 1 {
		pad = 1
	}
	return k + strings.Repeat(" ", pad) + lipgloss.NewStyle().Foreground(colorGray).Render(what)
}

// shortcutsVisibleRows is how many content lines fit inside the box at
// the current window size: the box has a border, 2 padding lines and a
// title line inside, plus the footer line, all kept inside the window
// height. It never goes below 1, so a very short window still shows
// the cheatsheet.
func (m model) shortcutsVisibleRows() int {
	if m.height <= 0 {
		return 1
	}
	// height - box border (2) - padding (2) - title + gap (2) - footer (2)
	rows := m.height - 8
	if rows < 1 {
		rows = 1
	}
	return rows
}

// shortcutsContent flattens the sections into one scrollable list and
// keeps the two-column layout on wide windows: Chat on the left, List
// beside it, Console below both. Narrow windows stack the sections.
func (m model) shortcutsContent(width int) []string {
	secs := m.shortcutsSections()
	if width < 72 || len(secs) < 3 {
		var out []string
		for i, s := range secs {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, s...)
		}
		return out
	}
	// Two columns: Chat and List side by side, Console below.
	left, right := secs[0], secs[1]
	n := len(left)
	if len(right) > n {
		n = len(right)
	}
	colW := 0
	for _, line := range append(append([]string{}, left...), right...) {
		if w := lipgloss.Width(line); w > colW {
			colW = w
		}
	}
	var out []string
	for i := 0; i < n; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		pad := colW - lipgloss.Width(l)
		if pad < 2 {
			pad = 2
		}
		out = append(out, l+strings.Repeat(" ", pad)+r)
	}
	out = append(out, "")
	out = append(out, secs[2]...)
	return out
}

// shortcutsView draws the cheatsheet modal: a bordered, padded box with
// the title "Keyboard Shortcuts", centred in the window. The normal
// chat stays behind it (the box takes no background of its own), the
// content scrolls inside, and a footer line names the closing keys.
// The size follows the window, so a resize re-centres and re-crops it.
func (m model) shortcutsView() string {
	w := m.width
	if w < 20 {
		w = 20
	}
	h := m.height
	if h < 6 {
		h = 6
	}
	innerW := w - 8
	if innerW < 12 {
		innerW = 12
	}
	if innerW > 84 {
		innerW = 84
	}
	content := m.shortcutsContent(innerW)
	visible := m.shortcutsVisibleRows()
	start := m.shortcutsScroll
	if start < 0 {
		start = 0
	}
	maxStart := len(content) - visible
	if maxStart < 0 {
		maxStart = 0
	}
	if start > maxStart {
		start = maxStart
	}
	end := start + visible
	if end > len(content) {
		end = len(content)
	}
	shown := content[start:end]
	// Keep the box inside the window height on a very short terminal:
	// the clamp below takes at most this many lines.
	boxMax := h - 2
	if boxMax < 3 {
		boxMax = 3
	}
	title := aiLabelStyle.Render("Keyboard Shortcuts")
	footer := grayText("Esc/Ctrl+H close  •  " + appName + " " + Version)
	rows := append([]string{title, ""}, shown...)
	rows = append(rows, "", footer)
	if len(rows) > boxMax {
		// Drop content lines from the middle so the title, the footer
		// and the border always stay on screen.
		keepHead := 2
		keepTail := boxMax - keepHead
		if keepTail < 1 {
			keepTail = 1
		}
		rows = append(rows[:keepHead:keepHead], rows[len(rows)-keepTail:]...)
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorGray).
		Padding(1, 2).
		Width(innerW).
		Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
	return m.clampToWindow(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box))
}

// updateShortcutsKey handles keys while the cheatsheet is open: Ctrl+H,
// Esc or Enter close it, and the arrow and page keys scroll. Every
// other key is swallowed, so typing cannot leak into the chat.
func (m model) updateShortcutsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	content := m.shortcutsContent(m.shortcutsWidth())
	visible := m.shortcutsVisibleRows()
	maxStart := len(content) - visible
	if maxStart < 0 {
		maxStart = 0
	}
	switch msg.String() {
	case "ctrl+h", "esc", "enter":
		m.showShortcuts = false
		m.shortcutsScroll = 0
		return m, nil, true
	case "up", "k":
		if m.shortcutsScroll > 0 {
			m.shortcutsScroll--
		}
	case "down", "j":
		if m.shortcutsScroll < maxStart {
			m.shortcutsScroll++
		}
	case "pgup":
		m.shortcutsScroll -= visible
		if m.shortcutsScroll < 0 {
			m.shortcutsScroll = 0
		}
	case "pgdown":
		m.shortcutsScroll += visible
		if m.shortcutsScroll > maxStart {
			m.shortcutsScroll = maxStart
		}
	case "home", "g":
		m.shortcutsScroll = 0
	case "end", "G":
		m.shortcutsScroll = maxStart
	case "ctrl+c":
		// The quit question keeps its meaning, like everywhere else.
		return m, nil, false
	}
	if m.shortcutsScroll < 0 {
		m.shortcutsScroll = 0
	}
	if m.shortcutsScroll > maxStart {
		m.shortcutsScroll = maxStart
	}
	return m, nil, true
}

// shortcutsWidth is the box width the cheatsheet uses at this window
// size. updateShortcutsKey and shortcutsView must agree on it, or the
// scroll range (and the stacked vs two-column choice) would differ.
func (m model) shortcutsWidth() int {
	w := m.width
	if w < 20 {
		w = 20
	}
	innerW := w - 8
	if innerW < 12 {
		innerW = 12
	}
	if innerW > 84 {
		innerW = 84
	}
	return innerW
}

// trimTrailing removes the blanks at the end of every line, so a mouse
// selection does not copy empty space. The viewport pads its lines to its
// width, and the text was padded when it was wrapped.
func trimTrailing(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

// plainWrap wraps text to width with no colours and no markdown. The
// result still holds trailing blanks, but the text view trims them when
// it draws (see the stateSelectText branch of View).
func plainWrap(text string, width int) string {
	if width < 10 {
		width = 10
	}
	return lipgloss.NewStyle().Width(width).Render(text)
}

// selectTitle is the first line of the text view: who wrote the message
// and that a mouse selection copies plain text. It wraps at the window
// width, like the rest of the view.
func (m model) selectTitle() string {
	who := "Message"
	if i := m.selectMsgIndex; i >= 0 && i < len(m.messages) {
		switch m.messages[i].Role {
		case "You":
			who = "Your message"
		case "AI":
			who = "AI answer"
		case "Tool":
			who = "Tool result"
		}
	}
	title := aiLabelStyle.Render(who) + " " + grayText("(plain text - select it with your mouse)")
	if m.width > 0 {
		title = lipgloss.NewStyle().Width(m.width).Render(title)
	}
	return title
}

// selectHelpText is the help line of the text view. It lives in one place
// because sizeSelectView needs its line count (it wraps on narrow windows).
func (m model) selectHelpText() string {
	return keyHelp([][2]string{
		{"↑/↓", "line"}, {"PgUp/PgDn", "page"}, {"Home/End", "start/end"}, {"Esc/Enter", "back"},
	}, m.width)
}

// sizeSelectView sizes the plain-text view to the whole window and wraps the
// text again at the new width. It runs when the view opens and on a resize.
// The height leaves room for the title, one blank line and the help text,
// however many lines those take now.
func (m *model) sizeSelectView() {
	w := m.width
	if w < 1 {
		w = m.selectVP.Width
	}
	if w < 1 {
		w = 80 // before the first window-size message: a sensible default
	}
	m.selectVP.Width = w
	chrome := 1 // the blank line under the title
	chrome += strings.Count(m.selectTitle(), "\n") + 1
	chrome += strings.Count(m.selectHelpText(), "\n") + 1
	m.selectVP.Height = m.height - chrome
	if m.selectVP.Height < 1 {
		m.selectVP.Height = 1
	}
	m.selectVP.SetContent(plainWrap(m.selectText, m.selectVP.Width))
}

// openSelectText shows one message alone in plain text, so the terminal's own
// selection can copy just a part of it.
func (m *model) openSelectText(i int) {
	if i < 0 || i >= len(m.messages) {
		return
	}
	msg := m.messages[i]
	text := msg.Content
	if msg.Role == "Tool" {
		text = msg.ToolName + " → " + msg.Content
	}
	if msg.Thinking != "" && m.showThinking {
		text = "[Thinking]\n" + msg.Thinking + "\n\n" + text
	}
	m.selectMsgIndex = i
	m.selectText = text
	m.sizeSelectView()
	m.selectVP.GotoTop()
	m.state = stateSelectText
}

// The settings labels share one column, wide enough for the longest one.
// Below settingsStackWidth the label goes above its field instead.
const (
	settingsCol        = 31
	settingsStackWidth = settingsCol + 11
)

func (m model) View() string {
	if m.showShortcuts && m.state == stateChat {
		return m.shortcutsView()
	}
	if m.console {
		return m.consoleView()
	}
	if m.state == stateAlpaca {
		return m.alpaca.View()
	}
	if m.err != nil {
		return fmt.Sprintf("Error: %v\n", m.err)
	}

	if m.state == stateError {
		errBox := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorRed).Padding(1, 2).
			Render(lipgloss.NewStyle().Foreground(colorRed).Bold(true).Render("ERROR: ") + m.errText)
		return lipgloss.NewStyle().Margin(2, 4).Render(errBox)
	}

	if m.state == stateLoading {
		return "\n  Connecting to Ollama and fetching models...\n"
	}
	if m.state == stateExiting {
		title := "Stop the Ollama server?"
		pairs := [][2]string{
			{"y", "quit, stop it"},
			{"n", "quit, leave it running"},
			{"c/Esc", "cancel the quit"},
		}
		if m.ollamaCmd == nil {
			// This run started no server (the error screen, for example),
			// so there is nothing to stop: n keeps the app open, like c.
			title = "Quit " + appName + "?"
			pairs = [][2]string{
				{"y", "yes, quit"},
				{"n", "no, keep working"},
				{"c/Esc", "cancel the quit"},
			}
		}
		// The box takes the width of the page border minus the room for its
		// own border, padding and margin, so it fits a narrow window.
		width := m.pageInnerWidth() - 4
		if width < 10 {
			width = 10
		}
		rows := []string{aiLabelStyle.Render(title), ""}
		// One answer per row: the labels stay short, and a wide window does
		// not leave a long gap between the keys.
		for _, p := range pairs {
			rows = append(rows, keyHelp([][2]string{p}, width-4))
		}
		// The box matches the other borders of the app, so it belongs to the
		// same screen and still stands apart from the chat behind it.
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorGray).
			Padding(1, 2).
			Width(width).
			Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
		return m.clampToWindow(lipgloss.NewStyle().Margin(1, 2).Render(box))
	}

	if m.state == stateResume {
		rows := []string{aiLabelStyle.Render("Continue the last chat?"), ""}
		if s := m.resume; s != nil {
			rows = append(rows,
				fmt.Sprintf("Model: %s", s.Model),
				fmt.Sprintf("Saved: %s", s.when()),
				fmt.Sprintf("%d messages", len(s.Messages)),
				"",
				grayText("The app saves your chat after every reply."),
			)
		}
		rows = append(rows, "", keyHelp([][2]string{
			{"y", "continue it"}, {"n/Esc", "start a new chat"},
		}, m.pageInnerWidth()))
		return m.clampToWindow(m.pageStyle().Render(lipgloss.JoinVertical(lipgloss.Left, rows...)))
	}

	if m.state == stateHostInput {
		box := renderBoxTextBox(m)
		content := lipgloss.JoinVertical(lipgloss.Left, aiLabelStyle.Render("Host URL (e.g. http://192.168.1.100:11434)"), "", box, "", keyHelp([][2]string{
			{"Enter", "save & connect"}, {"Esc", "cancel"},
		}, m.pageInnerWidth()))
		return m.clampToWindow(m.pageStyle().Render(content))
	}

	if m.state == stateFileAttach {
		title := "Attach File (Ctrl+F)"
		if m.swapIndex != -1 {
			title = "Replace Attachment (Shift+S)"
		}
		box := renderBoxTextBox(m)
		content := lipgloss.JoinVertical(lipgloss.Left, aiLabelStyle.Render(title), "",
			grayText("Drag & drop a file or type a path."),
			grayText("No file yet? Ctrl+N starts a new one in Alpaca."),
			box, "", keyHelp([][2]string{
				{"Enter", "attach"}, {"Ctrl+N", "new file in Alpaca"}, {"Esc", "cancel"},
			}, m.pageInnerWidth()))
		return m.clampToWindow(m.pageStyle().Render(content))
	}

	if m.state == stateAttachmentList {
		var items []string
		for _, a := range m.attachments {
			if a.IsImage {
				items = append(items, fmt.Sprintf("📷 %s (image)", a.Name))
				continue
			}
			items = append(items, fmt.Sprintf("📎 %s (%d chars)", a.Name, utf8.RuneCountInString(a.Text)))
		}
		title := "Manage Attachments (Ctrl+L)\n\n"
		if len(m.attachments) == 0 {
			title += "No files attached.\n"
			title += "\n" + keyHelp([][2]string{{"Esc", "back"}}, m.pageInnerWidth())
		} else {
			title += m.renderScrollableList(items, m.attachCursor, m.pageInnerHeight()-8)
			title += "\n" + keyHelp([][2]string{
				{"↑/↓", "select"}, {"Shift+X", "delete"}, {"Shift+S", "replace"},
				{"Shift+N", "edit in Alpaca"}, {"Ctrl+N", "new file"}, {"Shift+V", "view image"},
				{"Esc/Ctrl+S", "save & back"},
			}, m.pageInnerWidth())
		}
		if sl := m.statusLine(); sl != "" {
			title += "\n\n" + sl
		}
		return m.clampToWindow(m.pageStyle().Render(title))
	}

	if m.state == stateSettings {
		label := func(i int, name string) string {
			if m.settingFocus == i {
				return aiLabelStyle.Render(name)
			}
			return lipgloss.NewStyle().Foreground(colorGray).Render(name)
		}

		rows := []string{
			aiLabelStyle.Render("Settings"),
			"",
			label(0, "System prompt"),
			renderBoxTextBox(m),
			"",
		}
		// On a short window, drop the blank lines after the box and
		// before the note, so the whole screen still fits and the
		// clamp does not cut the box or a field in the middle.
		compact := m.height > 0 && m.height < 32
		if compact {
			rows = rows[:4]
		}
		names := [4]string{"Temperature (0-2)", "Top P (0-1)", "Top K (1+)", "Context tokens (512+)"}
		for i, name := range names {
			if m.pageInnerWidth() < settingsStackWidth {
				// Too narrow for label beside field: stack them.
				rows = append(rows, label(i+1, name), m.settingInputs[i].View())
			} else {
				rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, label(i+1, fmt.Sprintf("%-*s", settingsCol, name)), m.settingInputs[i].View()))
			}
		}

		// Instant unload: a toggle, not a text field. It shows the draft value
		// and says when the automatic default picked it.
		unloadValue := "on"
		switch {
		case m.instantUnloadDraft == nil:
			unloadValue = "automatic"
		case !*m.instantUnloadDraft:
			unloadValue = "off"
		}
		toggleCol := settingsCol
		if m.pageInnerWidth() < settingsStackWidth {
			toggleCol = len("Instant unload ")
		}
		toggleRow := label(5, fmt.Sprintf("%-*s", toggleCol, "Instant unload")) + "(" + unloadValue + ")" + grayText(" ←/→")

		idleName := fmt.Sprintf("Idle timeout (min, %d-%d)", minIdleTimeoutMinutes, maxIdleTimeoutMinutes)
		idleRow := lipgloss.JoinHorizontal(lipgloss.Top, label(6, fmt.Sprintf("%-*s", settingsCol, idleName)), m.settingInputs[4].View())
		if m.pageInnerWidth() < settingsStackWidth {
			idleRow = lipgloss.JoinVertical(lipgloss.Left, label(6, fmt.Sprintf("%-*s", settingsCol, idleName)), m.settingInputs[4].View())
		}

		if compact {
			// The descriptions do not fit on a short window; the fields stay.
			rows = append(rows, toggleRow, idleRow)
		} else {
			rows = append(rows, toggleRow,
				grayText("  Immediately unload the previous model when switching models. Useful for devices with limited memory."),
				grayText("  This affects the shared Ollama server, not only "+appName+"."),
				idleRow,
				grayText("  How long Ollama keeps a model loaded after its last request."))
		}

		// llama.cpp settings. They are separate from Ollama and only used
		// by the llama.cpp backend.
		if !compact {
			rows = append(rows, "", grayText("llama.cpp backend (separate from Ollama)"))
		}
		llamaNames := [5]string{
			"Model folder (blank = default)",
			"llama-server (blank = PATH)",
			"Port (default 8080)",
			"Context tokens (0 = default)",
			"GPU layers (0 = CPU)",
		}
		for i, name := range llamaNames {
			if m.pageInnerWidth() < settingsStackWidth {
				rows = append(rows, label(i+7, name), m.llamaInputs[i].View())
			} else {
				rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, label(i+7, fmt.Sprintf("%-*s", settingsCol, name)), m.llamaInputs[i].View()))
			}
		}
		if !compact {
			rows = append(rows, grayText("  Ctrl+D on the model folder restores the default. GPU layers are -ngl; 0 means CPU only."))
		}

		hfInput := m.hfTokenInput
		hfInput.Width = max(1, m.pageInnerWidth()-settingsCol-lipgloss.Width(hfInput.Prompt)-3)
		tokStatus := "not set"
		if hfTokenConfigured() {
			tokStatus = "set (" + hfTokenSource() + ")"
		}
		if m.hfTokenClear {
			tokStatus = "will be cleared"
		}
		if m.pageInnerWidth() < settingsStackWidth {
			rows = append(rows, label(12, "HF token"), m.hfTokenInput.View())
		} else {
			rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, label(12, fmt.Sprintf("%-*s", settingsCol, "HF token (new)")), hfInput.View()))
		}
		if !compact {
			rows = append(rows, grayText("  "+tokStatus+". Enter a new token to replace it; Ctrl+X clears it on save."),
				grayText("  "+hfTokenStorageNote()))
		}

		note := "Leave a field blank to use the model's default."
		if m.modelMaxCtx > 0 {
			note += fmt.Sprintf(" This model supports up to %d context tokens.", m.modelMaxCtx)
		}
		helpText := keyHelp([][2]string{
			{"Tab/Shift+Tab", "switch field"}, {"Enter", "next (saves on last)"}, {"PgUp/PgDn", "scroll"},
			{"Ctrl+S", "save"}, {"Ctrl+G", "console"}, {"Esc", "cancel"},
		}, m.pageInnerWidth())
		var tail []string
		if compact {
			tail = []string{helpText}
		} else {
			tail = []string{"", grayText(note), "", helpText}
		}
		if sl := m.statusLine(); sl != "" {
			tail = append(tail, "", sl)
		}
		// Window the fields when they do not fit: the help and status stay
		// at the bottom, PgUp/PgDn move the rest.
		body := strings.Split(strings.Join(rows, "\n"), "\n")
		avail := m.pageInnerHeight() - lipgloss.Height(strings.Join(tail, "\n")) - 1
		if avail < 3 {
			avail = 3
		}
		offset := m.settingsScroll
		if maxOff := len(body) - avail; offset > maxOff {
			offset = maxOff
		}
		if offset < 0 {
			offset = 0
		}
		if offset > 0 {
			body = append([]string{grayText(fmt.Sprintf("(%d lines above, PgUp)", offset))}, body[offset:]...)
			if avail > 1 {
				avail--
			}
		}
		if len(body) > avail {
			body = append(body[:avail], grayText("(more below, PgDn)"))
		}
		rows = append(body, tail...)
		return m.clampToWindow(m.pageStyle().Render(lipgloss.JoinVertical(lipgloss.Left, rows...)))
	}

	if m.state == stateHistory {
		var items []string
		if m.historyFind || len(m.historyHits) > 0 {
			for _, h := range m.historyHits {
				items = append(items, fmt.Sprintf("%s  (%d)  %s", filepath.Base(h.Path), h.Count, h.Snippet))
			}
		} else {
			for _, f := range m.visibleHistory() {
				items = append(items, filepath.Base(f))
			}
		}
		var b strings.Builder
		b.WriteString(aiLabelStyle.Render("Chat history") + "\n\n")
		if m.historyFind {
			b.WriteString("Find in chats: " + m.historyFindIn.View() + "\n\n")
		}
		if m.historyTyping {
			b.WriteString("Filter: " + m.historyFilterIn.View() + "\n\n")
		} else if m.historyFilter != "" {
			b.WriteString(grayText("Filter: "+m.historyFilter) + "\n\n")
		}
		if m.historyConfirm && len(items) > 0 {
			c := m.historyCursor
			if c < 0 || c >= len(items) {
				c = 0
			}
			b.WriteString(lipgloss.NewStyle().Foreground(colorRed).Render(fmt.Sprintf("Delete %s?", items[c])) + " " + keyHelp([][2]string{{"y", "delete"}, {"n/Esc", "cancel"}}, m.pageInnerWidth()) + "\n\n")
		}
		if m.historyRename {
			in := m.historyRenameIn
			in.Width = max(1, m.pageInnerWidth()-len("Rename to: .json")-lipgloss.Width(in.Prompt)-3)
			b.WriteString("Rename to: " + in.View() + ".json\n" + keyHelp([][2]string{{"Enter", "save"}, {"Esc", "cancel"}}, m.pageInnerWidth()) + "\n\n")
		}
		if len(items) == 0 {
			switch {
			case m.historyFind && m.historyFindIn.Value() != "":
				b.WriteString("(no saved chat holds that text)\n")
			case len(m.historyFiles) == 0:
				b.WriteString("No saved histories found.\n")
			default:
				b.WriteString("(no chat matches the filter)\n")
			}
		} else {
			b.WriteString(m.renderScrollableList(items, m.historyCursor, m.pageInnerHeight()-9))
		}
		b.WriteString("\n" + keyHelp([][2]string{
			{"↑/↓", "select"}, {"/", "filter names"}, {"s", "search text"}, {"r", "rename"}, {"Del", "delete"},
			{"u", "undo delete"},
			{"Enter", "load"}, {"Esc", "cancel"},
		}, m.pageInnerWidth()))
		if sl := m.statusLine(); sl != "" {
			b.WriteString("\n" + sl)
		}
		return m.clampToWindow(m.pageStyle().Render(b.String()))
	}

	if m.state == stateAPIKeys {
		return m.keysScreen()
	}
	if m.state == stateModelPull {
		return m.pullScreen()
	}
	if m.state == stateExplorer {
		return m.explorerScreen()
	}
	if m.state == stateDownloadSource {
		return m.downloadSourceScreen()
	}
	if m.state == stateHF {
		return m.hfScreen()
	}
	if m.state == stateSnippets {
		return m.snippetScreen()
	}
	if m.state == stateApproveWrite {
		return m.approveScreen()
	}
	if m.state == stateSelectModel {
		title := aiLabelStyle.Render("Select a model") + " " + grayText("• "+backendLabel(m.backend))
		if m.isCloud() {
			title += grayText(fmt.Sprintf(" • %d models", len(m.models)))
		}
		title += "\n\n"
		if m.deleteTarget != "" {
			title += lipgloss.NewStyle().Foreground(colorRed).Render(fmt.Sprintf("Delete %s from disk?", m.deleteTarget)) + " " + keyHelp([][2]string{{"y", "delete"}, {"n/Esc", "cancel"}}, m.pageInnerWidth()) + "\n\n"
		}
		if m.filterMode {
			title += "Filter: " + m.filterInput.View() + "\n\n"
		} else if m.filter != "" {
			title += grayText("Filter: "+m.filter) + "\n\n"
		}
		vis := m.visibleModels()
		switch {
		case len(vis) > 0:
			names := make([]string, len(vis))
			pos := 0
			for k, idx := range vis {
				names[k] = m.models[idx]
				if idx == m.cursor {
					pos = k
				}
			}
			title += m.renderScrollableList(names, pos, m.pageInnerHeight()-10)
		case len(m.models) > 0:
			title += "(no model matches the filter)\n"
		case m.listError != "":
			title += lipgloss.NewStyle().Foreground(colorRed).Render("✗ "+m.listError) + "\n"
			if m.isCloud() {
				title += "Check your connection or key (Ctrl+K), then press Ctrl+R to try again.\n"
			} else {
				title += "Press Ctrl+R to try again (it starts Ollama if needed), or Ctrl+H to use another host.\n"
				title += grayText("If Ollama is not running, start it in another terminal: ollama serve") + "\n"
			}
		case m.isLlamaCpp():
			// Only this screen, and only while the list is empty: the chat
			// screen below the input must not show this note.
			title += "No llama.cpp models yet - press Ctrl+E to download a GGUF.\n"
		case m.isCloud():
			title += "(no models found)\n"
		default:
			title += "(no models installed)\n"
		}
		if sl := m.statusLine(); sl != "" {
			title += "\n" + sl
		}
		helpPairs := [][2]string{
			{"Ctrl+B", "backend"}, {"Ctrl+R", "reload"}, {"/", "filter"},
			{":", "console"}, {"Enter", "chat"},
		}
		switch {
		case m.isCloud():
			helpPairs = append(helpPairs, [2]string{"Ctrl+K", "API keys"})
		case m.isLlamaCpp():
			helpPairs = append(helpPairs, [2]string{"Ctrl+E", "download GGUF"})
		default:
			helpPairs = append(helpPairs,
				[2]string{"Ctrl+H", "host"}, [2]string{"Ctrl+P", "pull"},
				[2]string{"Ctrl+E", "download"}, [2]string{"Del", "delete"})
		}
		title += "\n" + keyHelp(helpPairs, m.pageInnerWidth())
		return m.clampToWindow(m.pageStyle().Render(title))
	}

	if m.state == stateSelectText {
		// The message alone, in plain text: no markdown, no colours and no
		// frame. A mouse selection then copies only the text, not a border.
		// The whole screen goes through trimTrailing once, so no drawn line
		// (title, text or help) carries trailing blanks into a selection.
		rows := []string{
			m.selectTitle(),
			"",
			m.selectVP.View(),
			m.selectHelpText(),
		}
		return trimTrailing(strings.Join(rows, "\n"))
	}

	// --- CHAT STATE UI ---
	modelName := m.models[m.cursor]
	header := m.headerView(modelName)

	vpView := m.viewport.View()
	taView := textareaStyle.Render(m.textarea.View())

	status := m.statusView()

	return lipgloss.JoinVertical(lipgloss.Left, header, vpView, taView, status)
}
