package main

import (
	"encoding/json"
	"github.com/charmbracelet/lipgloss"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// --- Constants & shared helpers ---
const (
	defaultHost         = "http://localhost:11434"
	contextWindowTokens = 4096 // Ollama's default num_ctx; only used for the context meter
	maxAttachChars      = 20000
	maxAttachBytes      = maxAttachChars * 4 // most bytes read for one text attachment (4 per char covers UTF-8)
	maxXMLBytes         = 4 * 1024 * 1024    // most bytes read from one file inside a DOCX/ODT zip (tags take room too)
	maxImageBytes       = 10 * 1024 * 1024   // most bytes read for one attached image
	maxToolRounds       = 5                  // how many rounds of tool calls one answer may take
)

// limitsDisabled is the :limits off toggle. The caps above are on by default;
// :limits off (console) turns them off for this run only, :limits on brings
// them back. It is a package-level flag so every read path sees the same
// value, also from background commands.
var limitsDisabled atomic.Bool

// limitsOn reports whether the size caps are on right now.
// Every operation takes this value once, at its start, and uses it for all
// of its reads and checks. So a flip of :limits in the middle of an
// operation cannot mix capped and uncapped reads.
func limitsOn() bool { return !limitsDisabled.Load() }

// limitedReader caps a read at n bytes when capped is true.
func limitedReader(r io.Reader, n int64, capped bool) io.Reader {
	if capped {
		return io.LimitReader(r, n)
	}
	return r
}

// apiClient is for the short, non-streaming calls (tags / show) so a dead host
// can't hang the UI forever. Streaming chat builds its own request.
var apiClient = &http.Client{Timeout: 15 * time.Second}

// File extensions that are read as plain text (and can be edited in Alpaca).
var textExts = map[string]bool{
	".txt": true, ".md": true, ".go": true, ".c": true, ".h": true, ".py": true,
	".js": true, ".json": true, ".sh": true, ".yaml": true, ".yml": true,
	".rs": true, ".toml": true, ".ini": true, ".conf": true,
}

// --- Ollama API Structs ---
type OllamaModel struct {
	Name string `json:"name"`
}
type OllamaTags struct {
	Models []OllamaModel `json:"models"`
}

// OllamaChatMsg is one message for /api/chat, which takes the whole
// conversation (unlike /api/generate, which only saw the latest prompt).
type OllamaChatMsg struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	Images     []string   `json:"images,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"` // set on an assistant message that asks for tools
	ToolName   string     `json:"tool_name,omitempty"`  // set on a "tool" message: which tool answered
	ToolCallID string     `json:"tool_call_id,omitempty"`
}
type OllamaChatReq struct {
	Model     string                 `json:"model"`
	Messages  []OllamaChatMsg        `json:"messages"`
	Stream    bool                   `json:"stream"`
	Think     *bool                  `json:"think,omitempty"`
	KeepAlive string                 `json:"keep_alive,omitempty"`
	Options   map[string]interface{} `json:"options,omitempty"`
	Tools     []ToolDef              `json:"tools,omitempty"`
}

// One streamed line of an /api/chat response.
type OllamaChatRes struct {
	Message struct {
		Content   string     `json:"content"`
		Thinking  string     `json:"thinking,omitempty"`
		ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	} `json:"message"`
	Error           string `json:"error,omitempty"`
	Done            bool   `json:"done"`
	PromptEvalCount int    `json:"prompt_eval_count,omitempty"`
	EvalCount       int    `json:"eval_count,omitempty"`
	EvalDuration    int64  `json:"eval_duration,omitempty"` // nanoseconds
}

// What the streaming goroutine hands over to the UI.
// UsageInfo is what a server reports about the tokens of one reply.
type UsageInfo struct {
	Prompt       int
	Completion   int
	TokensPerSec float64
}

type OllamaGenerateRes struct {
	Response  string
	Thinking  string
	Error     string
	ToolCalls []ToolCall
	Usage     *UsageInfo
}

// --- Tool calling ---

// ToolCall is the model asking us to run one of the tools.
type ToolCallFunction struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// UnmarshalJSON reads a tool call the way models really send it. Most send
// {"name":"calculate","arguments":{"expression":"1+1"}}, but some send the
// arguments as a JSON string, and older Ollama builds call the object
// "parameters". All of those shapes are accepted, so a model that uses one of
// them still calls its tool instead of failing.
func (f *ToolCallFunction) UnmarshalJSON(b []byte) error {
	var raw struct {
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
		Parameters json.RawMessage `json:"parameters"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	f.Name = raw.Name
	args := raw.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = raw.Parameters
	}
	f.Arguments = toolArgs(args)
	return nil
}

// toolArgs turns the arguments field into a map. It accepts an object, a JSON
// string that holds an object, or nothing.
func toolArgs(raw json.RawMessage) map[string]interface{} {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var obj map[string]interface{}
	if json.Unmarshal(raw, &obj) == nil {
		return obj
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && json.Unmarshal([]byte(s), &obj) == nil {
		return obj
	}
	return nil
}

type ToolCall struct {
	ID       string           `json:"id,omitempty"` // set by cloud providers; needed to match results to calls
	Function ToolCallFunction `json:"function"`
}

// ToolDef describes one tool to the model (name, what it does, its parameters).
type ToolDefFunction struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}
type ToolDef struct {
	Type     string          `json:"type"`
	Function ToolDefFunction `json:"function"`
}
type OllamaShowRes struct {
	Capabilities []string               `json:"capabilities"`
	ModelInfo    map[string]interface{} `json:"model_info"`
}

// --- Config & App Models ---
type Config struct {
	SystemPrompt  string   `json:"system_prompt"`
	Temperature   *float64 `json:"temperature,omitempty"` // nil = model default
	TopP          *float64 `json:"top_p,omitempty"`
	TopK          *int     `json:"top_k,omitempty"`
	NumCtx        int      `json:"num_ctx,omitempty"`        // 0 = Ollama default
	Backend       string   `json:"backend,omitempty"`        // "ollama" (default), "openrouter" or "openai"
	OpenRouterKey string   `json:"openrouter_key,omitempty"` // plain text; the config file is only readable by you
	OpenAIKey     string   `json:"openai_key,omitempty"`
	// OpenAIBaseURL points the OpenAI backend at another OpenAI-compatible
	// server (LM Studio, llama-server, vLLM). Empty = api.openai.com.
	OpenAIBaseURL string `json:"openai_base_url,omitempty"`
	// ModelPrefs holds the thinking and tools switches the user picked for
	// one model, so they come back the same way, and only for that model.
	ModelPrefs map[string]ModelPref `json:"model_prefs,omitempty"`
	// Snippets are saved prompts the user inserts with Ctrl+U. They are
	// not sent automatically; the user edits and sends them as usual.
	Snippets []string `json:"snippets,omitempty"`
	// LastModel is the model picked for each backend (the key is the
	// backend name), so the model screen marks it again next time.
	LastModel map[string]string `json:"last_model,omitempty"`
	// PriceInPerM and PriceOutPerM are what the user pays for a million
	// tokens (dollars), so the app can show what a run costs. 0 = unknown.
	PriceInPerM  float64 `json:"price_in_per_m,omitempty"`
	PriceOutPerM float64 `json:"price_out_per_m,omitempty"`
	// BudgetUSD is the point where a run gets one note about the cost.
	BudgetUSD float64 `json:"budget_usd,omitempty"`
	// AllowWrites turns on the experimental write_file and edit_file tools
	// (:writes on). Each change still waits for a y/n answer.
	AllowWrites bool `json:"allow_writes,omitempty"`
	// Vulkan is the optional Vulkan preference for a local Ollama server.
	// Off by default. The server reads OLLAMA_VULKAN only when it starts.
	Vulkan bool `json:"vulkan,omitempty"`
	// InstantUnload is the user's own choice for unloading the previous
	// model when another one is picked. nil means "no choice made": the
	// automatic default applies (see unload.go).
	InstantUnload *bool `json:"instant_unload,omitempty"`
	// ModelIdleTimeoutMinutes is how long Ollama keeps a model loaded after
	// its last request. 0 means the default of 5 minutes.
	ModelIdleTimeoutMinutes int `json:"model_idle_timeout_minutes,omitempty"`
	// llama.cpp backend settings. They are empty/0 until the user sets them.
	LlamaCppModelsDir  string `json:"llamacpp_models_dir,omitempty"`
	LlamaCppServerPath string `json:"llamacpp_server_path,omitempty"`
	LlamaCppPort       int    `json:"llamacpp_port,omitempty"`
	LlamaCppCtx        int    `json:"llamacpp_ctx,omitempty"` // 0 = server default
	LlamaCppGPULayers  int    `json:"llamacpp_gpu_layers,omitempty"`
	// KeepDownloadedGGUF keeps the source GGUF after a verified Ollama import.
	KeepDownloadedGGUF bool `json:"keep_downloaded_gguf,omitempty"`
}

// ModelPref is the saved thinking/tools choice for one model.
type ModelPref struct {
	Thinking bool `json:"thinking,omitempty"`
	Tools    bool `json:"tools,omitempty"`
}

type ChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	Thinking   string     `json:"thinking,omitempty"`
	Context    string     `json:"context,omitempty"`    // text of files attached to this user message
	Elapsed    string     `json:"elapsed,omitempty"`    // how long an AI reply took (shown under it)
	Usage      string     `json:"usage,omitempty"`      // tokens of this reply, as reported by the server (shown under it)
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"` // tools the AI asked for in this message
	ToolName   string     `json:"tool_name,omitempty"`  // for "Tool" messages: which tool produced the result
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Images     []string   `json:"images,omitempty"` // base64 images attached to a "You" message
}

type Attachment struct {
	Name    string
	Path    string
	Text    string
	IsImage bool
	Base64  string
}

type state int

const (
	stateLoading state = iota
	stateSelectModel
	stateHostInput
	stateChat
	stateHistory
	stateSettings
	stateFileAttach
	stateAttachmentList
	stateModelPull
	stateExplorer
	stateAPIKeys
	stateError
	stateExiting
	stateResume         // "continue the chat saved by the last run?"
	stateSelectText     // one message, full screen, in plain text, for copying part of it
	stateSnippets       // saved prompts: insert one into the input box, or manage the list
	stateApproveWrite   // the model asked to change files: y/n before it happens
	stateAlpaca         // the built-in text editor is open
	stateDownloadSource // Ctrl+E: pick Ollama Library or Hugging Face
	stateHF             // Hugging Face download screen
)

// The steps of the "pull a model" screen.
type pullPhase int

const (
	pullInput         pullPhase = iota // typing the model name and tag
	pullChecking                       // asking the Ollama library whether it exists
	pullCheckingSpace                  // asking the disk how much room is free
	pullConfirm                        // found, enough space: waiting for y/n
	pullBlocked                        // not enough space: download is refused
	pullDownloading                    // downloading, showing the progress bar
)

// --- UI Styles ---
var (
	colorPurple = lipgloss.Color("135")
	colorCyan   = lipgloss.Color("81")
	colorGray   = lipgloss.Color("240")
	colorGreen  = lipgloss.Color("42")
	colorRed    = lipgloss.Color("196")
	colorYellow = lipgloss.Color("220")

	userLabelStyle = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	aiLabelStyle   = lipgloss.NewStyle().Foreground(colorPurple).Bold(true)

	headerStyle   = lipgloss.NewStyle().Foreground(colorGray).Border(lipgloss.NormalBorder(), false, false, true, false).Padding(0, 1)
	textareaStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorGray).Padding(0, 2)
	statusStyle   = lipgloss.NewStyle().Foreground(colorGray).Padding(0, 1)

	// Styles used while drawing the chat. They are made once, so a frame
	// does not build a new style for every message it draws.
	grayItalicStyle        = lipgloss.NewStyle().Foreground(colorGray).Italic(true)
	listCursorStyle        = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	barUserStyle           = lipgloss.NewStyle().Foreground(colorCyan)
	barAIStyle             = lipgloss.NewStyle().Foreground(colorPurple)
	barNoteStyle           = lipgloss.NewStyle().Foreground(colorGray)
	barEmptyStyle          = lipgloss.NewStyle().Foreground(colorGray)
	grayStyle              = lipgloss.NewStyle().Foreground(colorGray)
	redStyle               = lipgloss.NewStyle().Foreground(colorRed)
	greenStyle             = lipgloss.NewStyle().Foreground(colorGreen)
	selectedUserLabelStyle = lipgloss.NewStyle().Background(colorCyan).Foreground(lipgloss.Color("0")).Bold(true)
	selectedAILabelStyle   = lipgloss.NewStyle().Background(colorPurple).Foreground(lipgloss.Color("0")).Bold(true)
	selectedNoteLabelStyle = lipgloss.NewStyle().Background(colorGray).Foreground(lipgloss.Color("0")).Bold(true)
	// Find highlights in the chat: every match is yellow, the matches in
	// the message the count points at are yellow on black and bold.
	findHitStyle     = lipgloss.NewStyle().Foreground(colorYellow).Bold(true)
	findCurrentStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(colorYellow).Bold(true)
)
