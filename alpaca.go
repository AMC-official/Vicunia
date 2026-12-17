package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Alpaca is the built-in text editor. It is a Bubble Tea model, so the app
// hands it the whole screen while a file is open, and it needs no other
// program: no nano, no vim, no shell.
//
// The text is kept as one string per line. Position 0,0 is the first column
// of the first line. Editing works on runes, so emoji and accented letters
// take one cursor step and are not cut in two. The language comes from the
// file name, and chroma colours the text; plain files and very large files
// stay without colour.
const alpacaTabWidth = 4

// Very large files stay plain: colouring costs one pass over the text after
// every key press, so the guard keeps typing quick.
const (
	alpacaHLMaxLines = 8000
	alpacaHLMaxBytes = 256 << 10
)

// alpacaLangChoice is one row of the language list. name is the chroma lexer
// and ext is the file extension the text keeps or saves with.
type alpacaLangChoice struct {
	label string
	name  string
	ext   string
}

// alpacaLanguages is the list behind Ctrl+L. It keeps the common formats one
// key away, with plain text first so a code file can go back to plain.
var alpacaLanguages = []alpacaLangChoice{
	{"Plain text", "plaintext", ".txt"},
	{"Go", "Go", ".go"},
	{"Python", "Python", ".py"},
	{"JavaScript", "JavaScript", ".js"},
	{"TypeScript", "TypeScript", ".ts"},
	{"JSON", "JSON", ".json"},
	{"YAML", "YAML", ".yaml"},
	{"TOML", "TOML", ".toml"},
	{"HTML", "HTML", ".html"},
	{"CSS", "CSS", ".css"},
	{"Markdown", "markdown", ".md"},
	{"Shell", "Bash", ".sh"},
	{"C", "C", ".c"},
	{"C++", "C++", ".cpp"},
	{"C#", "C#", ".cs"},
	{"Java", "Java", ".java"},
	{"Rust", "Rust", ".rs"},
	{"Swift", "Swift", ".swift"},
	{"Kotlin", "Kotlin", ".kt"},
	{"Ruby", "Ruby", ".rb"},
	{"PHP", "PHP", ".php"},
	{"Lua", "Lua", ".lua"},
	{"SQL", "SQL", ".sql"},
	{"XML", "XML", ".xml"},
	{"Diff", "Diff", ".diff"},
	{"Makefile", "Makefile", ".mk"},
	{"INI", "INI", ".ini"},
}

// alpacaEditLimit is how many undo steps are kept. Older steps are dropped,
// so a long editing session cannot fill the memory.
const alpacaEditLimit = 100

// alpacaEdit is one undo step: the whole text and the cursor.
type alpacaEdit struct {
	lines  []string
	cx, cy int
}

// FileSavedMsg says that Alpaca wrote the file. The Attachment Manager uses
// it to refresh the text of the attachment at once, while the editor stays
// open.
type FileSavedMsg struct {
	Path    string
	Content string
}

// AlpacaClosedMsg says that the editor is done. Saved is true when the file
// was written before the editor closed; Content holds the text either way.
type AlpacaClosedMsg struct {
	Path    string
	Content string
	Saved   bool
}

// alpacaToastMsg clears a "Saved!" note after a few seconds. Gen tells a new
// note from an old one, so a quick second save does not kill the new note.
type alpacaToastMsg struct{ gen int }

// AlpacaModel is the editor state: the file, the text, the cursor and the
// window it draws into.
type AlpacaModel struct {
	Path string // file that Ctrl+S writes
	Name string // name shown in the status bar (the original file)

	lines []string // the text, one string per line
	cx    int      // cursor column, in runes
	cy    int      // cursor line

	top  int // first shown row
	left int // first shown column, when wrap is off

	width  int
	height int

	dirty    bool // the text changed since the last save
	wrap     bool // soft wrap long lines
	clean    bool // no frame and no line numbers, so text is easy to copy
	showHelp bool
	quitAsk  bool

	// Find: the query stays while the line is open, so Enter can repeat it.
	find      bool
	findQuery string
	findErr   bool // the last search found nothing

	// The language list, drawn over the whole screen.
	pick    bool
	pickSel int

	// A new text has no file yet, so the first save asks for a name.
	saveAs        bool
	saveName      string
	quitAfterSave bool

	// Undo and redo: one saved text per step, so a wrong paste or delete
	// can be taken back. The steps hold strings that are shared with the
	// live text, so a step costs little.
	undo []alpacaEdit
	redo []alpacaEdit

	savedText string // the text as it is on the disk, to place the Modified mark

	status    string // "Saved!" or an error, shown in the status bar
	statusErr bool
	toastGen  int

	// Syntax colours: one entry per screen rune, and the palette the
	// entries point to. Both stay empty for a plain text file.
	cells    [][]alpacaCell
	palette  []lipgloss.Style
	styleID  map[chroma.TokenType]int
	lang     string // language shown in the status bar, "" for plain text
	langName string // language the user picked; "" follows the file name

	readErr error
}

// NewAlpacaModel opens a file in the editor. It reads the whole file into
// memory, puts the cursor at the top and reports a problem in readErr, so the
// caller can close the editor with a message instead of crashing.
func NewAlpacaModel(filePath string) (AlpacaModel, tea.Cmd) {
	m := AlpacaModel{
		Path:   filePath,
		Name:   filepath.Base(filePath),
		wrap:   true,
		width:  80,
		height: 24,
	}
	if err := m.load(); err != nil {
		m.readErr = err
	}
	return m, nil
}

// NewAlpacaBuffer starts a new, empty text. It has no file yet: the first
// save asks for a name, so the user can make a file from nothing and attach
// it without leaving the app. The name only picks the language for colours.
func NewAlpacaBuffer(name string) AlpacaModel {
	if strings.TrimSpace(name) == "" {
		name = "untitled.txt"
	}
	m := AlpacaModel{
		Name:      name,
		lines:     []string{""},
		wrap:      true,
		savedText: "",
		width:     80,
		height:    24,
	}
	m.highlight()
	return m
}

// WithSize sizes the editor before the first window-size message arrives.
func (m AlpacaModel) WithSize(width, height int) AlpacaModel {
	if width > 0 {
		m.width = width
	}
	if height > 0 {
		m.height = height
	}
	return m
}

// load reads the file again and resets the cursor and the scroll offset.
func (m *AlpacaModel) load() error {
	path, err := ExpandPath(m.Path)
	if err != nil {
		return err
	}
	text, err := ReadEditableFile(path)
	if err != nil {
		return err
	}
	m.Path = path
	if m.Name == "" {
		m.Name = filepath.Base(path)
	}
	m.lines = strings.Split(text, "\n")
	m.cx, m.cy = 0, 0
	m.top, m.left = 0, 0
	m.dirty = false
	m.undo, m.redo = nil, nil
	m.savedText = text
	m.highlight()
	return nil
}

// fileName is the name used to pick a language: the name the user knows.
func (m AlpacaModel) fileName() string {
	if m.Name != "" {
		return m.Name
	}
	return filepath.Base(m.Path)
}

// highlight colours the text again. It is called when the file opens and
// after every change, because only a new pass can see what a new word is.
// A file with no known language, or a very large one, stays plain.
func (m *AlpacaModel) highlight() {
	m.cells = nil
	m.palette = nil
	m.styleID = make(map[chroma.TokenType]int)
	m.lang = ""
	text := m.Content()
	if len(m.lines) > alpacaHLMaxLines || len(text) > alpacaHLMaxBytes {
		return
	}
	// The language the user picked wins over the file name, so a plain file
	// can be seen as code and a code file can go back to plain.
	var lexer chroma.Lexer
	if m.langName != "" {
		lexer = lexers.Get(m.langName)
	}
	if lexer == nil {
		lexer = lexers.Match(m.fileName())
	}
	if lexer == nil {
		return
	}
	if strings.EqualFold(lexer.Config().Name, "plaintext") {
		return // every token has the same colour: plain is clearer
	}
	lexer = chroma.Coalesce(lexer)
	style := styles.Get("monokai")
	if style == nil {
		style = styles.Fallback
	}
	iter, err := lexer.Tokenise(nil, text)
	if err != nil {
		return
	}
	cells := make([][]alpacaCell, 1)
	col := 0
	for tok := iter(); tok != chroma.EOF; tok = iter() {
		entry := m.styleIndex(style, tok.Type)
		for _, r := range tok.Value {
			switch r {
			case '\n':
				cells = append(cells, nil)
				col = 0
			case '\t':
				// Expand tabs here exactly as expandTabs does, so the cells
				// and cursorVisualCol agree on every column.
				n := alpacaTabWidth - col%alpacaTabWidth
				for i := 0; i < n; i++ {
					cells[len(cells)-1] = append(cells[len(cells)-1], alpacaCell{r: ' ', st: entry})
					col++
				}
			default:
				cells[len(cells)-1] = append(cells[len(cells)-1], alpacaCell{r: r, st: entry})
				if r < 0x300 {
					col++
				}
			}
		}
	}
	if len(cells) != len(m.lines) {
		return // a token stream that does not match the lines: stay plain
	}
	m.cells = cells
	m.lang = lexer.Config().Name
}

// styleIndex gives the palette entry for a token type. The palette is built
// while the text is read, so every rune only carries a small number.
func (m *AlpacaModel) styleIndex(style *chroma.Style, t chroma.TokenType) int {
	if id, ok := m.styleID[t]; ok {
		return id
	}
	entry := style.Get(t)
	s := lipgloss.NewStyle()
	if entry.Colour != 0 {
		s = s.Foreground(lipgloss.Color(entry.Colour.String()))
	}
	if entry.Bold == chroma.Yes {
		s = s.Bold(true)
	}
	if entry.Italic == chroma.Yes {
		s = s.Italic(true)
	}
	if entry.Underline == chroma.Yes {
		s = s.Underline(true)
	}
	m.palette = append(m.palette, s)
	id := len(m.palette) - 1
	m.styleID[t] = id
	return id
}

// Err returns the problem that stopped the file from opening, if any.
func (m AlpacaModel) Err() error { return m.readErr }

// langChoiceIndex is the row of the language in use, so the list opens on it.
func (m AlpacaModel) langChoiceIndex() int {
	name := m.langName
	if name == "" {
		name = m.lang
	}
	for i, c := range alpacaLanguages {
		if c.name == name {
			return i
		}
	}
	return 0
}

// chooseLanguage takes the row the user picked: it colours the text again and
// gives the file the extension of that language. A text that has no file yet
// also takes the new name, so the first save writes the format the user
// picked. The name of a file that is already open stays as it is, because the
// app keeps that file and only takes the edited text back.
func (m *AlpacaModel) chooseLanguage(c alpacaLangChoice) {
	m.pick = false
	m.langName = c.name
	if m.Path == "" {
		base := strings.TrimSuffix(m.fileName(), filepath.Ext(m.fileName()))
		if strings.TrimSpace(base) == "" {
			base = "untitled" // a name like ".bashrc" would leave nothing
		}
		m.Name = base + c.ext
		m.saveName = "" // the next save asks again and starts from the new name
		m.status = c.label + " colours. Saves as " + m.Name
	} else {
		m.status = c.label + " colours. The file name stays " + m.fileName()
	}
	m.statusErr = false
	m.highlight()
}

// Content is the whole text, with a newline between the lines.
func (m AlpacaModel) Content() string { return strings.Join(m.lines, "\n") }

// Dirty reports unsaved changes.
func (m AlpacaModel) Dirty() bool { return m.dirty }

// Init starts no work: the file is already in memory.
func (m AlpacaModel) Init() tea.Cmd { return nil }

// Update handles the window size and the keys. All other messages are told to
// "wait for more", as tea.Model requires.
func (m AlpacaModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m = m.WithSize(msg.Width, msg.Height)
		return m, nil
	case alpacaToastMsg:
		if msg.gen == m.toastGen {
			m.status = ""
			m.statusErr = false
		}
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// innerWidth is the room inside the frame: the window minus the two border
// columns. Every bar is drawn to this width, so the frame stays straight.
// The clean view has no frame, so the whole window is used.
func (m AlpacaModel) innerWidth() int {
	w := m.width
	if !m.clean {
		w -= 2
	}
	return maxInt(w, 1)
}

// bodyHeight is the number of text rows: the window minus the frame, the
// status bar and the help bar.
func (m AlpacaModel) bodyHeight() int {
	h := m.height - 4
	if m.clean {
		h = m.height - 2
	}
	if h < 1 {
		h = 1
	}
	return h
}

// viewHeight is the number of rows inside the frame: every row but the two
// border rows.
func (m AlpacaModel) viewHeight() int {
	return maxInt(m.height-2, 1)
}

// colWidths is the width of the line-number gutter and of the text beside it.
// A very narrow window drops the numbers instead of squeezing the text.
func (m AlpacaModel) colWidths() (int, int) {
	w := m.innerWidth()
	if m.clean || w < 30 {
		return 0, w
	}
	numW := len(strconv.Itoa(len(m.lines)))
	textW := w - numW - 2 // " 12 " before the text
	if textW < 8 {
		return 0, w
	}
	return numW, textW
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// currentLine is the line under the cursor, made safe for an empty file.
func (m AlpacaModel) currentLine() string {
	if m.cy < 0 || m.cy >= len(m.lines) {
		return ""
	}
	return m.lines[m.cy]
}

// expandTabs turns tabs into spaces, so one character takes a known width.
func expandTabs(s string, width int) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := width - col%width
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		if r < 0x300 { // a rough width for the common case
			col++
		}
	}
	return b.String()
}

// cursorVisualCol is the cursor column after tabs are expanded. It is what
// the screen shows, not the rune index in the line.
func (m AlpacaModel) cursorVisualCol() int {
	line := []rune(m.currentLine())
	if m.cx > len(line) {
		return len([]rune(expandTabs(string(line), alpacaTabWidth)))
	}
	prefix := string(line[:m.cx])
	return len([]rune(expandTabs(prefix, alpacaTabWidth)))
}

// alpacaCell is one character on the screen, with the palette entry of its
// colour. st is 0 for plain text.
type alpacaCell struct {
	r  rune
	st int
}

// alpacaRow is one row of the screen. One text line can give many rows when
// soft wrap is on.
type alpacaRow struct {
	line  int          // which text line
	start int          // first shown cell of the expanded line
	cells []alpacaCell // the characters on this row
}

// lineCells is the coloured form of one line. A plain file gets its cells
// here, with the same tab expansion as the coloured path.
func (m AlpacaModel) lineCells(i int) []alpacaCell {
	if i >= 0 && i < len(m.cells) {
		return m.cells[i]
	}
	if i < 0 || i >= len(m.lines) {
		return nil
	}
	runes := []rune(expandTabs(m.lines[i], alpacaTabWidth))
	cells := make([]alpacaCell, len(runes))
	for j, r := range runes {
		cells[j] = alpacaCell{r: r}
	}
	return cells
}

// rows builds the rows of the whole file. The screen shows only a part of
// them, but building them all keeps soft wrap and the cursor simple, and the
// editor only opens attachments: small files.
func (m AlpacaModel) rows(textW int) []alpacaRow {
	if textW < 1 {
		textW = 1
	}
	var rows []alpacaRow
	for i := range m.lines {
		cells := m.lineCells(i)
		if !m.wrap {
			rows = append(rows, alpacaRow{line: i, cells: cells})
			continue
		}
		if len(cells) == 0 {
			rows = append(rows, alpacaRow{line: i})
			continue
		}
		for start := 0; start < len(cells); start += textW {
			end := minInt(start+textW, len(cells))
			rows = append(rows, alpacaRow{line: i, start: start, cells: cells[start:end]})
		}
	}
	if len(rows) == 0 {
		rows = append(rows, alpacaRow{})
	}
	return rows
}

// matchSpans finds the places the search text appears in one line, as ranges
// of screen cells, so the view can draw them. Tabs are already expanded, so a
// cell is one screen column.
func (m AlpacaModel) matchSpans(line int) [][2]int {
	if m.findQuery == "" {
		return nil
	}
	cells := m.lineCells(line)
	if len(cells) == 0 {
		return nil
	}
	text := make([]rune, len(cells))
	for i, c := range cells {
		text[i] = c.r
	}
	hay := []rune(strings.ToLower(string(text)))
	needle := []rune(strings.ToLower(m.findQuery))
	if len(needle) == 0 || len(needle) > len(hay) {
		return nil
	}
	var spans [][2]int
	for i := 0; i+len(needle) <= len(hay); {
		if equalRunes(hay[i:i+len(needle)], needle) {
			spans = append(spans, [2]int{i, i + len(needle)})
			i += len(needle)
			continue
		}
		i++
	}
	return spans
}

// inMatch tells if a screen column is inside one of the ranges.
func inMatch(spans [][2]int, col int) bool {
	for _, s := range spans {
		if col >= s[0] && col < s[1] {
			return true
		}
	}
	return false
}

// cursorRow finds the row that holds the cursor.
func (m AlpacaModel) cursorRow(rows []alpacaRow, textW int) int {
	col := m.cursorVisualCol()
	chunk := 0
	if m.wrap && textW > 0 {
		chunk = col / textW
	}
	last := -1
	for i, r := range rows {
		if r.line != m.cy {
			continue
		}
		last = i
		if !m.wrap || r.start == chunk*textW {
			return i
		}
	}
	if last >= 0 {
		return last
	}
	return 0
}

// --- Keys ---

func (m AlpacaModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.readErr != nil {
		switch key {
		case "esc", "enter", "q", "ctrl+q", "ctrl+c":
			return m, func() tea.Msg { return AlpacaClosedMsg{Path: m.Path} }
		}
		return m, nil
	}

	if m.showHelp {
		switch key {
		case "ctrl+g", "esc", "enter", "q":
			m.showHelp = false
		}
		return m, nil
	}

	if m.pick {
		if m.pickSel < 0 {
			m.pickSel = 0
		}
		if m.pickSel >= len(alpacaLanguages) {
			m.pickSel = len(alpacaLanguages) - 1
		}
		switch key {
		case "up", "k":
			if m.pickSel > 0 {
				m.pickSel--
			}
		case "down", "j":
			if m.pickSel < len(alpacaLanguages)-1 {
				m.pickSel++
			}
		case "home", "g":
			m.pickSel = 0
		case "end", "G":
			m.pickSel = len(alpacaLanguages) - 1
		case "enter":
			m.chooseLanguage(alpacaLanguages[m.pickSel])
		case "esc", "ctrl+l":
			m.pick = false
		}
		return m, nil
	}

	if m.find {
		// The user is typing the text to find. Enter jumps to the next place
		// and keeps the line open, so a second Enter goes on.
		switch key {
		case "enter", "ctrl+n":
			m.findNext()
			return m, nil
		case "esc", "ctrl+f":
			// Closing the line also drops the marks, so the text looks as
			// it did before the search.
			m.find = false
			m.findErr = false
			m.findQuery = ""
			return m, nil
		case "backspace", "ctrl+h":
			if r := []rune(m.findQuery); len(r) > 0 {
				m.findQuery = string(r[:len(r)-1])
			}
			m.findErr = false
			return m, nil
		case "ctrl+u":
			m.findQuery = ""
			m.findErr = false
			return m, nil
		}
		if len(msg.Runes) > 0 && !msg.Alt {
			m.findQuery += cleanInput(string(msg.Runes))
			m.findErr = false
		}
		return m, nil
	}

	if m.saveAs {
		// The user is typing the name of a new file.
		switch key {
		case "enter":
			return m, m.confirmSaveAs()
		case "esc":
			m.saveAs = false
			m.quitAsk = false
			m.quitAfterSave = false
			m.status = "Not saved."
			m.statusErr = false
			return m, m.toast()
		case "backspace":
			if r := []rune(m.saveName); len(r) > 0 {
				m.saveName = string(r[:len(r)-1])
			}
			return m, nil
		case "ctrl+u":
			m.saveName = ""
			return m, nil
		}
		if len(msg.Runes) > 0 && !msg.Alt {
			m.saveName += cleanInput(string(msg.Runes))
		}
		return m, nil
	}

	if m.quitAsk {
		switch key {
		case "y":
			m.quitAfterSave = true
			cmd := m.save()
			if m.statusErr || m.saveAs {
				return m, cmd // a failed save, or a new file that needs a name
			}
			m.quitAfterSave = false
			return m, m.closeMsg(true)
		case "n":
			return m, m.closeMsg(false)
		case "c", "esc", "ctrl+q":
			m.quitAsk = false
			m.status = ""
		}
		return m, nil
	}

	switch key {
	case "ctrl+s":
		cmd := m.save()
		return m, cmd

	case "ctrl+q", "esc":
		return m.askQuit()

	case "ctrl+g":
		m.showHelp = true

	case "ctrl+f":
		m.find = true
		m.findErr = false
		m.status = ""

	case "ctrl+l":
		m.pick = true
		m.pickSel = m.langChoiceIndex()

	case "ctrl+w":
		m.wrap = !m.wrap
		m.top, m.left = 0, 0
		if m.wrap {
			m.status = "Word wrap on"
		} else {
			m.status = "Word wrap off"
		}
		m.statusErr = false
		return m, m.toast()

	case "ctrl+b":
		// The clean view takes the frame and the line numbers away, so a
		// block of text can be copied without them.
		m.clean = !m.clean
		m.top, m.left = 0, 0
		if m.clean {
			m.status = "Clean view: frame and numbers off"
		} else {
			m.status = "Frame and line numbers on"
		}
		m.statusErr = false
		return m, m.toast()

	case "ctrl+z":
		if m.undoLast() {
			m.status = "Undo"
		} else {
			m.status = "Nothing to undo"
		}
		m.statusErr = false
		return m, m.toast()

	case "ctrl+y":
		if m.redoLast() {
			m.status = "Redo"
		} else {
			m.status = "Nothing to redo"
		}
		m.statusErr = false
		return m, m.toast()

	case "ctrl+c":
		return m.askQuit()

	case "up", "ctrl+p":
		if m.cy > 0 {
			m.cy--
			m.clampCursorColumn()
		}

	case "down", "ctrl+n":
		if m.cy < len(m.lines)-1 {
			m.cy++
			m.clampCursorColumn()
		}

	case "left":
		if m.cx > 0 {
			m.cx--
		} else if m.cy > 0 {
			m.cy--
			m.cx = len([]rune(m.currentLine()))
		}

	case "right":
		if line := []rune(m.currentLine()); m.cx < len(line) {
			m.cx++
		} else if m.cy < len(m.lines)-1 {
			m.cy++
			m.cx = 0
		}

	case "home", "ctrl+a":
		m.cx = 0

	case "end", "ctrl+e":
		m.cx = len([]rune(m.currentLine()))

	case "pgup":
		m.cy = maxInt(0, m.cy-m.bodyHeight())
		m.clampCursorColumn()

	case "pgdown":
		m.cy = minInt(len(m.lines)-1, m.cy+m.bodyHeight())
		m.clampCursorColumn()

	case "tab":
		m.insertRunes("\t")

	case "enter":
		m.insertNewline()

	case "backspace", "ctrl+h":
		m.backspace()

	case "delete", "ctrl+d":
		m.deleteForward()

	case "space":
		m.insertRunes(" ")

	default:
		// Printable keys arrive as runes. Alt and control keys are not text.
		// A paste also arrives this way, and it can hold many lines.
		if len(msg.Runes) > 0 && !msg.Alt {
			m.insertText(string(msg.Runes))
		}
	}
	return m, nil
}

// clampCursorColumn keeps the cursor inside the new line after a vertical
// move, like every editor does.
func (m *AlpacaModel) clampCursorColumn() {
	if n := len([]rune(m.currentLine())); m.cx > n {
		m.cx = n
	}
	if m.cx < 0 {
		m.cx = 0
	}
}

// snapshot copies the text and the cursor for an undo step.
func (m AlpacaModel) snapshot() alpacaEdit {
	return alpacaEdit{lines: append([]string(nil), m.lines...), cx: m.cx, cy: m.cy}
}

// pushUndo keeps the text as it is now, before a change. A new change also
// drops the redo steps, because they belong to a text that is gone.
func (m *AlpacaModel) pushUndo() {
	m.undo = append(m.undo, m.snapshot())
	if len(m.undo) > alpacaEditLimit {
		m.undo = m.undo[len(m.undo)-alpacaEditLimit:]
	}
	m.redo = nil
}

// restore puts a saved step back on the screen.
func (m *AlpacaModel) restore(e alpacaEdit) {
	m.lines = append([]string(nil), e.lines...)
	if len(m.lines) == 0 {
		m.lines = []string{""}
	}
	m.cy = minInt(maxInt(e.cy, 0), len(m.lines)-1)
	m.cx = maxInt(e.cx, 0)
	m.clampCursorColumn()
	m.dirty = m.Content() != m.savedText
	m.statusErr = false
	m.highlight()
}

// undoLast takes the last change back. It reports false when there is
// nothing to take back.
func (m *AlpacaModel) undoLast() bool {
	if len(m.undo) == 0 {
		return false
	}
	m.redo = append(m.redo, m.snapshot())
	last := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	m.restore(last)
	return true
}

// redoLast puts the last change back after an undo.
func (m *AlpacaModel) redoLast() bool {
	if len(m.redo) == 0 {
		return false
	}
	m.undo = append(m.undo, m.snapshot())
	last := m.redo[len(m.redo)-1]
	m.redo = m.redo[:len(m.redo)-1]
	m.restore(last)
	return true
}

// insertText inserts a whole string, as a paste does. A paste arrives in one
// key message, so the line breaks must be split into lines here; a plain
// insert would keep them inside one line and the file would show one line.
func (m *AlpacaModel) insertText(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if !strings.Contains(text, "\n") {
		m.insertRunes(text)
		return
	}
	m.pushUndo()
	line := []rune(m.currentLine())
	at := minInt(maxInt(m.cx, 0), len(line))
	head, tail := string(line[:at]), string(line[at:])
	parts := strings.Split(text, "\n")
	last := parts[len(parts)-1]
	next := make([]string, 0, len(m.lines)+len(parts)-1)
	next = append(next, m.lines[:m.cy]...)
	next = append(next, head+parts[0])
	next = append(next, parts[1:len(parts)-1]...)
	next = append(next, last+tail)
	next = append(next, m.lines[m.cy+1:]...)
	m.lines = next
	m.cy += len(parts) - 1
	m.cx = len([]rune(last))
	m.dirty = true
	m.highlight()
}

// cleanInput drops line breaks and control characters from a one-line input
// such as the find text or the file name, so a pasted block cannot break it.
func cleanInput(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (m *AlpacaModel) insertRunes(text string) {
	m.pushUndo()
	line := []rune(m.currentLine())
	at := minInt(maxInt(m.cx, 0), len(line))
	next := make([]rune, 0, len(line)+len([]rune(text)))
	next = append(next, line[:at]...)
	next = append(next, []rune(text)...)
	next = append(next, line[at:]...)
	m.lines[m.cy] = string(next)
	m.cx = at + len([]rune(text))
	m.dirty = true
	m.highlight()
}

func (m *AlpacaModel) insertNewline() {
	m.pushUndo()
	line := []rune(m.currentLine())
	at := minInt(maxInt(m.cx, 0), len(line))
	head, tail := string(line[:at]), string(line[at:])
	m.lines[m.cy] = head
	m.lines = append(m.lines, "")
	copy(m.lines[m.cy+2:], m.lines[m.cy+1:])
	m.lines[m.cy+1] = tail
	m.cy++
	m.cx = 0
	m.dirty = true
	m.highlight()
}

func (m *AlpacaModel) backspace() {
	if m.cx > 0 {
		m.pushUndo()
		line := []rune(m.currentLine())
		at := minInt(m.cx, len(line))
		m.lines[m.cy] = string(line[:at-1]) + string(line[at:])
		m.cx--
		m.dirty = true
		m.highlight()
		return
	}
	if m.cy == 0 {
		return
	}
	m.pushUndo()
	prev := []rune(m.lines[m.cy-1])
	m.lines[m.cy-1] = string(prev) + m.currentLine()
	m.lines = append(m.lines[:m.cy], m.lines[m.cy+1:]...)
	m.cy--
	m.cx = len(prev)
	m.dirty = true
	m.highlight()
}

func (m *AlpacaModel) deleteForward() {
	line := []rune(m.currentLine())
	if m.cx < len(line) {
		m.pushUndo()
		at := maxInt(m.cx, 0)
		m.lines[m.cy] = string(line[:at]) + string(line[at+1:])
		m.dirty = true
		m.highlight()
		return
	}
	if m.cy >= len(m.lines)-1 {
		return
	}
	m.pushUndo()
	m.lines[m.cy] = m.currentLine() + m.lines[m.cy+1]
	m.lines = append(m.lines[:m.cy+1], m.lines[m.cy+2:]...)
	m.dirty = true
	m.highlight()
}

// findNext moves the cursor to the next place the query appears. The search
// starts after the cursor and wraps to the top, so the last match leads back
// to the first one.
func (m *AlpacaModel) findNext() {
	q := strings.ToLower(m.findQuery)
	if q == "" || len(m.lines) == 0 {
		m.findErr = false
		return
	}
	needle := []rune(q)
	for step := 0; step <= len(m.lines); step++ {
		line := (m.cy + step) % len(m.lines)
		hay := []rune(strings.ToLower(m.lines[line]))
		from := 0
		if step == 0 {
			from = minInt(maxInt(m.cx, 0), len(hay))
			// A second Enter must move on, not stay on the same word.
			if indexRunes(hay[from:], needle) == 0 {
				from += len(needle)
			}
		}
		if from > len(hay) {
			continue
		}
		if idx := indexRunes(hay[from:], needle); idx >= 0 {
			m.cy = line
			m.cx = from + idx
			m.findErr = false
			return
		}
	}
	m.findErr = true
}

// indexRunes gives the first place needle appears in hay, or -1.
func indexRunes(hay, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(hay) {
		return -1
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		if equalRunes(hay[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// askQuit asks before it throws unsaved changes away.
func (m AlpacaModel) askQuit() (tea.Model, tea.Cmd) {
	if !m.dirty {
		return m, m.closeMsg(false)
	}
	m.quitAsk = true
	return m, nil
}

// save writes the file. A new text has no path yet, so it asks for a name
// first. A failure stays on the screen in red; a success shows "Saved!" for a
// few seconds and tells the app the new text.
func (m *AlpacaModel) save() tea.Cmd {
	if strings.TrimSpace(m.Path) == "" {
		if strings.TrimSpace(m.saveName) == "" {
			m.saveName = m.Name
		}
		m.saveAs = true
		m.status = ""
		return nil
	}
	return m.write()
}

// confirmSaveAs takes the typed name, writes the new file there and finishes
// the save. It never overwrites a file: a name that is taken is refused with
// a message, so the user can pick another one.
func (m *AlpacaModel) confirmSaveAs() tea.Cmd {
	path, err := ExpandPath(m.saveName)
	if err != nil {
		m.status = "Save failed: " + err.Error()
		m.statusErr = true
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		m.status = "Save failed: " + filepath.Base(path) + " already exists. Type another name."
		m.statusErr = true
		return nil
	}
	m.Path = path
	m.Name = filepath.Base(path)
	m.saveAs = false
	m.status = ""
	m.statusErr = false
	m.highlight() // the extension may name a different language
	cmd := m.save()
	if m.statusErr {
		return cmd
	}
	// The new file is written. The editor closes, so the app adds the file
	// to the Attachment Manager and moves the user to that list at once.
	m.quitAfterSave = false
	return tea.Batch(cmd, m.closeMsg(true))
}

// write saves the text to the path the editor already has.
func (m *AlpacaModel) write() tea.Cmd {
	if err := SaveTextFile(m.Path, m.Content()); err != nil {
		m.status = "Save failed: " + err.Error()
		m.statusErr = true
		return nil
	}
	m.dirty = false
	m.savedText = m.Content()
	m.quitAsk = false
	m.status = "Saved!"
	m.statusErr = false
	path, text := m.Path, m.Content()
	return tea.Batch(
		func() tea.Msg { return FileSavedMsg{Path: path, Content: text} },
		m.toast(),
	)
}

// closeMsg tells the app to put the Attachment Manager back.
func (m AlpacaModel) closeMsg(saved bool) tea.Cmd {
	path, text := m.Path, m.Content()
	return func() tea.Msg { return AlpacaClosedMsg{Path: path, Content: text, Saved: saved} }
}

// toast clears the status note after a few seconds.
func (m *AlpacaModel) toast() tea.Cmd {
	m.toastGen++
	gen := m.toastGen
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg { return alpacaToastMsg{gen: gen} })
}

// --- View ---

var (
	alpacaStatusStyle = lipgloss.NewStyle().
				Background(lipgloss.Color("236")).
				Foreground(lipgloss.Color("252"))
	alpacaNameStyle  = lipgloss.NewStyle().Bold(true).Foreground(colorCyan)
	alpacaDirtyStyle = lipgloss.NewStyle().Bold(true).Foreground(colorYellow)
	alpacaSavedStyle = lipgloss.NewStyle().Foreground(colorGreen)
	alpacaErrStyle   = lipgloss.NewStyle().Bold(true).Foreground(colorRed)
	alpacaGutter     = lipgloss.NewStyle().Foreground(colorGray)
	alpacaLangStyle  = lipgloss.NewStyle().Foreground(colorGray)
	alpacaCursor     = lipgloss.NewStyle().Reverse(true)
	alpacaMatchStyle = lipgloss.NewStyle().
				Background(lipgloss.Color("226")).
				Foreground(lipgloss.Color("16"))
)

// alpacaMatchKey marks a cell that shows part of the search text. It is not a
// palette entry, because the mark colour is the same for every language.
const alpacaMatchKey = -2

// View draws the editor: the text, the status bar and the help bar.
func (m AlpacaModel) View() string {
	if m.readErr != nil {
		return m.errorView()
	}
	if m.width < 1 || m.height < 1 {
		return ""
	}
	if m.showHelp {
		return m.helpView()
	}
	if m.pick {
		return m.pickView()
	}
	if m.width < 6 || m.height < 5 {
		return m.tinyView()
	}

	numW, textW := m.colWidths()
	if !m.wrap {
		// Move the window sideways so the cursor stays in view.
		col := m.cursorVisualCol()
		if col < m.left {
			m.left = col
		}
		if col >= m.left+textW {
			m.left = col - textW + 1
		}
		if m.left < 0 {
			m.left = 0
		}
	}

	rows := m.rows(textW)
	cur := m.cursorRow(rows, textW)
	bodyH := m.bodyHeight()
	promptH := 0
	if m.saveAs || m.find {
		// The name line or the find line takes one row of the text area.
		promptH = 1
		bodyH = maxInt(bodyH-1, 1)
	}
	if cur < m.top {
		m.top = cur
	}
	if cur >= m.top+bodyH {
		m.top = cur - bodyH + 1
	}
	if m.top > len(rows)-bodyH {
		m.top = len(rows) - bodyH
	}
	if m.top < 0 {
		m.top = 0
	}

	body := make([]string, 0, m.viewHeight())
	for i := 0; i < bodyH; i++ {
		idx := m.top + i
		switch {
		case idx < len(rows):
			body = append(body, m.renderRow(rows[idx], numW, textW, idx == cur))
		case numW > 0:
			body = append(body, alpacaGutter.Render(strings.Repeat(" ", numW+1))+
				alpacaGutter.Render("~"))
		default:
			// Past the last line the row shows the vim mark for empty text.
			body = append(body, alpacaGutter.Render("~"))
		}
	}
	if promptH > 0 {
		if m.saveAs {
			body = append(body, m.saveAsLine())
		} else {
			body = append(body, m.findLine())
		}
	}
	body = append(body, m.statusBar(), m.helpBar())
	if m.clean {
		// No frame: every row starts at the left edge of the window.
		return strings.Join(body, "\n")
	}
	return frameBox(body, m.innerWidth(), m.viewHeight(), 0, colorGray)
}

// tinyView is the whole editor when the window is too small for a frame: one
// line of text, so nothing is drawn outside the window.
func (m AlpacaModel) tinyView() string {
	return truncatePlain(expandTabs(m.currentLine(), alpacaTabWidth), m.width)
}

// frameBox draws the lines inside a rounded frame. Lines longer than the
// frame are cut, and short lines are filled, so the border stays straight and
// every row has the same width.
func frameBox(lines []string, innerW, innerH, padH int, border lipgloss.Color) string {
	cut := make([]string, 0, len(lines))
	for _, l := range lines {
		cut = append(cut, truncateStyled(l, innerW))
	}
	lines = cut
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	// Width counts the padding as well as the text, so the padding is added
	// to it; the border then adds the two outer columns.
	st := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		Width(innerW + 2*padH)
	if padH > 0 {
		st = st.Padding(0, padH)
	}
	return st.Render(strings.Join(lines, "\n"))
}

// saveAsLine is the row where the user types the name of a new file.
func (m AlpacaModel) saveAsLine() string {
	w := m.innerWidth()
	text := " Save as: " + m.saveName + " "
	if r := []rune(text); len(r) > w {
		// A long path keeps its end, where the name is, in view.
		n := maxInt(w-1, 1)
		text = "…" + string(r[len(r)-n:])
	}
	return alpacaStatusStyle.Render(truncatePlain(text, w))
}

// findLine is the row where the user types the text to find.
func (m AlpacaModel) findLine() string {
	w := m.innerWidth()
	text := " Find: " + m.findQuery
	if m.findErr {
		text += "  (no match)"
	}
	return alpacaStatusStyle.Render(truncatePlain(text, w))
}

// pickView is the language list. It covers the screen while it is open, so a
// small window never cuts a row in half.
func (m AlpacaModel) pickView() string {
	if m.width < 1 || m.height < 1 {
		return ""
	}
	if m.pickSel < 0 {
		m.pickSel = 0
	}
	if m.pickSel >= len(alpacaLanguages) {
		m.pickSel = len(alpacaLanguages) - 1
	}
	if m.height < 5 {
		// A window this short shows only the row the user is on.
		c := alpacaLanguages[m.pickSel]
		return truncatePlain("> "+c.label+" "+c.ext, m.width)
	}
	pad := 0
	if m.width >= 32 {
		pad = 1
	}
	innerW := maxInt(m.width-2-2*pad, 1)
	innerH := m.viewHeight()
	// Title, blank, list, blank, help: the list gets the rest.
	rows := innerH - 4
	if rows < 1 {
		rows = 1
	}
	top := 0
	if m.pickSel >= rows {
		top = m.pickSel - rows + 1
	}
	lines := []string{alpacaNameStyle.Render(truncatePlain("Language - colours and format", innerW)), ""}
	for i := 0; i < rows; i++ {
		idx := top + i
		if idx >= len(alpacaLanguages) {
			break
		}
		c := alpacaLanguages[idx]
		mark := "  "
		switch {
		case idx == m.pickSel:
			mark = "> "
		case c.name == m.currentLang():
			mark = "* " // the language in use now
		}
		line := fmt.Sprintf("%s%-14s %s", mark, c.label, c.ext)
		line = truncatePlain(line, innerW)
		if idx == m.pickSel {
			line = alpacaCursor.Render(padRight(line, innerW))
		}
		lines = append(lines, line)
	}
	if innerH >= 5 {
		lines = append(lines, "", grayText(truncatePlain("Up/Down choose  Enter apply  Esc cancel", innerW)))
	}
	return frameBox(lines, innerW, innerH, pad, colorGray)
}

// currentLang is the language whose colours are on the screen now.
func (m AlpacaModel) currentLang() string {
	if m.langName != "" {
		return m.langName
	}
	if m.lang == "" {
		return "plaintext"
	}
	return m.lang
}

// padRight fills a line with spaces to the whole width, so a highlight bar
// goes all the way across.
func padRight(s string, width int) string {
	if n := width - len([]rune(s)); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return truncatePlain(s, width)
}

// renderRow draws one row with its line number and the cursor block.
func (m AlpacaModel) renderRow(r alpacaRow, numW, textW int, cursorHere bool) string {
	var b strings.Builder
	if numW > 0 {
		if r.start == 0 {
			b.WriteString(alpacaGutter.Render(fmt.Sprintf("%*d ", numW, r.line+1)))
		} else {
			b.WriteString(strings.Repeat(" ", numW+1))
		}
	}
	// An empty line shows the vim mark, so a blank line is easy to see and
	// to copy. The mark goes away as soon as the line holds text, and it
	// comes back when the line is empty again. It is not text: the cursor
	// on the line is drawn instead.
	if r.start == 0 && len(r.cells) == 0 && !cursorHere {
		b.WriteString(alpacaGutter.Render("~"))
		return b.String()
	}

	visible := r.cells
	start := 0
	if !m.wrap {
		start = m.left
	}
	if start > len(visible) {
		start = len(visible)
	}
	visible = visible[start:]
	if len(visible) > textW {
		visible = visible[:textW]
	}

	cursorCol := -1
	if cursorHere {
		cursorCol = m.cursorVisualCol() - start
	}
	// A cell in the search text is drawn in the mark colour, so the user
	// sees every match, not only the one under the cursor.
	// r.start moves with soft wrap, start with the side scroll, so the mark
	// needs both to find the cell in the whole line.
	spans := m.matchSpans(r.line)
	base := r.start + start
	style := func(i int) int {
		if inMatch(spans, base+i) {
			return alpacaMatchKey
		}
		return visible[i].st
	}
	for i := 0; i < len(visible); i++ {
		if i == cursorCol {
			b.WriteString(alpacaCursor.Render(string(visible[i].r)))
			continue
		}
		// One colour run costs one escape sequence, so neighbours with the
		// same colour are written together.
		j := i + 1
		for j < len(visible) && j != cursorCol && style(j) == style(i) {
			j++
		}
		runes := make([]rune, 0, j-i)
		for k := i; k < j; k++ {
			runes = append(runes, visible[k].r)
		}
		text := string(runes)
		switch st := style(i); {
		case st == alpacaMatchKey:
			text = alpacaMatchStyle.Render(text)
		case st >= 0 && st < len(m.palette):
			text = m.palette[st].Render(text)
		}
		b.WriteString(text)
		i = j - 1
	}
	if cursorHere && cursorCol >= len(visible) {
		// The cursor sits after the last character: draw it as a space.
		b.WriteString(alpacaCursor.Render(" "))
	}
	return b.String()
}

// statusBar is the bar under the text: the file name, the Modified mark, the
// message and the cursor position. A narrow window shows fewer parts, and the
// name is cut last, so the message that says what happened stays readable.
func (m AlpacaModel) statusBar() string {
	w := m.innerWidth()
	right := ""
	if w >= 34 {
		right = fmt.Sprintf("Ln %d, Col %d ", m.cy+1, m.cx+1)
	}
	avail := w - lipgloss.Width(right)
	if avail < 1 {
		avail, right = w, ""
	}

	var msg string
	msgStyle := alpacaSavedStyle
	switch {
	case m.quitAsk:
		msg, msgStyle = "Save? y yes, n no, c cancel", alpacaDirtyStyle
	case m.findErr:
		msg, msgStyle = "No match", alpacaErrStyle
	case m.status != "" && m.statusErr:
		msg, msgStyle = m.status, alpacaErrStyle
	case m.status != "":
		msg = m.status
	}

	name := m.Name
	if name == "" {
		name = filepath.Base(m.Path)
	}
	// The message keeps up to half of the bar, the name takes the rest.
	msgW := 0
	if msg != "" && avail >= 20 {
		msgW = minInt(lipgloss.Width(msg), avail/2)
	}
	nameW := avail - msgW - 1
	if nameW < 4 {
		msgW, nameW = 0, avail-1
	}
	nameW = maxInt(nameW, 0)

	parts := []string{" " + alpacaNameStyle.Render(truncatePlain(name, nameW))}
	used := 1 + minInt(lipgloss.Width(name), nameW)
	if w >= 50 && m.lang != "" {
		parts = append(parts, " "+alpacaLangStyle.Render(m.lang))
		used += lipgloss.Width(m.lang) + 1
	}
	if m.dirty && used+9 <= avail {
		parts = append(parts, " "+alpacaDirtyStyle.Render("Modified"))
		used += 9
	}
	if msgW > 0 {
		text := truncatePlain(msg, msgW)
		parts = append(parts, " "+msgStyle.Render(text))
		used += 1 + lipgloss.Width(text)
	}
	gap := avail - used
	if gap < 0 {
		gap = 0
	}
	return alpacaStatusStyle.Render(strings.Join(parts, "") + strings.Repeat(" ", gap) + right)
}

// helpBar is the last line: the keys that matter. It is kept to one line,
// because the height of the editor counts on it. A narrow window shows a
// shorter list instead of a cut one.
func (m AlpacaModel) helpBar() string {
	w := m.innerWidth()
	line := " ^S save  ^Q quit  ^G help  ^W wrap  ^F find  ^L lang  ^B clean  ^Z undo  ^Y redo"
	switch {
	case m.saveAs:
		line = " Enter save  Esc cancel"
	case m.find:
		line = " Enter next  Esc close"
	case w < 22:
		line = " ^S ^Q ^G"
	case w < 34:
		line = " ^S save ^Q quit ^G help"
	case w < 48:
		line = " ^S save ^Q quit ^Z undo ^Y redo"
	case w < 60:
		line = " ^S save ^Q quit ^G help ^Z undo ^Y redo"
	case w < 74:
		line = " ^S save ^Q quit ^G help ^F find ^Z undo ^Y redo"
	case w < 90:
		line = " ^S save ^Q quit ^G help ^W wrap ^F find ^Z undo ^Y redo"
	}
	return grayText(truncatePlain(line, w))
}

// helpView is the full keyboard reference, drawn over the text. It is made to
// fit the window: the frame is drawn to the window width, long lines wrap or
// are cut, and the rows that do not fit are left out with the last rows.
func (m AlpacaModel) helpView() string {
	if m.width < 1 || m.height < 1 {
		return ""
	}
	if m.width < 8 || m.height < 4 {
		return grayText(truncatePlain("^S save ^Q quit ^G close", m.width))
	}
	// Each row has a long text and a short one: a narrow window uses the
	// short text, so more keys fit on the screen.
	rows := [][3]string{
		{"Ctrl+S", "save the file (a new text asks for a name first)", "save (new text: ask name)"},
		{"Ctrl+Q / Esc", "quit (asks to save when there are changes)", "quit (asks to save)"},
		{"Ctrl+Z", "undo the last change (a whole paste is one step)", "undo"},
		{"Ctrl+Y", "redo the change that was undone", "redo"},
		{"Ctrl+G", "close this help", "close this help"},
		{"Ctrl+W", "word wrap on or off", "word wrap on/off"},
		{"Ctrl+F", "find text (Enter next, Esc close)", "find text"},
		{"Ctrl+L", "change the language and the file format", "language + format"},
		{"Ctrl+B", "hide or show the frame and the line numbers", "frame + numbers"},
		{"Arrows", "move the cursor", "move cursor"},
		{"Home / End", "start or end of the line", "line start/end"},
		{"PgUp / PgDn", "one screen up or down", "screen up/down"},
		{"Ctrl+A / Ctrl+E", "start or end of the line", "line start/end"},
		{"Backspace / Del", "remove the character before or at the cursor", "delete a character"},
		{"Enter", "new line", "new line"},
		{"Tab", "insert a tab", "insert a tab"},
	}
	keyStyle := lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	descStyle := lipgloss.NewStyle().Foreground(colorGray)
	pad := 0
	if m.width >= 32 {
		pad = 2
	}
	innerW := maxInt(m.width-2-2*pad, 1)
	innerH := m.viewHeight()

	keyW := 0
	for _, r := range rows {
		if n := len([]rune(r[0])); n > keyW {
			keyW = n
		}
	}
	keyW = minInt(keyW, maxInt(innerW/2, 1))

	lines := []string{alpacaNameStyle.Render(truncatePlain("Alpaca - keyboard help", innerW))}
	if innerH > 3 {
		lines = append(lines, "")
	}
	// One row of the hint stays at the bottom when there is room for it.
	bodyMax := innerH
	if innerH >= 6 {
		bodyMax -= 2 // blank and hint
	}
	cut := false
	for _, r := range rows {
		if len(lines) >= bodyMax {
			cut = true
			break
		}
		desc := r[1]
		if innerW < 46 {
			desc = r[2]
		}
		key := padRight(truncatePlain(r[0], keyW), keyW)
		descW := innerW - keyW - 1
		if descW < 6 {
			// Too narrow for two columns: the key sits above its text.
			lines = append(lines, keyStyle.Render(key))
			for _, part := range wrapPlain(desc, innerW) {
				if len(lines) >= bodyMax {
					break
				}
				lines = append(lines, descStyle.Render(part))
			}
			continue
		}
		for i, part := range wrapPlain(desc, descW) {
			if len(lines) >= bodyMax {
				break
			}
			if i == 0 {
				lines = append(lines, keyStyle.Render(key)+" "+descStyle.Render(part))
			} else {
				lines = append(lines, strings.Repeat(" ", keyW+1)+descStyle.Render(part))
			}
		}
	}
	if cut && bodyMax > 0 && bodyMax <= len(lines) {
		// Some keys do not fit: the dots say the list goes on.
		lines[bodyMax-1] = grayText(" …")
	}
	if innerH >= 6 {
		hint := "Press Ctrl+G or Esc to close."
		if innerW < 30 {
			hint = "Ctrl+G or Esc: close"
		}
		lines = append(lines, "", grayText(truncatePlain(hint, innerW)))
	}
	return frameBox(lines, innerW, innerH, pad, colorGray)
}

// errorView is what the app shows when the file cannot be opened: a clear
// message and one key to leave, so the Attachment Manager can take over again.
func (m AlpacaModel) errorView() string {
	if m.width < 1 || m.height < 1 {
		return ""
	}
	pad := 0
	if m.width >= 30 {
		pad = 2
	}
	innerW := maxInt(minInt(m.width-8, 70), 1)
	if pad > 0 {
		innerW = maxInt(minInt(m.width-2-2*pad-4, 70), 1)
	}
	var boxLines []string
	boxLines = append(boxLines, alpacaErrStyle.Render(truncatePlain("Alpaca cannot open this file", innerW)))
	if m.height >= 6 {
		boxLines = append(boxLines, "")
	}
	for _, part := range wrapPlain(m.readErr.Error(), innerW) {
		boxLines = append(boxLines, grayText(part))
	}
	if m.height >= 6 {
		boxLines = append(boxLines, "", grayText(truncatePlain("Press Esc or Enter to go back.", innerW)))
	}
	// The box is centered and never taller than the window.
	show := minInt(len(boxLines), maxInt(m.height-4, 1))
	box := frameBox(boxLines[:show], innerW, show, pad, colorRed)
	top := maxInt((m.height-lipgloss.Height(box))/2, 0)
	left := maxInt((m.width-lipgloss.Width(box))/2, 0)
	return lipgloss.NewStyle().Margin(top, 0, 0, left).Render(box)
}

// truncateStyled cuts a string that already has colours to a width. The
// escape codes take no room on the screen, so they are kept and the text is
// cut where the screen ends.
func truncateStyled(s string, width int) string {
	if width < 1 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(s)
}

// wrapPlain breaks a plain text into lines of at most width runes. A word
// that is longer than the width is cut.
func wrapPlain(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		for len([]rune(word)) > width {
			if line != "" {
				out = append(out, line)
				line = ""
			}
			r := []rune(word)
			out = append(out, string(r[:width]))
			word = string(r[width:])
		}
		if word == "" {
			continue
		}
		if line == "" {
			line = word
		} else if len([]rune(line))+1+len([]rune(word)) <= width {
			line += " " + word
		} else {
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}

// truncatePlain cuts a plain string to a width, in runes.
func truncatePlain(s string, width int) string {
	if width < 0 {
		width = 0
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width == 0 {
		return ""
	}
	return string(r[:width-1]) + "…"
}
