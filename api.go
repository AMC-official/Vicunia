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
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// apiServer holds the headless state for --api mode. It keeps one model in
// memory and serialises the requests that touch it.
type apiServer struct {
	mu sync.Mutex

	m model

	cancel        context.CancelFunc
	withToolsNext bool

	// Pending file changes that wait for /approve.
	pendingCalls   []ToolCall
	pendingChanges []pendingChange

	// Buffered channel: /approve sends one decision here.
	approveCh chan apiApproveReq

	busy    bool
	busyGen int // which generation owns busy
	genID   int // changes when the history is replaced (/new, /session/load)
}

type apiApproveReq struct {
	accept bool
	paths  []string
}

type apiEvent struct {
	Type      string           `json:"type"`
	Text      string           `json:"text,omitempty"`
	Message   string           `json:"message,omitempty"`
	In        int              `json:"in,omitempty"`
	Out       int              `json:"out,omitempty"`
	TokS      float64          `json:"tok_s,omitempty"`
	ElapsedMs int64            `json:"elapsed_ms,omitempty"`
	Files     []apiPendingFile `json:"files,omitempty"`
}

type apiPendingFile struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Valid  bool   `json:"valid"`
}

// runAPI starts the headless server and blocks until a signal arrives.
func runAPI(cfg Config, host, backend, modelFlag string, port int, ollamaCmd *exec.Cmd) int {
	m := model{backend: backend, host: host, systemPrompt: cfg.SystemPrompt, config: cfg}
	writesEnabled.Store(cfg.AllowWrites)

	// Load the model list the way the TUI does, so a --model name can be found.
	if m.isCloud() {
		if m.apiKey() == "" && !m.customOpenAI() {
			fmt.Fprintf(os.Stderr, "ollama-tui: no %s API key. Set %s or add one in the config.\n",
				backendLabel(backend), keyEnvName(backend))
			return 1
		}
		if msg, ok := fetchCloudModels(backend, m.apiKey(), m.cloudBaseURL())().(cloudModelsMsg); ok {
			m.models = make([]string, 0, len(msg.models))
			m.cloudInfo = make(map[string]cloudModel, len(msg.models))
			for _, cm := range msg.models {
				m.models = append(m.models, cm.ID)
				m.cloudInfo[cm.ID] = cm
			}
		}
	} else {
		if msg, ok := fetchModels(host)().(modelsFetchedMsg); ok {
			m.models = msg.models
		}
	}

	modelName := modelFlag
	if modelName == "" {
		modelName = cfg.LastModel[backend]
	}
	if modelName == "" && len(m.models) > 0 {
		modelName = m.models[0]
	}
	if modelName != "" {
		found := false
		for i, n := range m.models {
			if n == modelName {
				m.cursor = i
				found = true
				break
			}
		}
		if !found {
			m.models = append([]string{modelName}, m.models...)
			m.cursor = 0
		}
	}

	// Detect the Ollama server version (Ollama backend only).
	if !m.isCloud() {
		m.detectOllamaVersion()
	}

	// Capabilities for the chosen model.
	if m.isCloud() {
		m.applyCaps(m.cloudCaps(m.currentModelName()))
	} else if m.currentModelName() != "(none)" {
		if msg, ok := fetchCapabilities(host, m.currentModelName())().(modelCapabilitiesMsg); ok {
			m.applyCaps(msg)
		}
	}
	if m.currentModelName() != "(none)" {
		m.rememberModel(m.currentModelName())
	}

	srv := &apiServer{
		m:         m,
		approveCh: make(chan apiApproveReq, 1),
	}
	srv.withToolsNext = srv.m.useTools && srv.m.supportsTools

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	fmt.Printf("Ollama-TUI API listening on http://127.0.0.1:%d (experimental).\n", port)

	httpSrv := &http.Server{Addr: addr, Handler: srv.routes()}
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "ollama-tui: api server: %v\n", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx)
	return 0
}

func (a *apiServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", a.handleStatus)
	mux.HandleFunc("/chat", a.handleChat)
	mux.HandleFunc("/cancel", a.handleCancel)
	mux.HandleFunc("/config", a.handleConfig)
	mux.HandleFunc("/new", a.handleNew)
	mux.HandleFunc("/session", a.handleSession)
	mux.HandleFunc("/session/load", a.handleSessionLoad)
	mux.HandleFunc("/truncate", a.handleTruncate)
	mux.HandleFunc("/approve", a.handleApprove)
	return withVersionHeader(mux)
}

// keySet reports whether a cloud backend has a key, from the config file or
// the environment. The key itself is never sent over the API.
func (a *apiServer) keySet(backend string) bool {
	switch backend {
	case backendOpenRouter:
		return strings.TrimSpace(a.m.config.OpenRouterKey) != "" ||
			strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")) != ""
	case backendOpenAI:
		return strings.TrimSpace(a.m.config.OpenAIKey) != "" ||
			strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != ""
	}
	return false
}

// statusPayload is the state sent by GET /status and POST /config.
func (a *apiServer) statusPayload() map[string]interface{} {
	used, pct, _ := a.m.tokenMeter()
	temp := interface{}(nil)
	if a.m.config.Temperature != nil {
		temp = *a.m.config.Temperature
	}
	topP := interface{}(nil)
	if a.m.config.TopP != nil {
		topP = *a.m.config.TopP
	}
	topK := interface{}(nil)
	if a.m.config.TopK != nil {
		topK = *a.m.config.TopK
	}
	caps := []string{"completion"}
	if a.m.supportsThinking {
		caps = append(caps, "thinking")
	}
	if a.m.supportsTools {
		caps = append(caps, "tools")
	}
	if a.m.supportsVision {
		caps = append(caps, "vision")
	}
	return map[string]interface{}{
		"backend":                   a.m.backend,
		"model":                     a.m.currentModelName(),
		"thinking":                  a.m.useThinking,
		"tools":                     a.m.useTools,
		"writes":                    writeToolsOn(),
		"context_tokens":            used,
		"context_percent":           pct,
		"context_window":            a.m.effectiveCtx(),
		"context_limit":             a.m.effectiveCtx(),
		"version":                   Version,
		"ollama_version":            a.m.ollamaVersion,
		"server_version":            a.m.ollamaVersion,
		"detected_version":          a.m.ollamaVersion,
		"minimum_ollama_version":    minOllamaVersion,
		"minimum_supported_version": minOllamaVersion,
		"min_ollama_version":        minOllamaVersion,
		"ollama_compatibility":      ollamaCompatibilityStatus(a.m.ollamaVersion, minOllamaVersion, a.m.ollamaVersionErr),
		"compatibility":             ollamaCompatibilityStatus(a.m.ollamaVersion, minOllamaVersion, a.m.ollamaVersionErr),
		"compatibility_status":      ollamaCompatibilityStatus(a.m.ollamaVersion, minOllamaVersion, a.m.ollamaVersionErr),
		"compatible":                a.m.ollamaVersionErr == nil && (minOllamaVersion == "" || compareVersions(a.m.ollamaVersion, minOllamaVersion) >= 0),
		"ollama_version_error": func() string {
			if a.m.ollamaVersionErr == nil {
				return ""
			}
			return a.m.ollamaVersionErr.Error()
		}(),
		"version_error": func() string {
			if a.m.ollamaVersionErr == nil {
				return ""
			}
			return a.m.ollamaVersionErr.Error()
		}(),
		"version_detection_error": func() string {
			if a.m.ollamaVersionErr == nil {
				return ""
			}
			return a.m.ollamaVersionErr.Error()
		}(),
		"generating":         a.m.isThinking,
		"messages":           len(a.m.messages),
		"openrouter_key_set": a.keySet(backendOpenRouter),
		"openai_key_set":     a.keySet(backendOpenAI),
		"openai_base_url":    a.m.config.OpenAIBaseURL,
		"supports_thinking":  a.m.supportsThinking,
		"supports_tools":     a.m.supportsTools,
		"supports_vision":    a.m.supportsVision,
		"capabilities":       caps,
		"available_models":   a.m.models,
		"models":             map[string][]string{a.m.backend: a.m.models},
		"system":             a.m.config.SystemPrompt,
		"system_prompt":      a.m.config.SystemPrompt,
		"settings": map[string]interface{}{
			"system":                 a.m.config.SystemPrompt,
			"system_prompt":          a.m.config.SystemPrompt,
			"temperature":            temp,
			"top_p":                  topP,
			"top_k":                  topK,
			"context_tokens":         a.m.config.NumCtx,
			"num_ctx":                a.m.config.NumCtx,
			"context_window_setting": a.m.config.NumCtx,
		},
		"temperature": temp,
		"top_p":       topP,
		"top_k":       topK,
	}
}

func (a *apiServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	writeJSON(w, a.statusPayload())
}

func (a *apiServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	var raw map[string]json.RawMessage
	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		if err := json.Unmarshal(bodyBytes, &raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	var req struct {
		Model            *string  `json:"model"`
		Backend          *string  `json:"backend"`
		Thinking         *bool    `json:"thinking"`
		Tools            *bool    `json:"tools"`
		Writes           *bool    `json:"writes"`
		OpenRouterKey    *string  `json:"openrouter_key"`
		OpenAIKey        *string  `json:"openai_key"`
		OpenAIBaseURL    *string  `json:"openai_base_url"`
		System           *string  `json:"system"`
		SystemPrompt     *string  `json:"system_prompt"`
		Temperature      *float64 `json:"temperature"`
		Temp             *float64 `json:"temp"`
		TopP             *float64 `json:"top_p"`
		TopK             *int     `json:"top_k"`
		TopKAlt          *int     `json:"topk"`
		ContextTokens    *int     `json:"context_tokens"`
		ContextWindowSet *int     `json:"context_window_setting"`
		NumCtx           *int     `json:"num_ctx"`
		Ctx              *int     `json:"ctx"`
	}
	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		if err := json.Unmarshal(bodyBytes, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	present := func(key string) bool {
		_, ok := raw[key]
		return ok
	}
	isNull := func(key string) bool {
		v, ok := raw[key]
		if !ok {
			return false
		}
		return string(bytes.TrimSpace(v)) == "null"
	}

	results := map[string]map[string]interface{}{}
	applied := map[string]interface{}{}
	ignored := map[string]string{}
	rejected := map[string]string{}
	record := func(field, status string, value interface{}, reason string) {
		r := map[string]interface{}{"status": status}
		if value != nil {
			r["value"] = value
		}
		if reason != "" {
			r["reason"] = reason
		}
		results[field] = r
		switch status {
		case "applied":
			if value == nil {
				applied[field] = nil
			} else {
				applied[field] = value
			}
		case "ignored":
			ignored[field] = reason
		case "rejected":
			rejected[field] = reason
		}
	}

	a.mu.Lock()
	backendChanged := false
	keysChanged := false
	oldNumCtx := a.m.config.NumCtx

	// Backend.
	if present("backend") {
		if req.Backend == nil {
			// null -> keep as is (no reset defined for backend)
			record("backend", "ignored", nil, "null is not a valid backend; left unchanged")
		} else {
			b := strings.ToLower(strings.TrimSpace(*req.Backend))
			if b == backendOllama || b == backendOpenRouter || b == backendOpenAI {
				a.m.backend = b
				backendChanged = true
				record("backend", "applied", b, "")
			} else {
				record("backend", "rejected", nil, "backend must be ollama, openrouter or openai")
			}
		}
	}

	// API keys: empty string clears. Never echoed.
	if present("openrouter_key") {
		if isNull("openrouter_key") {
			if a.m.config.OpenRouterKey != "" {
				a.m.config.OpenRouterKey = ""
				keysChanged = true
			}
			record("openrouter_key", "applied", nil, "")
		} else if req.OpenRouterKey != nil {
			k := strings.TrimSpace(*req.OpenRouterKey)
			if k != a.m.config.OpenRouterKey {
				a.m.config.OpenRouterKey = k
				keysChanged = true
			}
			record("openrouter_key", "applied", nil, "")
		} else {
			record("openrouter_key", "rejected", nil, "invalid value")
		}
	}
	if present("openai_key") {
		if isNull("openai_key") {
			if a.m.config.OpenAIKey != "" {
				a.m.config.OpenAIKey = ""
				keysChanged = true
			}
			record("openai_key", "applied", nil, "")
		} else if req.OpenAIKey != nil {
			k := strings.TrimSpace(*req.OpenAIKey)
			if k != a.m.config.OpenAIKey {
				a.m.config.OpenAIKey = k
				keysChanged = true
			}
			record("openai_key", "applied", nil, "")
		} else {
			record("openai_key", "rejected", nil, "invalid value")
		}
	}
	if present("openai_base_url") {
		if isNull("openai_base_url") {
			if a.m.config.OpenAIBaseURL != "" {
				a.m.config.OpenAIBaseURL = ""
				keysChanged = true
			}
			record("openai_base_url", "applied", "", "")
		} else if req.OpenAIBaseURL != nil {
			u := strings.TrimSpace(*req.OpenAIBaseURL)
			if u != "" && !validBaseURL(u) {
				record("openai_base_url", "rejected", nil, "base URL needs a host, like http://localhost:1234/v1")
			} else {
				nu := normalizeBaseURL(u)
				if nu != a.m.config.OpenAIBaseURL {
					a.m.config.OpenAIBaseURL = nu
					keysChanged = true
				}
				record("openai_base_url", "applied", nu, "")
			}
		} else {
			record("openai_base_url", "rejected", nil, "invalid value")
		}
	}

	// Refresh Ollama version when the backend changes.
	if backendChanged {
		if a.m.backend == backendOllama {
			a.m.detectOllamaVersion()
		} else {
			a.m.ollamaVersion = ""
			a.m.ollamaVersionErr = nil
		}
	}

	// Refresh model list for new backend / key / base URL changes.
	if backendChanged || (keysChanged && a.m.isCloud()) {
		if a.m.isCloud() {
			if msg, ok := fetchCloudModels(a.m.backend, a.m.apiKey(), a.m.cloudBaseURL())().(cloudModelsMsg); ok {
				a.m.models = a.m.models[:0]
				a.m.cloudInfo = make(map[string]cloudModel, len(msg.models))
				for _, cm := range msg.models {
					a.m.models = append(a.m.models, cm.ID)
					a.m.cloudInfo[cm.ID] = cm
				}
				if len(a.m.models) > 0 && a.m.cursor >= len(a.m.models) {
					a.m.cursor = 0
				}
				if keysChanged {
					a.m.applyCaps(a.m.cloudCaps(a.m.currentModelName()))
				}
			}
		} else {
			if msg, ok := fetchModels(a.m.host)().(modelsFetchedMsg); ok {
				a.m.models = msg.models
				if len(a.m.models) > 0 && a.m.cursor >= len(a.m.models) {
					a.m.cursor = 0
				}
			}
		}
	}

	// Model.
	if present("model") {
		if isNull("model") {
			record("model", "ignored", nil, "null is not a valid model; left unchanged")
		} else if req.Model != nil {
			name := strings.TrimSpace(*req.Model)
			if name == "" {
				record("model", "ignored", nil, "empty model name")
			} else {
				found := false
				for i, n := range a.m.models {
					if n == name {
						a.m.cursor = i
						found = true
						break
					}
				}
				if !found {
					a.m.models = append([]string{name}, a.m.models...)
					a.m.cursor = 0
				}
				if a.m.isCloud() {
					a.m.applyCaps(a.m.cloudCaps(a.m.currentModelName()))
				} else {
					if msg, ok := fetchCapabilities(a.m.host, a.m.currentModelName())().(modelCapabilitiesMsg); ok {
						a.m.applyCaps(msg)
					}
				}
				a.m.rememberModel(a.m.currentModelName())
				record("model", "applied", name, "")
			}
		} else {
			record("model", "rejected", nil, "invalid value")
		}
	}

	// Thinking.
	if present("thinking") {
		if isNull("thinking") {
			record("thinking", "ignored", nil, "null is not a valid boolean; left unchanged")
		} else if req.Thinking != nil {
			if !a.m.supportsThinking {
				record("thinking", "ignored", a.m.useThinking, "model does not support thinking")
			} else {
				a.m.useThinking = *req.Thinking
				record("thinking", "applied", a.m.useThinking, "")
			}
		} else {
			record("thinking", "rejected", nil, "invalid value")
		}
	}

	// Tools.
	if present("tools") {
		if isNull("tools") {
			record("tools", "ignored", nil, "null is not a valid boolean; left unchanged")
		} else if req.Tools != nil {
			if !a.m.supportsTools {
				record("tools", "ignored", a.m.useTools, "model does not support tools")
			} else {
				a.m.useTools = *req.Tools
				record("tools", "applied", a.m.useTools, "")
			}
		} else {
			record("tools", "rejected", nil, "invalid value")
		}
	}

	// Writes.
	if present("writes") {
		if isNull("writes") {
			record("writes", "ignored", nil, "null is not a valid boolean; left unchanged")
		} else if req.Writes != nil {
			writesEnabled.Store(*req.Writes)
			a.m.config.AllowWrites = *req.Writes
			record("writes", "applied", *req.Writes, "")
		} else {
			record("writes", "rejected", nil, "invalid value")
		}
	}

	// System prompt.
	sysPresent := present("system") || present("system_prompt")
	if sysPresent {
		sys := req.System
		if present("system_prompt") {
			sys = req.SystemPrompt
		}
		if isNull("system") && !present("system_prompt") {
			sys = nil
		}
		if present("system_prompt") && isNull("system_prompt") {
			sys = nil
		}
		if sys == nil && (isNull("system") || isNull("system_prompt")) {
			// reset to default (empty)
			a.m.systemPrompt = ""
			a.m.config.SystemPrompt = ""
			field := "system_prompt"
			if present("system") && !present("system_prompt") {
				field = "system"
			}
			record(field, "applied", "", "")
		} else if sys != nil {
			v := strings.TrimSpace(*sys)
			a.m.systemPrompt = v
			a.m.config.SystemPrompt = v
			field := "system_prompt"
			if present("system") && !present("system_prompt") {
				field = "system"
			}
			record(field, "applied", v, "")
		} else {
			field := "system_prompt"
			if present("system") && !present("system_prompt") {
				field = "system"
			}
			record(field, "rejected", nil, "invalid value")
		}
	}

	// Temperature (temp alias).
	tempPresent := present("temperature") || present("temp")
	if tempPresent {
		temp := req.Temperature
		if present("temp") {
			temp = req.Temp
		}
		if isNull("temperature") && !present("temp") {
			temp = nil
		}
		if present("temp") && isNull("temp") {
			temp = nil
		}
		// distinguish null reset: if present and raw null
		resetTemp := (present("temperature") && isNull("temperature")) || (present("temp") && isNull("temp"))
		if resetTemp {
			a.m.config.Temperature = nil
			field := "temperature"
			if present("temp") && !present("temperature") {
				field = "temp"
			}
			record(field, "applied", nil, "")
		} else if temp != nil {
			v := *temp
			if v < 0 || v > 2 {
				field := "temperature"
				if present("temp") && !present("temperature") {
					field = "temp"
				}
				record(field, "rejected", nil, "temperature must be between 0 and 2")
			} else {
				a.m.config.Temperature = &v
				field := "temperature"
				if present("temp") && !present("temperature") {
					field = "temp"
				}
				record(field, "applied", v, "")
			}
		} else {
			field := "temperature"
			if present("temp") && !present("temperature") {
				field = "temp"
			}
			record(field, "rejected", nil, "invalid value")
		}
	}

	// Top P.
	if present("top_p") {
		if isNull("top_p") {
			a.m.config.TopP = nil
			record("top_p", "applied", nil, "")
		} else if req.TopP != nil {
			v := *req.TopP
			if v < 0 || v > 1 {
				record("top_p", "rejected", nil, "top_p must be between 0 and 1")
			} else {
				a.m.config.TopP = &v
				record("top_p", "applied", v, "")
			}
		} else {
			record("top_p", "rejected", nil, "invalid value")
		}
	}

	// Top K (topk alias).
	topKPresent := present("top_k") || present("topk")
	if topKPresent {
		topK := req.TopK
		if present("topk") {
			topK = req.TopKAlt
		}
		resetK := (present("top_k") && isNull("top_k")) || (present("topk") && isNull("topk"))
		field := "top_k"
		if present("topk") && !present("top_k") {
			field = "topk"
		}
		if a.m.backend == backendOpenAI {
			// OpenAI chat completions has no top_k parameter.
			record(field, "ignored", nil, "OpenAI-compatible backends do not accept top_k")
		} else if resetK {
			a.m.config.TopK = nil
			record(field, "applied", nil, "")
		} else if topK != nil {
			v := *topK
			if v == 0 {
				a.m.config.TopK = nil
				record(field, "applied", nil, "")
			} else if v < 1 {
				record(field, "rejected", nil, "top_k must be 1 or more")
			} else {
				a.m.config.TopK = &v
				record(field, "applied", v, "")
			}
		} else {
			record(field, "rejected", nil, "invalid value")
		}
	}

	// Context tokens (num_ctx / ctx / context_window_setting aliases).
	ctxPresent := present("context_tokens") || present("context_window_setting") || present("num_ctx") || present("ctx")
	if ctxPresent {
		ctxPtr := req.ContextTokens
		if present("context_window_setting") {
			ctxPtr = req.ContextWindowSet
		}
		if present("num_ctx") {
			ctxPtr = req.NumCtx
		}
		if present("ctx") {
			ctxPtr = req.Ctx
		}
		field := "context_tokens"
		if present("num_ctx") && !present("context_tokens") {
			field = "num_ctx"
		} else if present("ctx") && !present("context_tokens") && !present("num_ctx") {
			field = "ctx"
		}

		// determine if any present alias is null
		resetCtx := false
		for _, k := range []string{"context_tokens", "context_window_setting", "num_ctx", "ctx"} {
			if present(k) && isNull(k) {
				resetCtx = true
			}
		}

		if resetCtx {
			if a.m.isCloud() {
				record(field, "ignored", a.m.config.NumCtx, "cloud backends use the model's own context limit")
			} else {
				a.m.config.NumCtx = 0
				record(field, "applied", 0, "")
			}
		} else if ctxPtr != nil {
			v := *ctxPtr
			if a.m.isCloud() {
				record(field, "ignored", nil, "cloud backends use the model's own context limit")
				// do not change stored NumCtx for cloud? leave as is
			} else {
				if v == 0 {
					a.m.config.NumCtx = 0
					record(field, "applied", 0, "")
				} else if v < 0 {
					record(field, "rejected", nil, "context_tokens must be 0 (reset) or 512 or more")
				} else if v < 512 {
					record(field, "rejected", nil, "context_tokens must be 512 or more")
				} else if a.m.modelMaxCtx > 0 && v > a.m.modelMaxCtx {
					record(field, "rejected", nil, fmt.Sprintf("this model supports at most %d context tokens", a.m.modelMaxCtx))
				} else {
					if v > 1000000 {
						record(field, "rejected", nil, "context_tokens exceeds sane upper bound (1000000)")
					} else {
						a.m.config.NumCtx = v
						record(field, "applied", v, "")
					}
				}
			}
		} else {
			record(field, "rejected", nil, "invalid value")
		}
	}

	saveConfig(a.m.config)

	// Note about reload.
	note := ""
	if ctxPresent && !a.m.isCloud() {
		// applied context change?
		for _, k := range []string{"context_tokens", "num_ctx", "ctx"} {
			if r, ok := results[k]; ok && r["status"] == "applied" {
				if oldNumCtx != a.m.config.NumCtx {
					note = "Changing context_tokens makes Ollama reload the model on the next request, which can be slow once."
				}
			}
		}
		if n, ok := results["context_window_setting"]; ok && n["status"] == "applied" && oldNumCtx != a.m.config.NumCtx {
			note = "Changing context_tokens makes Ollama reload the model on the next request, which can be slow once."
		}
	}

	status := a.statusPayload()
	status["applied"] = applied
	status["ignored"] = ignored
	status["rejected"] = rejected
	status["results"] = results
	if note != "" {
		status["note"] = note
	}
	a.mu.Unlock()
	writeJSON(w, status)
}

func (a *apiServer) handleNew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.genID++
	a.busy = false
	a.busyGen = 0
	a.m.isThinking = false
	a.m.streamChan = nil
	a.m.messages = nil
	a.m.pendingCalls = nil
	a.pendingCalls = nil
	a.pendingChanges = nil
	a.mu.Unlock()
	clearSession()
	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *apiServer) handleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Send every field of each message (thinking, tool calls, tool results,
	// usage, elapsed, attached context) so the GUI can save the full context.
	msgs := make([]ChatMessage, 0, len(a.m.messages))
	msgs = append(msgs, a.m.messages...)
	type file struct {
		Path   string `json:"path"`
		Action string `json:"action"`
		Valid  bool   `json:"valid"`
	}
	files := make([]file, 0, len(a.pendingChanges))
	for _, c := range a.pendingChanges {
		action := "write"
		switch c.kind {
		case "edit_file":
			action = "edit"
		case "append_file":
			action = "append"
		case "trash_file":
			action = "trash"
		}
		files = append(files, file{Path: c.path, Action: action, Valid: c.problem == ""})
	}
	writeJSON(w, map[string]interface{}{
		"messages":        msgs,
		"pending_changes": files,
	})
}

// handleTruncate shortens the live conversation to a prefix length. It is used
// by regenerate/edit/branch so the daemon never keeps stale messages.
func (a *apiServer) handleTruncate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// decode loosely to detect which field was provided
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	count := -1
	if v, ok := raw["count"]; ok {
		var c int
		if err := json.Unmarshal(v, &c); err != nil {
			http.Error(w, "bad count", http.StatusBadRequest)
			return
		}
		count = c
	}
	if v, ok := raw["index"]; ok {
		var i int
		if err := json.Unmarshal(v, &i); err != nil {
			http.Error(w, "bad index", http.StatusBadRequest)
			return
		}
		// index is an inclusive message index; convert to count
		if count < 0 {
			count = i + 1
		}
	}
	if count < 0 {
		http.Error(w, "count or index required", http.StatusBadRequest)
		return
	}

	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.genID++
	a.busy = false
	a.busyGen = 0
	a.m.isThinking = false
	a.m.streamChan = nil
	a.m.pendingCalls = nil
	a.pendingCalls = nil
	a.pendingChanges = nil

	if count > len(a.m.messages) {
		count = len(a.m.messages)
	}
	if count < 0 {
		count = 0
	}
	a.m.messages = append([]ChatMessage(nil), a.m.messages[:count]...)
	a.mu.Unlock()
	writeJSON(w, map[string]interface{}{
		"status":        "ok",
		"message_count": count,
	})
}

// handleSessionLoad replaces the live history and settings with a saved chat.
// It serves both resume (full history) and rewind (a shorter prefix).
func (a *apiServer) handleSessionLoad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Messages []ChatMessage `json:"messages"`
		Settings *struct {
			System        *string  `json:"system"`
			SystemPrompt  *string  `json:"system_prompt"`
			Temperature   *float64 `json:"temperature"`
			TopP          *float64 `json:"top_p"`
			TopK          *int     `json:"top_k"`
			ContextTokens *int     `json:"context_tokens"`
			NumCtx        *int     `json:"num_ctx"`
			Thinking      *bool    `json:"thinking"`
			Tools         *bool    `json:"tools"`
			Writes        *bool    `json:"writes"`
			Model         *string  `json:"model"`
			Backend       *string  `json:"backend"`
		} `json:"settings"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	a.mu.Lock()
	// Stop any reply that is still streaming. The new history replaces it.
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.genID++
	a.busy = false
	a.busyGen = 0
	a.m.isThinking = false
	a.m.streamChan = nil
	a.m.pendingCalls = nil
	a.pendingCalls = nil
	a.pendingChanges = nil

	msgs := make([]ChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "user", "You":
			m.Role = "You"
		case "assistant", "AI":
			m.Role = "AI"
		case "tool", "Tool":
			m.Role = "Tool"
		case "Summary":
			// keep Summary as it is
		case "system", "System":
			m.Role = "System"
		default:
			if m.Role == "" {
				m.Role = "System"
			}
		}
		msgs = append(msgs, m)
	}
	a.m.messages = msgs

	if s := req.Settings; s != nil {
		if s.Backend != nil {
			b := strings.ToLower(strings.TrimSpace(*s.Backend))
			if b == backendOllama || b == backendOpenRouter || b == backendOpenAI {
				a.m.backend = b
			}
		}
		if s.Model != nil {
			name := strings.TrimSpace(*s.Model)
			if name != "" {
				found := false
				for i, n := range a.m.models {
					if n == name {
						a.m.cursor = i
						found = true
						break
					}
				}
				if !found {
					a.m.models = append([]string{name}, a.m.models...)
					a.m.cursor = 0
				}
				if a.m.isCloud() {
					a.m.applyCaps(a.m.cloudCaps(a.m.currentModelName()))
				} else {
					if msg, ok := fetchCapabilities(a.m.host, a.m.currentModelName())().(modelCapabilitiesMsg); ok {
						a.m.applyCaps(msg)
					}
				}
				a.m.rememberModel(a.m.currentModelName())
			}
		}
		if s.Thinking != nil {
			a.m.useThinking = *s.Thinking && a.m.supportsThinking
		}
		if s.Tools != nil {
			a.m.useTools = *s.Tools && a.m.supportsTools
		}
		if s.Writes != nil {
			writesEnabled.Store(*s.Writes)
			a.m.config.AllowWrites = *s.Writes
		}
		sys := s.System
		if s.SystemPrompt != nil {
			sys = s.SystemPrompt
		}
		if sys != nil {
			a.m.systemPrompt = strings.TrimSpace(*sys)
			a.m.config.SystemPrompt = a.m.systemPrompt
		}
		if s.Temperature != nil {
			v := *s.Temperature
			a.m.config.Temperature = &v
		}
		if s.TopP != nil {
			v := *s.TopP
			a.m.config.TopP = &v
		}
		if s.TopK != nil {
			v := *s.TopK
			if v <= 0 {
				a.m.config.TopK = nil
			} else {
				a.m.config.TopK = &v
			}
		}
		ctxPtr := s.ContextTokens
		if s.NumCtx != nil {
			ctxPtr = s.NumCtx
		}
		if ctxPtr != nil {
			v := *ctxPtr
			if v < 0 {
				v = 0
			}
			if v > 0 && a.m.modelMaxCtx > 0 && v > a.m.modelMaxCtx {
				v = a.m.modelMaxCtx
			}
			a.m.config.NumCtx = v
		}
		saveConfig(a.m.config)
	}

	a.m.saveSession()
	used, pct, _ := a.m.tokenMeter()
	warning := ""
	if pct > 100 {
		warning = fmt.Sprintf("This chat is larger than the context window (%d / %d tokens). The model may forget older messages.", used, a.m.effectiveCtx())
	}
	status := a.statusPayload()
	status["loaded"] = true
	status["message_count"] = len(a.m.messages)
	if warning != "" {
		status["warning"] = warning
	}
	a.mu.Unlock()
	writeJSON(w, status)
}

func (a *apiServer) handleCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *apiServer) handleApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Accept bool     `json:"accept"`
		Paths  []string `json:"paths"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	pending := len(a.pendingChanges) > 0
	a.mu.Unlock()
	if !pending {
		http.Error(w, "no pending approval", http.StatusConflict)
		return
	}
	select {
	case a.approveCh <- apiApproveReq{accept: req.Accept, paths: req.Paths}:
		writeJSON(w, map[string]string{"status": "ok"})
	default:
		http.Error(w, "approval channel busy", http.StatusConflict)
	}
}

func (a *apiServer) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Prompt  string   `json:"prompt"`
		Context string   `json:"context,omitempty"`
		Images  []string `json:"images,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		http.Error(w, "prompt required", http.StatusBadRequest)
		return
	}

	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		http.Error(w, "generation in progress", http.StatusConflict)
		return
	}
	a.genID++
	myGen := a.genID
	a.busy = true
	a.busyGen = myGen
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.busyGen == myGen {
			a.busy = false
		}
		a.mu.Unlock()
	}()

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)

	emit := func(v interface{}) {
		data, _ := json.Marshal(v)
		w.Write(data)
		w.Write([]byte("\n"))
		flusher.Flush()
	}

	ctx := r.Context()
	a.runChatReply(ctx, req.Prompt, req.Context, req.Images, emit, myGen)
}

// runChatReply runs one full reply, including tool rounds and approval waits.
func (a *apiServer) runChatReply(ctx context.Context, prompt string, contextText string, images []string, emit func(interface{}), myGen int) {
	a.mu.Lock()
	if a.genID != myGen {
		a.mu.Unlock()
		return
	}
	a.m.messages = append(a.m.messages, ChatMessage{Role: "You", Content: prompt, Context: contextText, Images: images})
	a.m.isThinking = true
	a.m.genStart = time.Now()
	a.m.toolRounds = 0
	a.m.pendingCalls = nil
	a.m.liveBuilder = &strings.Builder{}
	a.m.liveThinkingBuilder = &strings.Builder{}
	a.mu.Unlock()

	ctx2, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.cancel = cancel
	a.m.cancelStream = cancel
	a.mu.Unlock()
	defer cancel()

	round := 0
	for {
		if ctx2.Err() != nil {
			break
		}

		a.mu.Lock()
		withTools := a.m.useTools && a.m.supportsTools
		if round > 0 {
			withTools = a.withToolsNext
		}
		systemPrompt := a.m.systemPrompt
		var defs []ToolDef
		if withTools {
			defs = toolDefs()
			if len(defs) > 0 {
				systemPrompt = strings.TrimSpace(systemPrompt + "\n\n" + toolInstructions())
			}
		}
		chatMsgs := buildChatMessages(a.m.messages, systemPrompt, nil)
		a.m.messages = append(a.m.messages, ChatMessage{Role: "AI"})
		var thinkPtr *bool
		if a.m.supportsThinking {
			think := a.m.useThinking
			thinkPtr = &think
		}
		a.m.isThinking = true
		modelName := a.m.currentModelName()
		isCloud := a.m.isCloud()
		host := a.m.host
		backend := a.m.backend
		apiKey := a.m.apiKey()
		cloudBase := a.m.cloudBaseURL()
		opts := buildOptions(a.m.config, a.m.numCtxSetting())
		a.mu.Unlock()

		ch := make(chan OllamaGenerateRes)
		a.mu.Lock()
		a.m.streamChan = ch
		a.mu.Unlock()

		if isCloud {
			go startGenerateCloud(ctx2, backend, apiKey, cloudBase, modelName, chatMsgs, thinkPtr, opts, defs, ch)()
		} else {
			go startGenerate(ctx2, host, modelName, chatMsgs, thinkPtr, opts, defs, ch)()
		}

		for res := range ch {
			a.mu.Lock()
			if res.Error != "" {
				emit(apiEvent{Type: "error", Message: res.Error})
				if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
					errText := "⚠️ Error: " + res.Error
					if a.m.messages[last].Content == "" && a.m.messages[last].Thinking == "" {
						a.m.messages[last].Role = "System"
						a.m.messages[last].Content = errText
					} else {
						a.m.messages = append(a.m.messages, ChatMessage{Role: "System", Content: errText})
					}
				}

			}
			if res.Thinking != "" && a.m.useThinking {
				emit(apiEvent{Type: "thinking", Text: res.Thinking})
				if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
					a.m.liveThinkingBuilder.WriteString(res.Thinking)
					a.m.messages[last].Thinking = a.m.liveThinkingBuilder.String()
				}
			}
			if res.Response != "" {
				emit(apiEvent{Type: "token", Text: res.Response})
				if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
					a.m.liveBuilder.WriteString(res.Response)
					a.m.messages[last].Content = a.m.liveBuilder.String()
				}
			}
			if len(res.ToolCalls) > 0 && a.m.useTools && a.m.supportsTools {
				a.m.pendingCalls = append(a.m.pendingCalls, res.ToolCalls...)
			}
			if res.Usage != nil {
				a.m.addUsage(*res.Usage)
				emit(apiEvent{Type: "stats", In: res.Usage.Prompt, Out: res.Usage.Completion, TokS: res.Usage.TokensPerSec, ElapsedMs: time.Since(a.m.genStart).Milliseconds()})
			}
			a.mu.Unlock()
		}

		a.mu.Lock()
		if a.genID != myGen {
			// The history was replaced while this reply streamed. Drop it.
			a.mu.Unlock()
			return
		}
		a.m.isThinking = false
		a.m.streamChan = nil
		pending := a.m.pendingCalls
		a.m.pendingCalls = nil
		cancelled := ctx2.Err() != nil
		if cancelled {
			if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
				a.m.messages[last].Content += " [Stopped by user]"
				a.m.messages[last].Elapsed = formatDuration(time.Since(a.m.genStart))
			}
		}
		a.mu.Unlock()

		if cancelled {
			emit(apiEvent{Type: "done"})
			return
		}

		if len(pending) > 0 {
			if callsNeedApproval(pending) {
				a.mu.Lock()
				batch, changes := stageChanges(pending)
				a.pendingCalls = batch
				a.pendingChanges = changes
				a.mu.Unlock()

				files := make([]apiPendingFile, 0, len(changes))
				for _, chg := range changes {
					action := "write"
					switch chg.kind {
					case "edit_file":
						action = "edit"
					case "append_file":
						action = "append"
					case "trash_file":
						action = "trash"
					}
					files = append(files, apiPendingFile{Path: chg.path, Action: action, Valid: chg.problem == ""})
				}
				emit(apiEvent{Type: "pending_change", Files: files})

				select {
				case req := <-a.approveCh:
					a.mu.Lock()
					batch2 := a.pendingCalls
					changes2 := a.pendingChanges
					a.pendingCalls = nil
					a.pendingChanges = nil
					a.mu.Unlock()

					allowedPaths := map[string]bool{}
					for _, p := range req.paths {
						allowedPaths[p] = true
					}
					allowed := func(i int) bool {
						if !req.accept {
							return false
						}
						if i >= len(batch2) {
							return false
						}
						name := toolName(batch2[i].Function.Name)
						if !isWriteTool(name) {
							return true
						}
						for _, chg := range changes2 {
							if chg.call == i {
								if chg.problem != "" {
									return false
								}
								if len(req.paths) == 0 {
									return true
								}
								return allowedPaths[chg.path]
							}
						}
						return true
					}

					a.mu.Lock()
					if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
						a.m.messages[last].ToolCalls = batch2
					}
					for i, c := range batch2 {
						result := "The user refused this change. Do not try it again; ask what to do instead."
						if allowed(i) {
							result = runTool(c.Function.Name, c.Function.Arguments)
						}
						a.m.messages = append(a.m.messages, ChatMessage{
							Role:       "Tool",
							ToolName:   c.Function.Name,
							ToolCallID: c.ID,
							Content:    result,
						})
					}
					a.mu.Unlock()

					a.withToolsNext = a.m.toolRounds < maxToolRounds && a.m.useTools && a.m.supportsTools
					a.mu.Lock()
					a.m.toolRounds++
					a.mu.Unlock()
					round++
					continue
				case <-ctx2.Done():
					emit(apiEvent{Type: "done"})
					return
				}
			} else {
				a.mu.Lock()
				if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
					a.m.messages[last].ToolCalls = pending
				}
				for _, c := range pending {
					result := runTool(c.Function.Name, c.Function.Arguments)
					a.m.messages = append(a.m.messages, ChatMessage{
						Role:       "Tool",
						ToolName:   c.Function.Name,
						ToolCallID: c.ID,
						Content:    result,
					})
				}
				a.withToolsNext = a.m.toolRounds < maxToolRounds && a.m.useTools && a.m.supportsTools
				a.m.toolRounds++
				a.mu.Unlock()
				round++
				continue
			}
		}

		// Finalize.
		a.mu.Lock()
		if last := len(a.m.messages) - 1; last >= 0 && a.m.messages[last].Role == "AI" {
			a.m.messages[last].Elapsed = formatDuration(time.Since(a.m.genStart))
		}
		a.m.saveSession()
		a.mu.Unlock()
		emit(apiEvent{Type: "done"})
		return
	}

	emit(apiEvent{Type: "done"})
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func decodeJSON(r *http.Request, v interface{}) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}
