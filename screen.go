package main

import (
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

func clearStatusCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return clearStatusMsg{} })
}

func (m *model) setBusyStatus() tea.Cmd {
	m.statusMsg = "Wait for the AI to finish (or press Alt+S to stop it)."
	m.statusIsError = true
	return clearStatusCmd(4 * time.Second)
}

// statusLine renders the current status message (used by the non-chat screens).
func (m model) statusLine() string {
	if m.statusMsg == "" {
		return ""
	}
	color := colorGreen
	if m.statusIsError {
		color = colorRed
	}
	return lipgloss.NewStyle().Foreground(color).Render(m.statusMsg)
}

// ollamaStartedMsg is the result of startOllama.
type ollamaStartedMsg struct {
	cmd     *exec.Cmd // the server we started (nil if one was already running)
	missing bool      // ollama is not installed
}

// startOllama makes sure a local Ollama server is answering, starting one if
// it is not (only for the default local address).
func startOllama(host string, cfg Config) tea.Cmd {
	return func() tea.Msg {
		if host != defaultHost || ollamaReachable(host) {
			return ollamaStartedMsg{}
		}
		path, err := exec.LookPath("ollama")
		if err != nil {
			return ollamaStartedMsg{missing: true}
		}
		cmd := ollamaServeCommand(path, cfg)
		if err := cmd.Start(); err != nil {
			return ollamaStartedMsg{}
		}
		for i := 0; i < 20 && !ollamaReachable(host); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		return ollamaStartedMsg{cmd: cmd}
	}
}

// pageStyle frames the full-screen views. It has a width, so long lines
// wrap at the window edge instead of running off-screen, and a simple
// border around the whole screen. On a short window the top and bottom
// margins go, so the frame can still fit on the screen.
func (m model) pageStyle() lipgloss.Style {
	marginTop := 1
	if m.height > 0 && m.height < 12 {
		marginTop = 0
	}
	s := lipgloss.NewStyle().Margin(marginTop, 2, marginTop, 2).
		Border(lipgloss.RoundedBorder()).BorderForeground(colorGray).
		Padding(0, 1)
	if m.width > 8 {
		s = s.Width(m.pageInnerWidth())
	}
	return s
}

// pageInnerWidth is the width left for text inside the pageStyle border:
// terminal width minus 4 for the side margins, 2 for the border itself
// and 2 for the padding inside it. It never goes below a usable minimum,
// but it also never makes the frame wider than the window.
func (m model) pageInnerWidth() int {
	inner := m.width - 8
	if inner < 12 {
		inner = 12
	}
	if m.width > 0 && inner > m.width-8 {
		inner = m.width - 8
		if inner < 1 {
			inner = 1
		}
	}
	return inner
}

// pageInnerHeight is the number of text lines that fit inside the pageStyle
// border on this window: the window height minus the frame's own lines
// (top and bottom border, plus the margins when they are on).
// gotoTopText puts a text box back at its first lines after a resize.
// The textarea inside a text box scrolls its own small viewport. When
// the width changes, the text re-wraps to fewer or more lines, but a
// scroll offset from the old width can stay set. The box then starts
// mid-text: the first lines are gone and a wrapped line can lose its
// prompt bar. Moving the cursor home makes the box scroll back to the
// cursor line. It runs only on the box that has the keyboard, so a
// box the user is not typing in keeps the text it had.
func gotoTopText(t *textarea.Model) {
	if t.Focused() {
		t.CursorStart()
	}
}

// renderBoxTextBox draws the focused text box of the settings, host and
// attach screens inside its border. The box style width must stay at
// least 6 columns wider than the textarea width: a narrower style
// makes Lipgloss re-wrap the textarea's own lines, and a wrapped line
// then loses its prompt bar. The width is derived from the textarea's
// own reported width, so the two can never drift apart again. The box
// follows the screen that is open.
func renderBoxTextBox(m model) string {
	var ta *textarea.Model
	switch m.state {
	case stateHostInput:
		ta = &m.hostInput
	case stateFileAttach:
		ta = &m.fileInput
	default:
		ta = &m.promptInput
	}
	// On a short window the settings screen would run past the bottom
	// and the clamp would cut the box in the middle. Show fewer box
	// lines there; the text still scrolls inside the box. Height 4 is
	// the usual box. The host and attach screens are short enough to
	// keep 4 at any height worth using. The height is set here, at
	// render time, because the same textarea is shared across window
	// sizes and SetHeight must follow the size the user actually has.
	h := 4
	if m.state == stateSettings && m.height > 0 && m.height < 32 {
		h = 1
	}
	if ta.Height() != h {
		ta.SetHeight(h)
	}
	return textareaStyle.Width(ta.Width() + 6).Render(ta.View())
}

func (m model) pageInnerHeight() int {
	used := 2 // top and bottom border
	if m.height == 0 || m.height >= 12 {
		used += 2 // top and bottom margin
	}
	inner := m.height - used
	if inner < 0 {
		inner = 0
	}
	return inner
}

// clampToWindow cuts the rendered view to the window height, so a screen
// that does not fit (a very short window) stays inside it instead of
// pushing its bottom border off the screen. The cut drops lines from the
// middle of the content (the list is the part that can scroll) and keeps
// the title, the last lines (help text, status) and the border.
func (m model) clampToWindow(view string) string {
	if m.height <= 0 {
		return view
	}
	lines := strings.Split(view, "\n")
	if len(lines) <= m.height {
		return view
	}
	// Keep the first lines (margin, top border, title) and the last lines.
	keepHead := 4
	if keepHead > len(lines)-1 {
		keepHead = len(lines) - 1
	}
	keepTail := m.height - keepHead
	if keepTail < 1 {
		keepTail = 1
	}
	out := make([]string, 0, m.height)
	out = append(out, lines[:keepHead]...)
	out = append(out, lines[len(lines)-keepTail:]...)
	return strings.Join(out, "\n")
}

// grayText renders one or more lines of plain note text in grey.
func grayText(s string) string {
	return lipgloss.NewStyle().Foreground(colorGray).Render(s)
}

// renderSig holds the parts of a message that change what is drawn. Two of
// these compare much faster than the markdown renderer runs, so a message is
// drawn again only when its own signature changed.
type renderSig struct {
	role, tool, content, thinking, usage, elapsed string
	calls                                         int
	findTerm                                      string
	findCurrent                                   bool
}

func sigOf(msg ChatMessage) renderSig {
	return renderSig{role: msg.Role, tool: msg.ToolName, content: msg.Content, thinking: msg.Thinking, usage: msg.Usage, elapsed: msg.Elapsed, calls: len(msg.ToolCalls)}
}

// sigFor adds the find state to a message signature, so changing the term
// or stepping to another match redraws only the messages whose highlight
// changed. current is true for the message the count points at.
func (m model) sigFor(msg ChatMessage, i int) renderSig {
	sig := sigOf(msg)
	term := strings.TrimSpace(m.searchTerm)
	if term != "" && m.searchPos >= 0 && m.searchPos < len(m.searchHits) && m.searchHits[m.searchPos] == i {
		sig.findTerm = term
		sig.findCurrent = true
		return sig
	}
	if term != "" && strings.Contains(strings.ToLower(msg.Content), strings.ToLower(term)) {
		sig.findTerm = term
	}
	return sig
}

// findSeg is one piece of a rendered line while the find mark is put in:
// either a whole escape sequence (copied as it is, never matched) or one
// visible rune (raw is that rune's text). vis numbers the visible runes;
// match says the rune belongs to a copy of the find term.
type findSeg struct {
	raw   string
	esc   bool
	r     rune
	vis   int
	match bool
}

// highlightFind marks every case-insensitive copy of term in one rendered
// line. The line is already styled (markdown), so escape sequences are
// copied as they are and only visible text is matched. A match may cover
// parts of several styled runs, so matching runs over the visible text
// with the codes as invisible holes, not over the raw line.
//
// Styles survive the mark: the codes that were open before the match are
// sent again after the closing reset, so the rest of a bold, code or link
// run keeps its look. If a style change falls inside a match, the mark
// style is opened again after it, so the rest of the match stays marked.
func highlightFind(s, term string, current bool) string {
	if term == "" || s == "" {
		return s
	}
	style := findHitStyle
	if current {
		style = findCurrentStyle
	}
	// The opening codes come from rendering one letter and taking it out:
	// the codes are what stands before the letter.
	marked := style.Render("A")
	cut := strings.Index(marked, "A")
	if cut < 0 {
		return s // no colour on this terminal: nothing to add
	}
	open := marked[:cut]
	terms := []rune(term)

	// Split the line into escape sequences and single visible runes.
	var segs []findSeg
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			segs = append(segs, findSeg{raw: s[i:escEnd(s, i)], esc: true, vis: -1})
			i += len(segs[len(segs)-1].raw)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		segs = append(segs, findSeg{raw: s[i : i+size], r: r, vis: -1})
		i += size
	}
	// Index of the visible runes (vis maps position to segment index).
	var visOf []int
	vi := -1
	for k := range segs {
		if !segs[k].esc {
			vi++
			segs[k].vis = vi
			visOf = append(visOf, k)
		}
	}
	// Find non-overlapping matches in the visible text.
	found := false
	for p := 0; p+len(terms) <= len(visOf); {
		hit := true
		for q := range terms {
			if !equalFoldRune(segs[visOf[p+q]].r, terms[q]) {
				hit = false
				break
			}
		}
		if !hit {
			p++
			continue
		}
		found = true
		for q := range terms {
			segs[visOf[p+q]].match = true
		}
		p += len(terms)
	}
	if !found {
		return s
	}

	var b strings.Builder
	active := "" // SGR codes opened so far, to restore after a match
	for k, sg := range segs {
		if sg.esc {
			b.WriteString(sg.raw)
			if strings.HasPrefix(sg.raw, "\x1b[") && strings.HasSuffix(sg.raw, "m") {
				if p := strings.TrimSuffix(strings.TrimPrefix(sg.raw, "\x1b["), "m"); p == "" || p == "0" {
					active = ""
				} else {
					active += sg.raw
				}
			}
			// A style change inside a match (the last code of a run of
			// codes) would switch the mark off: open it again.
			if k+1 < len(segs) && !segs[k+1].esc && matchAround(segs, k) {
				b.WriteString(open)
			}
			continue
		}
		if sg.match && !prevMatch(segs, k) {
			b.WriteString(open)
		}
		b.WriteString(sg.raw)
		if sg.match && !nextMatch(segs, k) {
			b.WriteString("\x1b[0m")
			b.WriteString(active)
		}
	}
	return b.String()
}

// escEnd returns the index just past the escape sequence starting at i:
// a CSI sequence (ESC [ ... letter), an OSC sequence (ESC ] ... BEL or
// ESC \\), which is how terminal links are written, or a lone ESC with
// at most one more byte. Copying the whole sequence matters: the match
// scan must never look inside a link address and mark a word there.
func escEnd(s string, i int) int {
	end := i + 1
	if end >= len(s) {
		return end
	}
	switch s[end] {
	case '[':
		end++
		for end < len(s) && !(s[end] >= '@' && s[end] <= '~') {
			end++
		}
		if end < len(s) {
			end++
		}
	case ']':
		end++
		for end < len(s) && s[end] != 0x07 && !(s[end] == 0x1b && end+1 < len(s) && s[end+1] == '\\') {
			end++
		}
		if end < len(s) && s[end] == 0x07 {
			end++
		} else if end+1 < len(s) {
			end += 2
		}
	default:
		end++
	}
	return end
}

// equalFoldRune reports whether two runes are the same letter, ignoring
// case. It folds by the simple case mapping, as strings.EqualFold does
// for one rune at a time.
func equalFoldRune(a, b rune) bool {
	if a == b {
		return true
	}
	return foldSimple(a) == foldSimple(b)
}

func foldSimple(r rune) rune {
	switch {
	case r >= 'A' && r <= 'Z':
		return r + ('a' - 'A')
	case r >= 0xC0 && r <= 0xDE && r != 0xD7: // Latin-1 capitals, not the multiplication sign
		return r + 0x20
	}
	return r
}

// prevMatch and nextMatch say whether the visible rune before/after
// segment k belongs to a match. matchAround says whether a match covers
// both sides of the codes at segment k, so the mark must be re-opened
// after them.
func prevMatch(segs []findSeg, k int) bool {
	for j := k - 1; j >= 0; j-- {
		if !segs[j].esc {
			return segs[j].match
		}
	}
	return false
}

func nextMatch(segs []findSeg, k int) bool {
	for j := k + 1; j < len(segs); j++ {
		if !segs[j].esc {
			return segs[j].match
		}
	}
	return false
}

func matchAround(segs []findSeg, k int) bool {
	return prevMatch(segs, k) && nextMatch(segs, k)
}

// Optimized updateViewport with caching
func (m *model) updateViewport() {
	n := len(m.messages)
	sameWidth := m.cacheWidth == m.viewport.Width && m.cacheShowThinking == m.showThinking
	switch {
	case !sameWidth || n < len(m.renderedCache):
		// Everything has to be drawn again.
		m.renderedCache = make([]string, n)
	case n > len(m.renderedCache):
		// Messages were added: the drawn ones stay, only the new ones
		// are drawn.
		m.renderedCache = append(m.renderedCache, make([]string, n-len(m.renderedCache))...)
	}
	// The signatures must line up with the drawn lines, also after a
	// longer chat was replaced by a shorter one.
	if len(m.cacheSigs) != n {
		sigs := make([]renderSig, n)
		copy(sigs, m.cacheSigs)
		m.cacheSigs = sigs
	}
	if m.cacheSelected != m.selectedMsg || m.cacheFocusMode != m.focusMode {
		// Only the old and the new selection look different.
		for _, k := range []int{m.cacheSelected, m.selectedMsg} {
			if k >= 0 && k < len(m.renderedCache) {
				m.renderedCache[k] = ""
			}
		}
	}
	m.cacheWidth = m.viewport.Width
	m.cacheSelected = m.selectedMsg
	m.cacheFocusMode = m.focusMode
	m.cacheShowThinking = m.showThinking

	textWidth := m.viewport.Width - 3

	// Draw only what changed: markdown is slow, so it must not run for a
	// frame that changed nothing (a key press, a tick). Every message is
	// checked, so a message that changes in the middle of the chat (the
	// tool calls of an answer, for example) cannot leave an old line on
	// screen. The find term and the current match belong to the check,
	// so stepping up and down redraws the old and the new highlight.
	changed := false
	for i, msg := range m.messages {
		sig := m.sigFor(msg, i)
		if len(m.renderedCache[i]) == 0 || sig != m.cacheSigs[i] {
			m.renderedCache[i] = m.renderMessage(msg, i, textWidth)
			m.cacheSigs[i] = sig
			changed = true
		}
	}
	if !changed && m.selectedMsg == m.snappedMsg && m.viewport.Height == m.cacheVPHeight {
		return // nothing to draw and nothing to scroll
	}
	m.cacheVPHeight = m.viewport.Height

	var sb strings.Builder
	selectedMsgStartLine := 0
	selectedMsgEndLine := 0
	currentLine := 0

	for i, msg := range m.messages {
		lines := strings.Count(m.renderedCache[i], "\n") + 1
		if i == m.selectedMsg {
			selectedMsgStartLine = currentLine
			selectedMsgEndLine = currentLine + lines - 1
		}
		currentLine += lines

		sb.WriteString(m.renderedCache[i])
		sb.WriteString("\n")

		// A blank line after every chat message (small notes stay packed together).
		if !isNoteMsg(msg) && i < n-1 {
			sb.WriteString("\n")
			currentLine++
		}
	}

	m.viewport.SetContent(sb.String())

	switch {
	case m.focusMode == "list" && m.selectedMsg >= 0 && m.selectedMsg != m.snappedMsg:
		// The selection moved: bring that message into view. (Doing this on every
		// update undid the user's scrolling while a reply was streaming in.)
		m.snappedMsg = m.selectedMsg
		if m.autoScroll && m.selectedMsg == len(m.messages)-1 {
			m.viewport.GotoBottom() // following the newest message: go all the way down
		} else if selectedMsgStartLine < m.viewport.YOffset {
			m.viewport.SetYOffset(selectedMsgStartLine)
		} else if selectedMsgEndLine >= m.viewport.YOffset+m.viewport.Height {
			m.viewport.SetYOffset(selectedMsgEndLine - m.viewport.Height + 1)
		}
	case m.autoScroll:
		m.viewport.GotoBottom()
	}
	if m.selectedMsg < 0 || m.focusMode != "list" {
		m.snappedMsg = -1
	}
}

// isNoteMsg tells the small grey one-line entries (loaded model, attachments,
// errors, tool calls and results) from real chat messages.
func isNoteMsg(msg ChatMessage) bool {
	return msg.Role == "System" || msg.Role == "Tool" || msg.Role == "Summary" ||
		(msg.Role == "AI" && strings.TrimSpace(msg.Content) == "" && len(msg.ToolCalls) > 0)
}

func (m *model) renderMessage(msg ChatMessage, i int, textWidth int) string {
	isSelected := (i == m.selectedMsg && m.focusMode == "list")
	// Find highlight for this message: the term, and whether the count
	// (searchPos) points at this message right now.
	findTerm := ""
	findCurrent := false
	if term := strings.TrimSpace(m.searchTerm); term != "" {
		if m.searchPos >= 0 && m.searchPos < len(m.searchHits) && m.searchHits[m.searchPos] == i {
			findTerm, findCurrent = term, true
		} else if strings.Contains(strings.ToLower(msg.Content), strings.ToLower(term)) {
			findTerm = term
		}
	}

	pointer := "   "
	if isSelected {
		pointer = listCursorStyle.Render(" > ")
	}

	// Notes: a label and one wrapped line of text.
	noteLabel, noteText := "", ""
	switch {
	case msg.Role == "System":
		noteLabel, noteText = "•", msg.Content
	case msg.Role == "Tool":
		noteLabel, noteText = "🔧", shorten(msg.ToolName+" → "+msg.Content, 300)
	case msg.Role == "Summary":
		noteLabel, noteText = "Σ", msg.Content
	case isNoteMsg(msg):
		noteLabel, noteText = "🔧", "calling "+describeCalls(msg.ToolCalls)
	}
	isNote := noteLabel != ""

	// One colour per role: cyan for you, purple for the AI, grey for notes.
	// The styles are made once (types.go), not for every drawn message.
	label := "You"
	labelStyle, selectedLabelStyle, barStyle := userLabelStyle, selectedUserLabelStyle, barUserStyle
	switch {
	case isNote:
		label = noteLabel
		labelStyle, selectedLabelStyle, barStyle = grayItalicStyle, selectedNoteLabelStyle, barNoteStyle
	case msg.Role == "AI":
		label = "AI"
		labelStyle, selectedLabelStyle, barStyle = aiLabelStyle, selectedAILabelStyle, barAIStyle
	}

	styledLabel := labelStyle.Render(label)
	if isSelected {
		styledLabel = selectedLabelStyle.Render(" " + label + " ")
	}

	if isNote {
		labelWidth := lipgloss.Width(styledLabel)
		w := textWidth - labelWidth - 1
		if w < 10 {
			w = 10
		}
		lines := strings.Split(lipgloss.NewStyle().Width(w).Render(noteText), "\n")
		if findTerm != "" {
			for k := range lines {
				lines[k] = highlightFind(lines[k], findTerm, findCurrent)
			}
		}
		out := []string{styledLabel + " " + lines[0]}
		indent := strings.Repeat(" ", labelWidth+1)
		for _, l := range lines[1:] {
			out = append(out, indent+l)
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, pointer, strings.Join(out, "\n"))
	}

	// You / AI: the coloured label gets its own line, the text sits next to a coloured bar.
	wrapWidth := textWidth - 2
	if wrapWidth < 10 {
		wrapWidth = 10
	}

	var body strings.Builder

	if msg.Role == "AI" && msg.Thinking != "" && m.showThinking {
		wrappedThoughts := lipgloss.NewStyle().Width(wrapWidth).Render(msg.Thinking)
		body.WriteString(grayItalicStyle.Render("🤔 [Thinking...]"))
		body.WriteString("\n")
		body.WriteString(grayItalicStyle.Render(wrappedThoughts))
		body.WriteString("\n\n")
	}

	var renderedText string
	if (msg.Role == "AI" || msg.Role == "You") && m.renderer != nil {
		out, err := m.renderer.Render(msg.Content)
		if err == nil {
			renderedText = strings.Trim(out, "\n")
		} else {
			renderedText = lipgloss.NewStyle().Width(wrapWidth).Render(msg.Content)
		}
	} else {
		renderedText = lipgloss.NewStyle().Width(wrapWidth).Render(msg.Content)
	}
	if findTerm != "" {
		// Mark the matches in the rendered text. The label line, the
		// thinking text and the meta line keep their own look.
		lines := strings.Split(renderedText, "\n")
		for k := range lines {
			lines[k] = highlightFind(lines[k], findTerm, findCurrent)
		}
		renderedText = strings.Join(lines, "\n")
	}
	body.WriteString(renderedText)
	if msg.Role == "AI" {
		if meta := replyMetaLine(msg); meta != "" {
			body.WriteString("\n")
			body.WriteString(grayItalicStyle.Render(meta))
		}
	}

	bar := barStyle.Render("▎")
	lines := append([]string{styledLabel}, strings.Split(body.String(), "\n")...)
	for k := range lines {
		lines[k] = bar + " " + lines[k]
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, pointer, strings.Join(lines, "\n"))
}
