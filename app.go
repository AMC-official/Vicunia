package main

import (
	"charm.land/glamour/v2"
	"context"
	"encoding/json"
	"fmt"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type model struct {
	state          state
	models         []string
	cursor         int
	messages       []ChatMessage
	selectedMsg    int
	focusMode      string
	statusMsg      string
	statusIsError  bool
	systemPrompt   string
	config         Config
	viewport       viewport.Model
	textarea       textarea.Model
	promptInput    textarea.Model
	settingInputs  [5]textarea.Model // temperature, top p, top k, context tokens, idle timeout
	llamaInputs    [5]textarea.Model // llama.cpp: folder, server, port, ctx, GPU layers
	hfTokenInput   textinput.Model   // new Hugging Face token (masked, blank = keep)
	hfTokenClear   bool              // Ctrl+X on the token field: clear the saved token
	settingFocus   int               // 0 = system prompt, 1-4 = inputs, 5 = instant unload, 6 = idle timeout, 7-11 = llama.cpp, 12 = HF token
	settingsScroll int               // first field line shown when the settings body overflows
	// instantUnloadDraft is the setting shown on the Settings screen: nil
	// means automatic. It becomes config.InstantUnload on save.
	instantUnloadDraft *bool
	// unloadAfterReply holds a model that must be unloaded once the reply
	// that is streaming right now has finished.
	unloadAfterReply string
	fileInput        textarea.Model
	hostInput        textarea.Model
	attachments      []Attachment
	attachCursor     int
	swapIndex        int
	host             string

	// Capability flags
	supportsVision   bool
	supportsThinking bool
	supportsTools    bool
	useThinking      bool
	useTools         bool
	modelMaxCtx      int // context tokens the current model supports (0 = unknown)
	showThinking     bool

	// Glamour renderer
	renderer *glamour.TermRenderer

	ollamaCmd            *exec.Cmd
	vulkanAtStart        bool // Vulkan preference used when this run started Ollama
	ollamaMissing        bool
	errText              string
	err                  error
	streamChan           chan OllamaGenerateRes
	cancelStream         context.CancelFunc
	isThinking           bool
	genStart             time.Time  // when the current reply was requested
	gotOutput            bool       // true once the model has sent any text
	pendingCalls         []ToolCall // tools the model asked for during the current reply
	toolRounds           int        // tool rounds used by the current answer
	autoScroll           bool
	isSwitchingModel     bool
	searchMode           bool   // typing a find term in the chat history?
	searchTerm           string // the last find term
	searchInput          textinput.Model
	alpaca               AlpacaModel       // the built-in text editor, when it is open
	alpacaIndex          int               // attachment the editor works on (-1 = closed)
	searchHits           []int             // messages that hold the term
	searchPos            int               // which hit is marked (-1 = none)
	missedNew            bool              // text arrived while the user reads older messages
	selectMsgIndex       int               // the message the text view shows
	selectVP             viewport.Model    // scroll area of the text view
	selectText           string            // the text the view shows, whole
	deleteTarget         string            // model waiting for a y/n delete confirmation
	selectAfterFetch     string            // highlight this model after the next model-list refresh
	pullInputs           [2]textarea.Model // model name, parameters/tag
	pullFocus            int
	pullStep             pullPhase
	pullModel            string // name:tag being pulled
	pullSize             int64  // total download size from the library check
	pullFree             int64  // free disk space from the space check
	pullFreeErr          string // why the free-space check failed ("" if it worked)
	pullMemFree          int64  // free RAM or GPU memory, for the fit warning (0 = unknown)
	pullTotal            int64
	pullDone             int64
	pullStatus           string
	pullErr              string
	pullStart            time.Time
	pullChan             chan pullEvent
	pullCancel           context.CancelFunc
	pullSuccess          bool
	expInput             textinput.Model // search box of the library explorer
	expTyping            bool            // typing in the explorer search box?
	exitState            state           // screen to go back to when the quit is cancelled
	exitConsole          bool            // the console was open when the quit was asked
	expDesc              bool            // showing the full description of the marked model?
	expDescName          string          // model whose description the d screen shows
	expDescText          string          // that description, whole
	expDescVP            viewport.Model  // scroll area of the full description screen
	expPhase             explorerPhase
	expModels            []explorerModel
	expCursor            int
	expQuery             string // last search text, "" = popular list
	expErr               string
	expDetailName        string
	expDetail            *explorerDetail
	expTagCursor         int
	expSelRef            string                // name:tag picked in the explorer
	expSize              int64                 // exact download size from the registry check
	expFree              int64                 // free disk space, checked before the download
	expFreeErr           string                // why the free-space check failed ("" if it worked)
	expMemFree           int64                 // free RAM or GPU memory, for the fit warning (0 = unknown)
	backend              string                // backendOllama, backendLlamaCpp, backendOpenRouter or backendOpenAI
	ollamaVersion        string                // detected Ollama server version (ollama backend only)
	ollamaVersionErr     error                 // last version detection error
	cloudInfo            map[string]cloudModel // what we know about the models in the cloud list
	filter               string                // text the model list is filtered by
	filterMode           bool                  // typing the filter right now?
	filterInput          textinput.Model
	keyInputs            [3]textinput.Model // OpenRouter key, OpenAI key (masked), OpenAI base URL
	resume               *savedSession      // last chat the app saved, offered at start-up
	sessionAsked         bool               // the resume question was shown this run
	keyFocus             int
	listError            string // why the model list is empty, if loading it failed
	dirty                bool   // streamed text waits for the next render tick
	snappedMsg           int    // the selected message we last scrolled into view
	console              bool   // the console overlay is open
	consoleVP            viewport.Model
	consoleIn            textinput.Model
	consoleLines         []string
	consoleStyled        []string // the coloured form of consoleLines, kept up to date
	consoleHist          []string
	consoleHistPos       int
	downloadSourceCursor int       // marked source on the Ctrl+E chooser
	hf                   hfSession // Hugging Face download screen
	konami               int       // progress of a key sequence on the settings screen
	usagePrompt          int       // token counts reported by the servers, this run
	usageCompletion      int
	usageReplies         int
	lastUsage            UsageInfo
	ccChan               chan OllamaGenerateRes // a one-off :chat prompt from the console
	ccCancel             context.CancelFunc
	ccPrompt             string
	ccText               string
	ccThinking           string
	ccStart              time.Time
	ccFirst              time.Time
	ccUsage              *UsageInfo
	ccTokens             []string        // the streamed chunks of the :chat reply, one per token (tokenize.go)
	plainTokens          bool            // :colors off: no yellow/green token colours
	seenImages           []imageRef      // where the pictures sent in this run came from (imageview_ui.go)
	showShortcuts        bool            // the Ctrl+H shortcut cheatsheet is open over the chat
	shortcutsScroll      int             // first cheatsheet line shown (0 = top)
	showStats            bool            // CPU / RAM / GPU percentages in the header (Alt+H)
	compactHinted        bool            // the ":compact" hint was already shown in this chat
	budgetWarned         bool            // the cost note was already shown in this run
	approveCalls         []ToolCall      // the tool calls that wait for the user
	approveChanges       []pendingChange // one row per file the model wants to change
	approveCursor        int             // the marked row of the file list
	approveDiff          bool            // one file's change is open, not the list
	approveScroll        int             // first change line shown under a diff
	statsGen             int             // identifies the running stats ticker
	haveStats            bool
	stats                SystemStats
	cpuPrev              cpuTimes
	historyFiles         []string
	historyCursor        int
	historyFilter        string          // text that filters the history list ("" = all files)
	historyFilterIn      textinput.Model // the history filter box
	historyTyping        bool            // typing in the history filter right now?
	historyRename        bool            // renaming the marked chat right now?
	historyConfirm       bool            // delete the marked chat? waiting for y/n
	historyRenameIn      textinput.Model // the rename box (holds the file name without .json)
	historyFind          bool            // searching inside the saved chats right now?
	historyFindIn        textinput.Model // the search box for the text of the chats
	historyHits          []historyHit    // the chats the last search found
	snippetCursor        int             // marked snippet in the snippet list
	snippetTyping        bool            // typing a new snippet right now?
	snippetConfirm       bool            // delete the marked snippet? waiting for y/n
	snippetIn            textinput.Model // the snippet text box
	lastSnippet          string          // the snippet deleted last, put back with u
	width                int
	height               int

	// Optimization fields
	liveBuilder         *strings.Builder
	liveThinkingBuilder *strings.Builder
	renderedCache       []string
	cacheWidth          int
	cacheSelected       int
	cacheFocusMode      string
	cacheShowThinking   bool
	cacheSigs           []renderSig // what each cached message looked like
	cacheVPHeight       int         // viewport height when the content was set
	rendererWidth       int         // terminal width the markdown renderer was built for
}

// --- Config Helpers ---
func getConfigPath() string {
	configDir, _ := os.UserConfigDir()
	return filepath.Join(configDir, "ollama-tui", "config.json")
}

func loadConfig() Config {
	var cfg Config
	data, err := os.ReadFile(getConfigPath())
	if err == nil {
		json.Unmarshal(data, &cfg)
	}
	return cfg
}

func saveConfig(cfg Config) {
	path := getConfigPath()
	os.MkdirAll(filepath.Dir(path), 0700)
	data, _ := json.MarshalIndent(cfg, "", "  ")
	// The file can hold API keys, so only you may read it.
	os.WriteFile(path, data, 0600)
	os.Chmod(path, 0600)
}

// rememberModel saves the model picked for the backend in use, so the model
// screen marks it again the next time the app starts. It writes nothing when
// the saved name is already this one.
func (m *model) rememberModel(name string) {
	if name == "" {
		return
	}
	if m.config.LastModel == nil {
		m.config.LastModel = make(map[string]string)
	}
	if m.config.LastModel[m.backend] == name {
		return
	}
	m.config.LastModel[m.backend] = name
	saveConfig(m.config)
}

// markSavedModel moves the selection to the model saved for the backend in
// use. A model that is gone from the list leaves the selection where it is.
func (m *model) markSavedModel() {
	name := m.config.LastModel[m.backend]
	if name == "" {
		return
	}
	for i, candidate := range m.models {
		if candidate == name {
			m.cursor = i
			return
		}
	}
}

// --- Misc Helpers ---

// dataDir is the folder for everything Ollama-TUI saves. One place decides it,
// for saving and for loading, and it also works where $HOME is not set
// (Windows).
func dataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	return filepath.Join(home, ".local", "share", "ollama-tui")
}

// historyDir holds the saved chats, consoleLogDir the saved console logs.
func historyDir() string    { return filepath.Join(dataDir(), "chats") }
func consoleLogDir() string { return filepath.Join(dataDir(), "console") }

// migrateLegacyChats moves chats saved by older versions (straight in the data
// folder) into the chats folder.
func migrateLegacyChats() {
	old, _ := filepath.Glob(filepath.Join(dataDir(), "chat_*.json"))
	if len(old) == 0 {
		return
	}
	if err := os.MkdirAll(historyDir(), 0755); err != nil {
		return
	}
	for _, f := range old {
		os.Rename(f, filepath.Join(historyDir(), filepath.Base(f)))
	}
}

func normalizeHost(h string) string {
	h = strings.TrimRight(strings.TrimSpace(h), "/")
	if h != "" && !strings.Contains(h, "://") {
		h = "http://" + h
	}
	return h
}

// stopOllama shuts down the server we started. It asks politely first, so
// Ollama can also stop its llama-server runner processes; only a server that
// does not exit in time is force-killed.
func stopOllama(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		// e.g. Windows can't send an interrupt: fall back to a hard kill.
		cmd.Process.Kill()
		return
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
	}
}
func ollamaReachable(host string) bool {
	c := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := c.Get(host + "/api/tags")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// --- Custom Messages ---
type modelsFetchedMsg struct{ models []string }
type errMsg struct{ err error }

func (e errMsg) Error() string { return e.err.Error() }

type clearStatusMsg struct{}
type historyFilesMsg struct{ files []string }
type ollamaMissingMsg struct{}
type noModelsMsg struct{}
type fileAttachedMsg struct{ attachment Attachment }
type fileErrorMsg struct{ err string }
type modelCapabilitiesMsg struct {
	model    string // which model these capabilities belong to
	vision   bool
	thinking bool
	tools    bool
	maxCtx   int // 0 = unknown
}
type streamChunkMsg struct {
	ch        chan OllamaGenerateRes // which stream this chunk belongs to
	Response  string
	Thinking  string
	Error     string
	ToolCalls []ToolCall
	Usage     *UsageInfo
}
type streamDoneMsg struct{ ch chan OllamaGenerateRes }

// tickMsg arrives once a second while a reply is being generated.
type tickMsg struct{ ch chan OllamaGenerateRes }

// pullEvent is one progress update from a model download.
type pullEvent struct {
	Status    string
	Completed int64
	Total     int64
	Err       string
}
type pullProgressMsg struct {
	ch chan pullEvent
	ev pullEvent
}
type pullDoneMsg struct{ ch chan pullEvent }

// pullCheckedMsg is the answer of the library check done before a download.
type pullCheckedMsg struct {
	ref      string
	size     int64
	notFound bool
	err      error
}
type deleteDoneMsg struct {
	name string
	err  error
}

// Init is the missing piece that satisfies the tea.Model interface
func (m model) Init() tea.Cmd {
	if m.isCloud() {
		return fetchCloudModels(m.backend, m.apiKey(), m.cloudBaseURL())
	}
	if m.ollamaMissing {
		return func() tea.Msg { return ollamaMissingMsg{} }
	}
	if m.isLlamaCpp() {
		return fetchLlamaCppModels(m.config)
	}
	return fetchModels(m.host)
}

// fetchModels is a dynamic command to fetch models from a specific host
func fetchModels(host string) tea.Cmd {
	return func() tea.Msg {
		resp, err := apiClient.Get(host + "/api/tags")
		if err != nil {
			return errMsg{fmt.Errorf("failed to connect to %s: %v", host, err)}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return errMsg{fmt.Errorf("%s answered with %s", host, resp.Status)}
		}
		var tags OllamaTags
		if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
			return errMsg{fmt.Errorf("unexpected response from %s: %v", host, err)}
		}
		if len(tags.Models) == 0 {
			return noModelsMsg{}
		}
		var modelNames []string
		for _, m := range tags.Models {
			modelNames = append(modelNames, m.Name)
		}
		return modelsFetchedMsg{models: modelNames}
	}
}
