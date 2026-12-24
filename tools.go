package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type toolSpec struct {
	name        string
	description string
	properties  map[string]interface{}
	required    []string
	run         func(args map[string]interface{}) (string, error)
}

func strProp(desc string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": desc}
}

// enumProp is a text parameter with a closed list of values. A small model
// picks a listed value far more often than it writes a free one.
func enumProp(desc string, values ...string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": desc, "enum": values}
}

// Path note used in every path description: the rule is the same everywhere,
// so the model reads it the same way in each tool.
const pathRule = "Use the relative path from the folder the user started the app in, never an absolute path and never \"..\"."

var toolSpecs = []toolSpec{
	{
		name:        "get_current_time",
		description: "Get the current date and time on the user's computer. Call this when the answer needs today's date or the time. Do not guess the date.",
		properties: map[string]interface{}{
			"timezone": strProp("Optional. Leave it out for the user's own time. When present, use an IANA time zone name such as \"Europe/Paris\", \"America/New_York\" or \"UTC\". Do not use a number or a city nickname."),
		},
		required: []string{},
		run:      toolCurrentTime,
	},
	{
		name:        "calculate",
		description: "Evaluate one math expression exactly. Call this for every sum, percentage or unit change instead of guessing. One expression only: no words, no units and no equals sign inside it.",
		properties: map[string]interface{}{
			"expression": strProp("The math expression with numbers and + - * / % ^ ( ), for example \"(12.5 * 4) / 3\" or \"sqrt(16)\". Do not add units, thousands commas or \"=\"."),
		},
		required: []string{"expression"},
		run:      toolCalculate,
	},
	{
		name:        "list_files",
		description: "List the files and folders inside one folder. Use this first when you do not know which files exist. Hidden names that start with \".\" are not shown. The list stops at 200 names.",
		properties: map[string]interface{}{
			"path": strProp("Optional. The relative path of the folder to list, for example \".\" for the start folder or \"src/utils\". Leave it out to list the folder the user started this app in. " + pathRule),
		},
		required: []string{},
		run:      toolListFiles,
	},
	{
		name:        "read_file",
		description: "Read one text file and return its first 20000 characters. The file MUST already exist. If you are not sure that it exists, use list_files first. Use get_file_metadata first when the file may be large. Binary files are refused.",
		properties: map[string]interface{}{
			"path": strProp("The relative path of the file to read, for example \"README.md\" or \"src/main.go\". " + pathRule),
		},
		required: []string{"path"},
		run:      toolReadFile,
	},
	{
		name:        "get_file_metadata",
		description: "Get the size in bytes, the creation date and the modification date of one file. Call this before read_file when the file may be large. The file MUST already exist. If you are not sure that it exists, use list_files first.",
		properties: map[string]interface{}{
			"path": strProp("The relative path of one file, for example \"data/report.csv\". " + pathRule),
		},
		required: []string{"path"},
		run:      toolGetFileMetadata,
	},
	{
		name:        "grep_search",
		description: "Search one exact text in the text files of a folder and its subfolders. Returns each match as \"file:line: text\", with the line number, at most 20 matches. Use this to find where a name, a function or a word is used before you read or change a file.",
		properties: map[string]interface{}{
			"text": strProp("The exact text to find, for example \"TODO\" or \"func main\". Upper and lower case must match. This is not a regular expression: \".*\" and \"^\" are plain text here."),
			"path": strProp("Optional. The relative path of the folder to search, for example \"src\". Leave it out to search the folder the user started this app in. " + pathRule),
		},
		required: []string{"text"},
		run:      toolGrepSearch,
	},
	{
		name:        "browse_dirs",
		description: "List only the folders inside a folder, so you can walk the project tree and find where to write. Use list_files to see the files inside one folder. The folder the user started the app in is the root: a path cannot go above it, and a symlink to a folder is not followed.",
		properties: map[string]interface{}{
			"path":  strProp("Optional. The relative path of the folder to look in, for example \"src\". Leave it out for the root folder. " + pathRule),
			"depth": enumProp("Optional. \"1\" shows only the folders directly inside. \"2\" also shows the folders inside those. Leave it out for 1.", "1", "2"),
		},
		required: []string{},
		run:      toolBrowseDirs,
	},
}

// toolInstructions are the rules the model hears when it can call tools. They
// are one short list, because a small model follows a numbered rule much
// better than a long text, and every tool description repeats its own part.
func toolInstructions() string {
	specs := activeToolSpecs()
	names := make([]string, 0, len(specs))
	for _, t := range specs {
		names = append(names, t.name)
	}
	rules := []string{
		"Tools: " + strings.Join(names, ", ") + ".",
		"Use a tool when you need files, the time, or exact math. Do not guess.",
		"Call one tool at a time. Wait for its result.",
		"Paths are relative to the project folder, e.g. src/main.go. Never use absolute paths, .., or names starting with .",
		"A file must exist before you read, edit, append, or trash it. If unsure, call list_files first.",
		"If a tool returns \"error: ...\", fix the call or tell the user. Never claim success before the tool result.",
		"If you are unsure, ask the user or say you do not know.",
	}
	if writeToolsOn() {
		rules = append(rules, "Use write_file for new files, edit_file for small changes, append_file to add to an existing file.")
	}
	return "TOOLS\n" + strings.Join(rules, "\n")
}

// activeToolSpecs is every tool the model may use right now. The write tools
// are only there when the user turned them on with :writes on.
func activeToolSpecs() []toolSpec {
	if writeToolsOn() {
		return append(append([]toolSpec(nil), toolSpecs...), writeSpecs...)
	}
	return toolSpecs
}

// toolDefs describes every tool to the model.
func toolDefs() []ToolDef {
	specs := activeToolSpecs()
	defs := make([]ToolDef, 0, len(specs))
	for _, t := range specs {
		required := t.required
		if required == nil {
			required = []string{}
		}
		defs = append(defs, ToolDef{
			Type: "function",
			Function: ToolDefFunction{
				Name:        t.name,
				Description: t.description,
				Parameters: map[string]interface{}{
					"type":       "object",
					"properties": t.properties,
					"required":   required,
				},
			},
		})
	}
	return defs
}

// runTool runs one tool and returns its result as text. Errors come back as
// text too, so the model can read them and try something else.
func runTool(name string, args map[string]interface{}) string {
	// Models sometimes send "Calculate", " calculate" or "functions.calculate".
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimPrefix(name, "functions.")
	for _, t := range activeToolSpecs() {
		if t.name == name {
			out, err := t.run(args)
			if err != nil {
				return "error: " + err.Error()
			}
			return out
		}
	}
	return "error: unknown tool " + name
}

// argText turns one argument value into trimmed text. Only plain values are
// used: a model that sends an object or a list here made a mistake, and
// passing its text on would only confuse the tool.
func argText(v interface{}) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "", false
	case string:
		return strings.TrimSpace(t), true
	case float64, bool, int, int64:
		return strings.TrimSpace(fmt.Sprint(t)), true
	}
	return "", false
}

// argString returns args[key] as text. When the key is missing, the only other
// text argument is used: models often send the value under a name they made up
// ("expr" instead of "expression", "file" instead of "path"), and without
// this the tool would fail on a call that was really fine.
func argString(args map[string]interface{}, key string) string {
	if s, ok := argText(args[key]); ok {
		return s
	}
	only, found := "", 0
	for k, v := range args {
		if k == key {
			continue
		}
		if s, ok := argText(v); ok && s != "" {
			only = s
			found++
		}
	}
	if found == 1 {
		return only
	}
	return ""
}

func toolCurrentTime(args map[string]interface{}) (string, error) {
	now := time.Now()
	if tz := argString(args, "timezone"); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return "", fmt.Errorf("unknown time zone %q (use a name like Europe/Paris)", tz)
		}
		now = now.In(loc)
	}
	return now.Format("Monday, 2 January 2006, 15:04:05 MST (UTC-07:00)"), nil
}

func toolCalculate(args map[string]interface{}) (string, error) {
	expr := argString(args, "expression")
	if expr == "" {
		return "", fmt.Errorf("missing expression")
	}
	v, err := evalExpr(expr)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat(v, 'g', 12, 64), nil
}

// safePath resolves p relative to the folder the app was started in and
// refuses anything outside of it (also through symlinks) and hidden files.
func safePath(p string) (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if p == "" {
		p = "."
	}
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(root, full)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realFull, err := filepath.EvalSymlinks(filepath.Clean(full))
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%q does not exist: use list_files to see which files and folders there are", p)
		}
		return "", fmt.Errorf("cannot access %q", p)
	}
	rel, err := filepath.Rel(realRoot, realFull)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q is outside the folder the app was started in", p)
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part != "." && strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("hidden files and folders are not accessible")
		}
	}
	return realFull, nil
}

func toolListFiles(args map[string]interface{}) (string, error) {
	dir, err := safePath(argString(args, "path"))
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
		if len(names) == 200 {
			names = append(names, "... (more files not shown)")
			break
		}
	}
	if len(names) == 0 {
		return "(empty folder)", nil
	}
	return strings.Join(names, "\n"), nil
}

func toolReadFile(args map[string]interface{}) (string, error) {
	path, err := safePath(argString(args, "path"))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("that is a folder, use list_files instead")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	capped := limitsOn() // decided once, used for the read and the cut
	data, err := io.ReadAll(limitedReader(f, maxAttachBytes, capped))
	if err != nil {
		return "", err
	}
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", fmt.Errorf("that looks like a binary file, not text")
	}
	return cutText(string(data), capped), nil
}

// toolGetFileMetadata gives the size and the dates of one file. The size tells
// the model whether read_file can show the whole file.
func toolGetFileMetadata(args map[string]interface{}) (string, error) {
	path, err := safePath(argString(args, "path"))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%q does not exist: use list_files to see which files there are", argString(args, "path"))
		}
		return "", err
	}
	kind := "file"
	if info.IsDir() {
		kind = "folder (use list_files to see inside it)"
	}
	rows := []string{
		"path: " + shownPath(path),
		"kind: " + kind,
		fmt.Sprintf("size: %d bytes (%s)", info.Size(), humanBytes(info.Size())),
		"modified: " + info.ModTime().Format("2006-01-02 15:04:05"),
	}
	if created, ok := fileCreated(info); ok {
		rows = append(rows, "created: "+created.Format("2006-01-02 15:04:05"))
	} else {
		rows = append(rows, "created: not reported by this system")
	}
	if !info.IsDir() && info.Size() > int64(maxAttachChars) {
		rows = append(rows, fmt.Sprintf("note: larger than the %d character limit of read_file, so read_file returns only the start of it", maxAttachChars))
	}
	return strings.Join(rows, "\n"), nil
}

const (
	maxGrepMatches   = 20      // matches the model sees: more would fill its context
	maxGrepFiles     = 2000    // files opened at most in one search
	maxGrepFileBytes = 1 << 20 // bytes read from one file (1 MB)
	maxGrepShown     = 200     // characters shown of one matching line
	maxBrowseRows    = 100     // folder rows shown at most
)

// toolGrepSearch finds one exact text in the text files under a folder. It
// returns file names with line numbers, at most maxGrepMatches of them, so a
// search in a big project cannot fill the model's context.
func toolGrepSearch(args map[string]interface{}) (string, error) {
	text, _ := argExactOK(args, "text", "query", "pattern", "word")
	if text == "" {
		return "", fmt.Errorf("no text given: send the exact text to find in the text field")
	}
	dir, err := safePath(argExact(args, "path"))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		// A file path is fine too: search just that file.
		hits, err := grepOneFile(dir, text, maxGrepMatches)
		if err != nil {
			return "", err
		}
		return grepAnswer(hits, 1, ""), nil
	}
	var hits []string
	scanned, hitFiles := 0, 0
	stopped := ""
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // an unreadable part must not stop the search
		}
		name := d.Name()
		if p != dir && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir // hidden folders are never searched
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0 {
			return nil // symlinks and special files are not read
		}
		if len(hits) >= maxGrepMatches {
			stopped = fmt.Sprintf("stopped at %d matches: search a smaller folder or use a longer text", maxGrepMatches)
			return filepath.SkipAll
		}
		if scanned >= maxGrepFiles {
			stopped = fmt.Sprintf("stopped after %d files: search a smaller folder", maxGrepFiles)
			return filepath.SkipAll
		}
		scanned++
		found, err := grepOneFile(p, text, maxGrepMatches-len(hits))
		if err != nil {
			return nil // an unreadable file is skipped, not reported
		}
		if len(found) > 0 {
			hitFiles++
		}
		hits = append(hits, found...)
		return nil
	})
	if err != nil {
		return "", err
	}
	return grepAnswer(hits, hitFiles, stopped), nil
}

// grepOneFile returns the matching lines of one file, as "file:line: text".
// limit is the room left in the answer, so a search over many files never
// builds more lines than it can show.
func grepOneFile(full, text string, limit int) ([]string, error) {
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxGrepFileBytes))
	if err != nil {
		return nil, err
	}
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, nil // binary files are not text
	}
	whole := string(data)
	if !strings.Contains(whole, text) {
		return nil, nil
	}
	if limit > maxGrepMatches {
		limit = maxGrepMatches
	}
	if limit < 1 {
		return nil, nil
	}
	out := make([]string, 0, limit)
	for i, line := range strings.Split(whole, "\n") {
		if !strings.Contains(line, text) {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d: %s", shownPath(full), i+1, shorten(strings.TrimSpace(line), maxGrepShown)))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// grepAnswer is the text the model reads: one line per match, or why there is
// none. files is how many files hold a match. A stopped search says so, so the
// model does not think the list is whole.
func grepAnswer(hits []string, files int, stopped string) string {
	if len(hits) == 0 {
		return "no text file holds that text"
	}
	rows := append([]string{}, hits...)
	if len(rows) > maxGrepMatches {
		rows = rows[:maxGrepMatches]
	}
	rows = append(rows, fmt.Sprintf("%d match(es) in %d file(s)", len(rows), files))
	if stopped != "" {
		rows = append(rows, stopped)
	}
	if len(hits) >= maxGrepMatches {
		rows = append(rows, fmt.Sprintf("only the first %d matches are shown: use a longer text or a smaller folder for more", maxGrepMatches))
	}
	return strings.Join(rows, "\n")
}

// toolBrowseDirs lists only the folders of a folder, up to two levels. It is
// how the model walks the tree before it writes: the start folder is the root,
// nothing above it is reachable, and symlinks are never followed.
func toolBrowseDirs(args map[string]interface{}) (string, error) {
	dir, err := safePath(argExact(args, "path"))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is a file, not a folder: browse_dirs lists folders, so give a folder path or use list_files", shownPath(dir))
	}
	depth := 1
	switch argExact(args, "depth") {
	case "", "1":
	case "2":
		depth = 2
	default:
		return "", fmt.Errorf("depth must be 1 or 2")
	}
	here := shownPath(dir)
	if here == "." {
		here = "the root folder"
	}
	var rows []string
	for _, name := range readDirNames(dir) {
		if len(rows) >= maxBrowseRows {
			break
		}
		rows = append(rows, name+"/")
		if depth == 2 {
			for _, sub := range readDirNames(filepath.Join(dir, name)) {
				if len(rows) >= maxBrowseRows {
					break
				}
				rows = append(rows, "  "+name+"/"+sub+"/")
			}
		}
	}
	if len(rows) == 0 {
		return "no folders inside " + here + ": use list_files to see the files there", nil
	}
	if len(rows) >= maxBrowseRows {
		rows[maxBrowseRows-1] = "… more folders are not shown: give one of the paths above"
	}
	rows = append(rows, "", "Folders in "+here+". Give one of these paths to browse_dirs or list_files to go inside.")
	return strings.Join(rows, "\n"), nil
}

// readDirNames returns the plain folder names inside dir: hidden folders and
// symlinks are left out, so the model cannot slide out of the start folder.
func readDirNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if !e.IsDir() {
			continue
		}
		names = append(names, name)
	}
	return names
}

// --- A small, safe calculator (no eval, no dependencies) ---

const (
	maxExprLen   = 500 // most characters in one calculator expression
	maxExprDepth = 64  // most levels of nesting (parentheses, functions, signs, powers)
)

type exprParser struct {
	s      string
	pos    int
	depth  int
	capped bool // caps decided once, at the start of the expression
}

// enter marks one more level of nesting. It fails past maxExprDepth, so a
// deeply nested expression cannot overflow the stack.
func (p *exprParser) enter() error {
	if p.capped && p.depth >= maxExprDepth {
		return fmt.Errorf("expression is nested too deep (max %d levels)", maxExprDepth)
	}
	p.depth++
	return nil
}

func (p *exprParser) leave() { p.depth-- }

// evalExpr evaluates + - * / % ^, parentheses, unary minus, pi, e and a few functions.
func evalExpr(s string) (float64, error) {
	capped := limitsOn() // one decision for the whole expression
	if capped && len(s) > maxExprLen {
		return 0, fmt.Errorf("expression is too long (max %d characters)", maxExprLen)
	}
	p := &exprParser{s: s, capped: capped}
	v, err := p.expr()
	if err != nil {
		return 0, err
	}
	if p.peek() != 0 {
		return 0, fmt.Errorf("unexpected %q at position %d", p.s[p.pos], p.pos+1)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("the result is not a finite number")
	}
	return v, nil
}

// peek returns the next byte that is not a space (0 at the end).
func (p *exprParser) peek() byte {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
	if p.pos < len(p.s) {
		return p.s[p.pos]
	}
	return 0
}

func (p *exprParser) expr() (float64, error) {
	left, err := p.term()
	if err != nil {
		return 0, err
	}
	for {
		op := p.peek()
		if op != '+' && op != '-' {
			return left, nil
		}
		p.pos++
		right, err := p.term()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
}

func (p *exprParser) term() (float64, error) {
	left, err := p.unary()
	if err != nil {
		return 0, err
	}
	for {
		op := p.peek()
		if op != '*' && op != '/' && op != '%' {
			return left, nil
		}
		p.pos++
		right, err := p.unary()
		if err != nil {
			return 0, err
		}
		switch op {
		case '*':
			left *= right
		case '/':
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left /= right
		case '%':
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left = math.Mod(left, right)
		}
	}
}

func (p *exprParser) unary() (float64, error) {
	switch p.peek() {
	case '-', '+':
		op := p.peek()
		p.pos++
		if err := p.enter(); err != nil {
			return 0, err
		}
		v, err := p.unary()
		p.leave()
		if op == '-' {
			return -v, err
		}
		return v, err
	}
	return p.power()
}

// power is right-associative (2^3^2 = 2^9) and binds tighter than unary minus (-2^2 = -4).
func (p *exprParser) power() (float64, error) {
	base, err := p.primary()
	if err != nil {
		return 0, err
	}
	if p.peek() == '^' {
		p.pos++
		if err := p.enter(); err != nil {
			return 0, err
		}
		exp, err := p.unary()
		p.leave()
		if err != nil {
			return 0, err
		}
		return math.Pow(base, exp), nil
	}
	return base, nil
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }

func (p *exprParser) primary() (float64, error) {
	c := p.peek()
	switch {
	case c == 0:
		return 0, fmt.Errorf("the expression ends too early")

	case c == '(':
		p.pos++
		if err := p.enter(); err != nil {
			return 0, err
		}
		v, err := p.expr()
		p.leave()
		if err != nil {
			return 0, err
		}
		if p.peek() != ')' {
			return 0, fmt.Errorf("missing closing parenthesis")
		}
		p.pos++
		return v, nil

	case isDigit(c) || c == '.':
		start := p.pos
		for p.pos < len(p.s) && (isDigit(p.s[p.pos]) || p.s[p.pos] == '.') {
			p.pos++
		}
		v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
		if err != nil {
			return 0, fmt.Errorf("bad number %q", p.s[start:p.pos])
		}
		return v, nil

	case isLetter(c):
		start := p.pos
		for p.pos < len(p.s) && isLetter(p.s[p.pos]) {
			p.pos++
		}
		name := strings.ToLower(p.s[start:p.pos])
		switch name {
		case "pi":
			return math.Pi, nil
		case "e":
			return math.E, nil
		}
		if p.peek() != '(' {
			return 0, fmt.Errorf("unknown name %q", name)
		}
		p.pos++
		if err := p.enter(); err != nil {
			return 0, err
		}
		arg, err := p.expr()
		p.leave()
		if err != nil {
			return 0, err
		}
		if p.peek() != ')' {
			return 0, fmt.Errorf("missing closing parenthesis")
		}
		p.pos++
		switch name {
		case "sqrt":
			if arg < 0 {
				return 0, fmt.Errorf("sqrt of a negative number")
			}
			return math.Sqrt(arg), nil
		case "abs":
			return math.Abs(arg), nil
		case "round":
			return math.Round(arg), nil
		case "floor":
			return math.Floor(arg), nil
		case "ceil":
			return math.Ceil(arg), nil
		}
		return 0, fmt.Errorf("unknown function %q", name)
	}
	return 0, fmt.Errorf("unexpected %q at position %d", c, p.pos+1)
}
