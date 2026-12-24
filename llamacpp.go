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
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// --- llama.cpp backend ---
//
// llama.cpp runs as a local "llama-server" process. It speaks the OpenAI
// chat-completions protocol, so the existing streaming reader is reused. The
// backend keeps its own folder of GGUF files: a file here is never an Ollama
// model, and an Ollama model never appears here.

const (
	llamacppDefaultPort = 8080
	llamacppReadyWait   = 60 * time.Second
)

// llamacppModelsDir is the folder the llama.cpp backend lists. It comes from
// the config (a user choice), else Vicunia's own models folder.
func llamacppModelsDir(cfg Config) string {
	if v := strings.TrimSpace(cfg.LlamaCppModelsDir); v != "" {
		return v
	}
	return filepath.Join(dataDir(), "models", "llamacpp")
}

// llamacppPort is the local port of the llama.cpp server.
func llamacppPort(cfg Config) int {
	if cfg.LlamaCppPort > 0 && cfg.LlamaCppPort < 65536 {
		return cfg.LlamaCppPort
	}
	return llamacppDefaultPort
}

// llamacppBaseURL is the OpenAI-compatible base URL of the local server.
func llamacppBaseURL(cfg Config) string {
	return "http://127.0.0.1:" + strconv.Itoa(llamacppPort(cfg)) + "/v1"
}

// listLlamaCppModels returns the GGUF file names in dir, sorted. It reads only
// directory entries, never the model files.
func listLlamaCppModels(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".gguf") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// resolveLlamaCppModel turns a listed name into its full path. It refuses a
// name that leaves the folder, so a model list can never point elsewhere.
func resolveLlamaCppModel(cfg Config, name string) (string, error) {
	dir := llamacppModelsDir(cfg)
	full := filepath.Join(dir, filepath.Base(strings.TrimSpace(name)))
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("invalid model name")
	}
	return full, nil
}

// findLlamaServer finds the llama-server binary: the saved path, or PATH.
func findLlamaServer(cfg Config) (string, error) {
	if p := strings.TrimSpace(cfg.LlamaCppServerPath); p != "" {
		return p, nil
	}
	p, err := exec.LookPath("llama-server")
	if err != nil {
		return "", fmt.Errorf("llama-server was not found. Set its path with :cpp-server /path/to/llama-server")
	}
	return p, nil
}

// llamacppArgs builds the server arguments for one model.
func llamacppArgs(cfg Config, modelPath string) []string {
	args := []string{
		"-m", modelPath,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(llamacppPort(cfg)),
	}
	if cfg.LlamaCppCtx > 0 {
		args = append(args, "--ctx-size", strconv.Itoa(cfg.LlamaCppCtx))
	}
	if cfg.LlamaCppGPULayers > 0 {
		args = append(args, "-ngl", strconv.Itoa(cfg.LlamaCppGPULayers))
	}
	return args
}

// llamaServer is the running llama-server, kept as one process for the whole
// app. A mutex guards it because a reply runs on a background goroutine.
type llamaServer struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	done  chan error // receives the single Wait result; closed after the process exits
	model string
}

var llama = &llamaServer{}

// ensureLlamaServer starts llama-server for modelPath when it is not already
// serving that model, and waits until it answers.
func ensureLlamaServer(cfg Config, modelPath string) error {
	llama.mu.Lock()
	defer llama.mu.Unlock()
	if llama.cmd != nil && llama.model == modelPath && llamacppReachable(cfg) {
		return nil
	}
	stopLlamaLocked()

	bin, err := findLlamaServer(cfg)
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, llamacppArgs(cfg, modelPath)...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start llama-server: %w", err)
	}
	done := make(chan error, 1)
	llama.cmd = cmd
	llama.done = done
	llama.model = modelPath
	// Wait must run exactly once. Apart from reaping the child, this gives the
	// readiness loop a reliable way to notice an early process exit; ProcessState
	// is not populated until Wait has been called.
	go func() {
		done <- cmd.Wait()
		close(done)
	}()

	deadline := time.Now().Add(llamacppReadyWait)
	for time.Now().Before(deadline) {
		select {
		case waitErr := <-done:
			llama.cmd = nil
			llama.done = nil
			llama.model = ""
			if waitErr != nil {
				return fmt.Errorf("llama-server stopped before it was ready: %w", waitErr)
			}
			return fmt.Errorf("llama-server stopped before it was ready")
		default:
		}
		if llamacppReachable(cfg) {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	stopLlamaLocked()
	return fmt.Errorf("llama-server did not answer within %s", llamacppReadyWait)
}

// stopLlamaLocked stops the server process. The caller holds the mutex.
func stopLlamaLocked() {
	cmd := llama.cmd
	done := llama.done
	if cmd == nil || cmd.Process == nil {
		llama.cmd = nil
		llama.done = nil
		llama.model = ""
		return
	}
	_ = cmd.Process.Signal(os.Interrupt)
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			// The waiter owns Wait. Give it a moment to reap the killed child.
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}
	} else {
		_ = cmd.Process.Kill()
	}
	llama.cmd = nil
	llama.done = nil
	llama.model = ""
}

// stopLlamaServer stops a server this app started. It never stops a server
// that was already running (llama.cmd is nil then).
func stopLlamaServer() {
	llama.mu.Lock()
	defer llama.mu.Unlock()
	stopLlamaLocked()
}

// llamaCppModelPath returns the on-disk path of a listed model, after strict
// checks that it stays inside the managed folder. Model files are flat, so a
// path with a separator is refused.
func llamaCppModelPath(cfg Config, name string) (string, error) {
	dir, err := filepath.Abs(llamacppModelsDir(cfg))
	if err != nil {
		return "", err
	}
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || !strings.EqualFold(filepath.Ext(base), ".gguf") {
		return "", fmt.Errorf("not a GGUF model name")
	}
	full, err := filepath.Abs(filepath.Join(dir, base))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.Contains(rel, string(os.PathSeparator)) {
		return "", fmt.Errorf("the model is outside the llama.cpp model folder")
	}
	return full, nil
}

// deleteLlamaCppModel removes one GGUF file after all safety checks. A loaded
// model is stopped first; if it cannot be stopped, nothing is deleted. It
// never touches Ollama storage or any other folder.
func deleteLlamaCppModel(cfg Config, name string) error {
	full, err := llamaCppModelPath(cfg, name)
	if err != nil {
		return err
	}
	info, err := os.Lstat(full)
	if err != nil {
		return fmt.Errorf("model file not found: %s", filepath.Base(full))
	}
	if info.IsDir() {
		return fmt.Errorf("not a model file")
	}
	llama.mu.Lock()
	loaded := llama.model == full && llama.model != ""
	if loaded {
		stopLlamaLocked()
	}
	llama.mu.Unlock()
	if loaded && llamacppReachable(cfg) {
		return fmt.Errorf("the model is loaded and the server did not stop; the file was not deleted")
	}
	if err := os.Remove(full); err != nil {
		return fmt.Errorf("could not delete %s: %w", filepath.Base(full), err)
	}
	return nil
}

// llamaCppModelInfo describes one model file for the API.
func llamaCppModelInfo(cfg Config, name string) (map[string]interface{}, error) {
	full, err := llamaCppModelPath(cfg, name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	loaded := false
	llama.mu.Lock()
	loaded = llama.cmd != nil && llama.model == full
	llama.mu.Unlock()
	return map[string]interface{}{
		"name":     filepath.Base(full),
		"path":     full,
		"size":     info.Size(),
		"mod_unix": info.ModTime().Unix(),
		"loaded":   loaded,
	}, nil
}

// llamaCppLoadedModel reports the model currently served, if any.
func llamaCppLoadedModel() string {
	llama.mu.Lock()
	defer llama.mu.Unlock()
	return llama.model
}

// llamaCppServerRunning reports whether this app started a llama-server that
// still runs.
func llamaCppServerRunning() bool {
	llama.mu.Lock()
	defer llama.mu.Unlock()
	return llama.cmd != nil
}

// deleteLlamaCppModelCmd removes a model from the UI without blocking it.
func deleteLlamaCppModelCmd(cfg Config, name string) tea.Cmd {
	return func() tea.Msg { return deleteDoneMsg{name: name, err: deleteLlamaCppModel(cfg, name)} }
}

// fetchLlamaCppModels lists the GGUF files of the llama.cpp folder. It reuses
// the existing modelsFetchedMsg so the model screen needs no special case.
func fetchLlamaCppModels(cfg Config) tea.Cmd {
	return func() tea.Msg {
		models, err := listLlamaCppModels(llamacppModelsDir(cfg))
		if err != nil {
			return errMsg{fmt.Errorf("could not read %s: %w", llamacppModelsDir(cfg), err)}
		}
		if len(models) == 0 {
			return noModelsMsg{}
		}
		return modelsFetchedMsg{models: models}
	}
}

// stopLlamaModelCmd stops the server that serves modelName, only when that
// model was the one loaded. It runs off the UI goroutine.
func stopLlamaModelCmd(modelPath string) tea.Cmd {
	return func() tea.Msg {
		llama.mu.Lock()
		if llama.cmd != nil && (modelPath == "" || llama.model == modelPath) {
			stopLlamaLocked()
		}
		llama.mu.Unlock()
		return nil
	}
}

// llamacppReachable asks the local server for its model list.
func llamacppReachable(cfg Config) bool {
	c := &http.Client{Timeout: 700 * time.Millisecond}
	resp, err := c.Get(llamacppBaseURL(cfg) + "/models")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// startGenerateLlamaCpp streams a reply from the llama.cpp server into ch. It
// starts the server for the selected model first, then uses the same SSE
// reader as the cloud backends.
func startGenerateLlamaCpp(ctx context.Context, cfg Config, modelName string, msgs []OllamaChatMsg, options map[string]interface{}, tools []ToolDef, ch chan OllamaGenerateRes) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		send := func(res OllamaGenerateRes) bool {
			select {
			case ch <- res:
				return true
			case <-ctx.Done():
				return false
			}
		}

		modelPath, err := resolveLlamaCppModel(cfg, modelName)
		if err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}
		if st, err := os.Stat(modelPath); err != nil || st.IsDir() {
			send(OllamaGenerateRes{Error: "model file not found: " + modelName})
			return nil
		}
		if err := ensureLlamaServer(cfg, modelPath); err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}

		body := map[string]interface{}{
			"model":    modelName,
			"messages": toOpenAIMessages(msgs),
			"stream":   true,
		}
		for _, k := range []string{"temperature", "top_p", "top_k"} {
			if v, ok := options[k]; ok {
				body[k] = v
			}
		}
		if len(tools) > 0 {
			body["tools"] = tools
		}
		payload, err := json.Marshal(body)
		if err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}

		req, err := http.NewRequestWithContext(ctx, "POST", llamacppBaseURL(cfg)+"/chat/completions", bytes.NewReader(payload))
		if err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				send(OllamaGenerateRes{Error: "failed to reach llama.cpp: " + err.Error()})
			}
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			send(OllamaGenerateRes{Error: fmt.Sprintf("llama.cpp answered %s: %s", resp.Status, apiErrorDetail(b))})
			return nil
		}
		if err := streamOpenAI(resp.Body, send); err != nil && ctx.Err() == nil {
			send(OllamaGenerateRes{Error: err.Error()})
		}
		return nil
	}
}
