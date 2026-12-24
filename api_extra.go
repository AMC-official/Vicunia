package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// --- Extra HTTP API endpoints: backends, llama.cpp, Hugging Face ---
//
// These follow the existing style: simple routes, JSON bodies, http.Error for
// failures, and 127.0.0.1-only binding. There is no authentication, so these
// are local-only operations; the README says so.

// localBackends are the backends this build can switch to.
var localBackends = []string{backendOllama, backendLlamaCpp, backendOpenRouter, backendOpenAI}

func validBackendName(b string) bool {
	for _, v := range localBackends {
		if b == v {
			return true
		}
	}
	return false
}

func (a *apiServer) downloadCount() int {
	if a.hfJobs == nil {
		return 0
	}
	return a.hfJobs.activeCount()
}

// backendPayload reports the active backend and the state of both local ones.
func (a *apiServer) backendPayload() map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, serverErr := findLlamaServer(a.m.config)
	loaded := llamaCppLoadedModel()
	loadedName := ""
	if loaded != "" {
		loadedName = filepath.Base(loaded)
	}
	busy := a.busy || a.m.isThinking
	return map[string]interface{}{
		"active":                 a.m.backend,
		"backend":                a.m.backend,
		"available":              localBackends,
		"model":                  a.m.currentModelName(),
		"models":                 a.m.models,
		"busy":                   busy,
		"generating":             a.m.isThinking,
		"llama_server_running":   llamaCppServerRunning(),
		"llama_loaded_model":     loadedName,
		"llama_models_dir":       llamacppModelsDir(a.m.config),
		"llama_server_available": serverErr == nil,
		"llama_server_error":     errorString(serverErr),
		"llama_base_url":         llamacppBaseURL(a.m.config),
		"download_in_progress":   a.downloadCount() > 0,
		"downloads_active":       a.downloadCount(),
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *apiServer) handleBackends(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, a.backendPayload())
}

// handleBackend switches backend. It refuses while a reply streams unless the
// client asks to cancel it first.
func (a *apiServer) handleBackend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Backend string `json:"backend"`
		Cancel  bool   `json:"cancel"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	b := strings.ToLower(strings.TrimSpace(req.Backend))
	if !validBackendName(b) {
		http.Error(w, "backend must be ollama, llamacpp, openrouter or openai", http.StatusBadRequest)
		return
	}

	a.mu.Lock()
	if (a.busy || a.m.isThinking) && !req.Cancel {
		a.mu.Unlock()
		http.Error(w, "a reply is being generated; send cancel=true to stop it and switch", http.StatusConflict)
		return
	}
	if a.busy || a.m.isThinking {
		if a.cancel != nil {
			a.cancel()
		}
		a.busy = false
		a.m.isThinking = false
	}
	leaving := a.m.backend
	a.m.backend = b
	a.m.config.Backend = b
	cfg := a.m.config
	saveConfig(cfg)
	host := a.m.host
	a.mu.Unlock()

	if leaving == backendLlamaCpp && b != backendLlamaCpp {
		stopLlamaServer()
	}

	models, err := a.modelList(b, cfg, host)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.m.models = nil
		a.m.listError = err.Error()
	} else {
		a.m.models = models
		a.m.listError = ""
	}
	a.m.cursor = 0
	a.m.markSavedModel()
	if b == backendLlamaCpp {
		a.m.applyCaps(modelCapabilitiesMsg{})
	} else if b == backendOllama {
		a.m.detectOllamaVersion()
		if a.m.currentModelName() != "(none)" {
			if msg, ok := fetchCapabilities(host, a.m.currentModelName())().(modelCapabilitiesMsg); ok {
				a.m.applyCaps(msg)
			}
		}
	} else {
		a.m.applyCaps(a.m.cloudCaps(a.m.currentModelName()))
	}
	p := a.backendPayloadLocked()
	p["status"] = "ok"
	writeJSON(w, p)
}

// backendPayloadLocked is backendPayload without taking the lock again.
func (a *apiServer) backendPayloadLocked() map[string]interface{} {
	loaded := llamaCppLoadedModel()
	loadedName := ""
	if loaded != "" {
		loadedName = filepath.Base(loaded)
	}
	return map[string]interface{}{
		"active":               a.m.backend,
		"backend":              a.m.backend,
		"available":            localBackends,
		"model":                a.m.currentModelName(),
		"models":               a.m.models,
		"busy":                 a.busy || a.m.isThinking,
		"llama_server_running": llamaCppServerRunning(),
		"llama_loaded_model":   loadedName,
		"llama_models_dir":     llamacppModelsDir(a.m.config),
		"download_in_progress": a.downloadCount() > 0,
		"downloads_active":     a.downloadCount(),
	}
}

// cloudKeyFor reads the key for a cloud backend from the config or env.
func cloudKeyFor(backend string, cfg Config) string {
	switch backend {
	case backendOpenRouter:
		if cfg.OpenRouterKey != "" {
			return cfg.OpenRouterKey
		}
		return ""
	case backendOpenAI:
		return cfg.OpenAIKey
	}
	return ""
}

// cloudBaseFor picks the base URL for a cloud backend from the config.
func cloudBaseFor(backend string, cfg Config) string {
	if backend == backendOpenAI && strings.TrimSpace(cfg.OpenAIBaseURL) != "" {
		return normalizeBaseURL(cfg.OpenAIBaseURL)
	}
	return cloudBase(backend)
}

// modelList fetches the model names for one backend.
func (a *apiServer) modelList(backend string, cfg Config, host string) ([]string, error) {
	switch backend {
	case backendLlamaCpp:
		return listLlamaCppModels(llamacppModelsDir(cfg))
	case backendOpenRouter, backendOpenAI:
		m := model{backend: backend, config: cfg}
		msg := fetchCloudModels(backend, m.apiKey(), cloudBaseFor(backend, cfg))()
		switch v := msg.(type) {
		case cloudModelsMsg:
			out := make([]string, 0, len(v.models))
			for _, cm := range v.models {
				out = append(out, cm.ID)
			}
			return out, nil
		case errMsg:
			return nil, v.err
		default:
			return nil, nil
		}
	default:
		msg := fetchModels(host)()
		switch v := msg.(type) {
		case modelsFetchedMsg:
			return v.models, nil
		case noModelsMsg:
			return nil, nil
		case errMsg:
			return nil, v.err
		default:
			return nil, nil
		}
	}
}

// handleLlamaModels lists the GGUF files in the llama.cpp folder.
func (a *apiServer) handleLlamaModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	cfg := a.m.config
	a.mu.Unlock()
	names, err := listLlamaCppModels(llamacppModelsDir(cfg))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	files := make([]map[string]interface{}, 0, len(names))
	for _, n := range names {
		if info, ierr := llamaCppModelInfo(cfg, n); ierr == nil {
			files = append(files, info)
		} else {
			files = append(files, map[string]interface{}{"name": n})
		}
	}
	writeJSON(w, map[string]interface{}{
		"backend":    backendLlamaCpp,
		"models_dir": llamacppModelsDir(cfg),
		"models":     names,
		"files":      files,
		"loaded":     filepath.Base(llamaCppLoadedModel()),
		"running":    llamaCppServerRunning(),
	})
}

// handleLlamaLoad selects a model and starts llama-server for it.
func (a *apiServer) handleLlamaLoad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	cfg := a.m.config
	busy := a.busy || a.m.isThinking
	a.mu.Unlock()
	if busy {
		http.Error(w, "a reply is being generated; cancel it first", http.StatusConflict)
		return
	}
	name := strings.TrimSpace(req.Model)
	path, err := llamaCppModelPath(cfg, name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := ensureLlamaServer(cfg, path); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	a.mu.Lock()
	a.m.backend = backendLlamaCpp
	a.m.config.Backend = backendLlamaCpp
	saveConfig(a.m.config)
	found := false
	for i, n := range a.m.models {
		if n == filepath.Base(path) {
			a.m.cursor = i
			found = true
			break
		}
	}
	if !found {
		a.m.models = append([]string{filepath.Base(path)}, a.m.models...)
		a.m.cursor = 0
	}
	model := a.m.currentModelName()
	a.m.applyCaps(modelCapabilitiesMsg{model: model})
	a.m.rememberModel(model)
	p := a.backendPayloadLocked()
	a.mu.Unlock()
	p["status"] = "ok"
	p["loaded_model"] = filepath.Base(path)
	writeJSON(w, p)
}

// handleLlamaUnload stops the llama-server this app started.
func (a *apiServer) handleLlamaUnload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	busy := a.busy || a.m.isThinking
	a.mu.Unlock()
	if busy {
		http.Error(w, "a reply is being generated; cancel it first", http.StatusConflict)
		return
	}
	stopLlamaServer()
	a.mu.Lock()
	p := a.backendPayloadLocked()
	a.mu.Unlock()
	p["status"] = "ok"
	writeJSON(w, p)
}

// handleLlamaModel deletes one GGUF file. It refuses while a reply runs, and
// deleteLlamaCppModel stops a loaded model first.
func (a *apiServer) handleLlamaModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("model"))
	if name == "" {
		var req struct {
			Model string `json:"model"`
		}
		if err := decodeJSON(r, &req); err != nil {
			http.Error(w, "model is required", http.StatusBadRequest)
			return
		}
		name = strings.TrimSpace(req.Model)
	}
	a.mu.Lock()
	busy := a.busy || a.m.isThinking
	cfg := a.m.config
	a.mu.Unlock()
	if busy {
		http.Error(w, "a reply is being generated; cancel it first", http.StatusConflict)
		return
	}
	if err := deleteLlamaCppModel(cfg, name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	names, _ := listLlamaCppModels(llamacppModelsDir(cfg))
	a.mu.Lock()
	a.m.models = names
	a.m.cursor = 0
	p := a.backendPayloadLocked()
	a.mu.Unlock()
	p["status"] = "ok"
	p["deleted"] = name
	writeJSON(w, p)
}

// handleHFRepo inspects a repository and lists its GGUF files.
func (a *apiServer) handleHFRepo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" && r.Method == http.MethodPost {
		var req struct {
			Repo string `json:"repo"`
		}
		if err := decodeJSON(r, &req); err != nil {
			http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		repo = strings.TrimSpace(req.Repo)
	}
	if !validHFRepo(repo) {
		http.Error(w, "enter a repository like owner/name", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, err := fetchHFRepo(ctx, repo, hfToken())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	files := make([]map[string]interface{}, 0)
	for _, f := range hfGGUFFiles(info) {
		files = append(files, map[string]interface{}{
			"path":   f.Path,
			"size":   f.Size,
			"sha256": f.SHA256,
		})
	}
	writeJSON(w, map[string]interface{}{
		"repo":     info.ID,
		"revision": info.Revision,
		"files":    files,
		"gguf":     len(files),
	})
}

// handleHFDownload starts a download job. The file must belong to the repo's
// own GGUF list, so a caller cannot fetch an arbitrary URL.
func (a *apiServer) handleHFDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Repo     string `json:"repo"`
		File     string `json:"file"`
		Dest     string `json:"dest"`
		ToOllama bool   `json:"to_ollama"`
		Keep     bool   `json:"keep_source"`
	}
	if err := decodeJSON(r, &req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	repo := strings.TrimSpace(req.Repo)
	if !validHFRepo(repo) {
		http.Error(w, "enter a repository like owner/name", http.StatusBadRequest)
		return
	}
	dest := strings.TrimSpace(req.Dest)
	if dest == "" || !filepath.IsAbs(dest) {
		http.Error(w, "dest must be an absolute folder path", http.StatusBadRequest)
		return
	}
	if a.hfJobs == nil {
		http.Error(w, "downloads are not available", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	info, err := fetchHFRepo(ctx, repo, hfToken())
	cancel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var target *hfFile
	want := strings.TrimSpace(req.File)
	ggufs := hfGGUFFiles(info)
	for i, f := range ggufs {
		if f.Path == want {
			target = &ggufs[i]
			break
		}
	}
	if target == nil {
		http.Error(w, "file is not one of the repository's GGUF files", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	cfg := a.m.config
	host := a.m.host
	a.mu.Unlock()
	if req.Keep {
		cfg.KeepDownloadedGGUF = true
	}
	job, err := a.hfJobs.start(cfg, host, repo, *target, dest, hfToken(), req.ToOllama)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, job.payload())
}

// handleHFStatus returns one job (?id=) or all jobs.
func (a *apiServer) handleHFStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.hfJobs == nil {
		writeJSON(w, map[string]interface{}{"jobs": []interface{}{}})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id != "" {
		j := a.hfJobs.get(id)
		if j == nil {
			http.Error(w, "no such download", http.StatusNotFound)
			return
		}
		writeJSON(w, j.payload())
		return
	}
	jobs := a.hfJobs.list()
	out := make([]map[string]interface{}, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.payload())
	}
	writeJSON(w, map[string]interface{}{"jobs": out, "active": a.hfJobs.activeCount()})
}

// handleHFCancel cancels one job.
func (a *apiServer) handleHFCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		var req struct {
			ID string `json:"id"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			http.Error(w, "id is required", http.StatusBadRequest)
			return
		}
		id = strings.TrimSpace(req.ID)
	}
	if a.hfJobs == nil || !a.hfJobs.cancel(id) {
		http.Error(w, "no active download with that id", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]interface{}{"status": "cancelled", "id": id})
}

// handleHFAuth reports or changes the Hugging Face token. The token is never
// returned.
func (a *apiServer) handleHFAuth(w http.ResponseWriter, r *http.Request) {
	payload := func() map[string]interface{} {
		return map[string]interface{}{
			"configured": hfTokenConfigured(),
			"source":     hfTokenSource(),
			"storage":    "private file (0600), not the OS keyring",
		}
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, payload())
	case http.MethodPost:
		var req struct {
			Token *string `json:"token"`
			Clear bool    `json:"clear"`
		}
		if err := decodeJSON(r, &req); err != nil {
			http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		if req.Clear {
			if err := saveHFToken(""); err != nil {
				http.Error(w, "could not clear the token", http.StatusInternalServerError)
				return
			}
		} else if req.Token != nil {
			tok := strings.TrimSpace(*req.Token)
			if len(tok) > 4096 {
				http.Error(w, "token is too long", http.StatusBadRequest)
				return
			}
			if err := saveHFToken(tok); err != nil {
				http.Error(w, "could not save the token", http.StatusInternalServerError)
				return
			}
		}
		p := payload()
		p["status"] = "ok"
		writeJSON(w, p)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
