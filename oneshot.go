package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

// --- One answer, then exit (--prompt / --once / piped text) ---
//
// The full screen is not started here, so the app can answer inside a script,
// a git hook or a Makefile. The answer goes to stdout and nothing else does:
// thinking text, the token summary and errors go to stderr, so
// "ollama-tui --once ... | jq" or "> file.txt" gets only the reply.

// maxPipedPrompt caps the text read from stdin, so a huge pipe cannot fill
// memory.
const maxPipedPrompt = 1 << 20 // 1 MB

// stdinPiped reports whether text is piped into the app (or redirected from a
// file), instead of a terminal with a keyboard.
func stdinPiped() bool {
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice == 0
}

// readPipedPrompt reads the whole question from stdin.
func readPipedPrompt() string {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxPipedPrompt))
	if err != nil {
		fmt.Fprintf(os.Stderr, "ollama-tui: could not read the piped text: %v\n", err)
		return ""
	}
	return string(data)
}

// keyEnvName is the environment variable that can hold the key for a backend.
func keyEnvName(backend string) string {
	if backend == backendOpenRouter {
		return "OPENROUTER_API_KEY"
	}
	return "OPENAI_API_KEY"
}

// runOnce asks the model one question, prints the answer to stdout, and
// returns the exit code: 0 for an answer, 1 for a failure, 2 for a bad call.
func runOnce(cfg Config, host, backend, modelName, prompt string) int {
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(os.Stderr, "ollama-tui: no prompt. Use --prompt \"...\" or pipe the text in.")
		return 2
	}
	if modelName == "" {
		fmt.Fprintf(os.Stderr, "ollama-tui: no model for %s. Use --model NAME.\n", backendLabel(backend))
		return 2
	}

	m := model{backend: backend, host: host, systemPrompt: cfg.SystemPrompt, config: cfg}
	if m.isCloud() && m.apiKey() == "" && !m.customOpenAI() {
		fmt.Fprintf(os.Stderr, "ollama-tui: no %s API key. Add one with Ctrl+K in the app, or set %s.\n",
			backendLabel(backend), keyEnvName(backend))
		return 1
	}

	// The question is one user message; the system prompt comes from the
	// settings, as it does in the chat.
	msgs := buildChatMessages([]ChatMessage{{Role: "You", Content: prompt}}, cfg.SystemPrompt, nil)

	// Thinking stays off unless it is saved as on for this model.
	var think *bool
	if cfg.ModelPrefs[modelName].Thinking {
		on := true
		think = &on
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Ctrl+C (or a kill) stops the answer instead of the whole app.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()

	ch := make(chan OllamaGenerateRes)
	switch {
	case m.isCloud():
		go startGenerateCloud(ctx, backend, m.apiKey(), m.cloudBaseURL(), modelName, msgs, think, buildOptions(cfg, 0), nil, ch)()
	case m.isLlamaCpp():
		go startGenerateLlamaCpp(ctx, cfg, modelName, msgs, buildOptions(cfg, 0), nil, ch)()
	default:
		go startGenerate(ctx, host, modelName, msgs, think, buildOptions(cfg, m.numCtxSetting()), ollamaKeepAlive(cfg), nil, ch)()
	}

	var usage *UsageInfo
	streamErr := ""
	wrote := false
	endsLine := true
	for res := range ch {
		if res.Error != "" {
			streamErr = res.Error
			continue
		}
		if res.Thinking != "" {
			fmt.Fprint(os.Stderr, res.Thinking)
		}
		if res.Response != "" {
			fmt.Fprint(os.Stdout, res.Response)
			wrote = true
			endsLine = strings.HasSuffix(res.Response, "\n")
		}
		if res.Usage != nil {
			usage = res.Usage
		}
	}
	if wrote && !endsLine {
		fmt.Fprintln(os.Stdout)
	}

	code := 0
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		fmt.Fprintln(os.Stderr, "ollama-tui: stopped.")
		code = 130
	case streamErr != "":
		fmt.Fprintf(os.Stderr, "ollama-tui: %s\n", streamErr)
		code = 1
	case !wrote:
		fmt.Fprintln(os.Stderr, "ollama-tui: the model sent no text.")
		code = 1
	}

	if usage != nil && (usage.Prompt > 0 || usage.Completion > 0) {
		line := fmt.Sprintf("[%d in, %d out", usage.Prompt, usage.Completion)
		if usage.TokensPerSec > 0 {
			line += fmt.Sprintf(", %.1f tok/s", usage.TokensPerSec)
		}
		fmt.Fprintln(os.Stderr, line+"]")
	}
	return code
}
