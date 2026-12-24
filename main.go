package main

import (
	"charm.land/glamour/v2"
	"flag"
	"fmt"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func main() {
	hostFlag := flag.String("host", defaultHost, "Ollama server URL")
	versionFlag := flag.Bool("version", false, "print the version and exit")
	apiFlag := flag.Bool("api", false, "start in experimental HTTP API mode")
	apiPortFlag := flag.Int("api-port", 11435, "port for --api mode")
	consoleFlag := flag.Bool("console", false, "start in console mode (commands such as :status, :tokens, :ps)")
	onceFlag := flag.Bool("once", false, "print one answer and exit, with no full screen (reads stdin when it is piped)")
	promptFlag := flag.String("prompt", "", "one question: print the answer and exit (implies --once)")
	modelFlag := flag.String("model", "", "model to use with --once / --prompt (default: the last model of the backend)")
	backendFlag := flag.String("backend", "", "backend for --once / --prompt: ollama, openrouter or openai")
	flag.Parse()

	if *versionFlag {
		fmt.Println(versionOutput())
		os.Exit(0)
	}

	cfg := loadConfig()
	// The write tools are experimental and off unless the user turned them on.
	writesEnabled.Store(cfg.AllowWrites)
	migrateLegacyChats()
	backend := cfg.Backend
	if backend != backendOpenRouter && backend != backendOpenAI && backend != backendLlamaCpp {
		backend = backendOllama
	}
	if *backendFlag != "" {
		b := strings.ToLower(strings.TrimSpace(*backendFlag))
		if b != backendOllama && b != backendOpenRouter && b != backendOpenAI && b != backendLlamaCpp {
			fmt.Fprintf(os.Stderr, "ollama-tui: unknown backend %q. Use ollama, llamacpp, openrouter or openai.\n", *backendFlag)
			os.Exit(2)
		}
		backend = b
	}

	host := normalizeHost(*hostFlag)
	if host == "" {
		host = defaultHost
	}

	// One answer, then exit: asked for with --prompt or --once, or because text
	// is piped in. The question and the model are read and checked here, before
	// a server is started, so a wrong call costs no wait. The full screen is
	// never built in this case.
	oneShot := !*consoleFlag && !*apiFlag && (*onceFlag || *promptFlag != "" || stdinPiped())
	prompt := *promptFlag
	if oneShot {
		// Read stdin only when something is really piped in: --once alone in a
		// terminal must not wait for input that never comes.
		if prompt == "" && stdinPiped() {
			prompt = readPipedPrompt()
		}
		if strings.TrimSpace(prompt) == "" {
			fmt.Fprintln(os.Stderr, "ollama-tui: no prompt. Use --prompt \"...\" or pipe the text in.")
			os.Exit(2)
		}
		if *modelFlag == "" && cfg.LastModel[backend] == "" {
			fmt.Fprintf(os.Stderr, "ollama-tui: no model for %s. Use --model NAME.\n", backendLabel(backend))
			os.Exit(2)
		}
	}

	// Manage only a local server, and start one only if nothing answers yet.
	// The process is kept, so "stop the server?" can really stop it, and a
	// missing Ollama install is reported instead of silently ignored.
	var ollamaCmd *exec.Cmd
	ollamaMissing := false
	if backend == backendOllama && host == defaultHost && !ollamaReachable(host) {
		if path, err := exec.LookPath("ollama"); err == nil {
			cmd := ollamaServeCommand(path, cfg)
			if err := cmd.Start(); err == nil {
				ollamaCmd = cmd
				// Wait (up to ~5s) for it to come up instead of a blind sleep.
				for i := 0; i < 20 && !ollamaReachable(host); i++ {
					time.Sleep(250 * time.Millisecond)
				}
			}
		} else {
			ollamaMissing = true
		}
	}

	if oneShot {
		modelName := *modelFlag
		if modelName == "" {
			modelName = cfg.LastModel[backend]
		}
		code := runOnce(cfg, host, backend, modelName, prompt)
		// Leave the machine as we found it: stop a server this run started.
		stopOllama(ollamaCmd)
		os.Exit(code)
	}

	if *apiFlag {
		code := runAPI(cfg, host, backend, *modelFlag, *apiPortFlag, ollamaCmd)
		stopOllama(ollamaCmd)
		os.Exit(code)
	}

	ta := textarea.New()
	ta.Placeholder = "Send a message..."
	ta.Focus()
	ta.Prompt = "┃ "
	ta.CharLimit = 2000
	ta.SetHeight(3)
	ta.ShowLineNumbers = false

	pi := textarea.New()
	pi.Placeholder = "Enter a system prompt..."
	pi.Prompt = "┃ "
	pi.CharLimit = 2000
	pi.SetHeight(4)
	pi.ShowLineNumbers = false

	var pInputs [2]textarea.Model
	pullPlaceholders := [2]string{"e.g. gemma3", "e.g. 4b (empty = latest)"}
	for i := range pInputs {
		t := textarea.New()
		t.Placeholder = pullPlaceholders[i]
		t.Prompt = "┃ "
		t.CharLimit = 64
		t.SetHeight(1)
		t.ShowLineNumbers = false
		pInputs[i] = t
	}
	var sInputs [5]textarea.Model
	placeholders := [5]string{"model default", "model default", "model default", "Ollama default", strconv.Itoa(defaultIdleTimeoutMinutes) + " minutes"}
	for i := range sInputs {
		t := textarea.New()
		t.Placeholder = placeholders[i]
		t.Prompt = "┃ "
		t.CharLimit = 12
		t.SetHeight(1)
		t.ShowLineNumbers = false
		sInputs[i] = t
	}
	var lInputs [5]textarea.Model
	llamaPlaceholders := [5]string{"blank = default folder", "blank = from PATH", "8080", "0 = server default", "0 = CPU only"}
	for i := range lInputs {
		t := textarea.New()
		t.Placeholder = llamaPlaceholders[i]
		t.Prompt = "┃ "
		t.CharLimit = 300
		t.SetHeight(1)
		t.ShowLineNumbers = false
		lInputs[i] = t
	}

	fi := textarea.New()
	fi.Placeholder = "/path/to/your/file.pdf or image.png"
	fi.Prompt = "┃ "
	fi.CharLimit = 500
	fi.SetHeight(1)
	fi.ShowLineNumbers = false

	hi := textarea.New()
	hi.Placeholder = "http://localhost:11434"
	hi.Prompt = "┃ "
	hi.CharLimit = 500
	hi.SetHeight(1)
	hi.ShowLineNumbers = false

	var kInputs [3]textinput.Model
	keyPlaceholders := [2]string{"sk-or-v1-...", "sk-..."}
	for i := range keyPlaceholders {
		kInputs[i] = newKeyInput(keyPlaceholders[i])
	}
	kInputs[2] = newBaseInput()
	searchIn := textinput.New()
	searchIn.Prompt = "┃ "
	searchIn.Placeholder = "find in the chat"
	searchIn.CharLimit = 128
	histFilterIn := textinput.New()
	histFilterIn.Prompt = "┃ "
	histFilterIn.Placeholder = "filter chats by name"
	histFilterIn.CharLimit = 128
	histRenameIn := textinput.New()
	histRenameIn.Prompt = "┃ "
	histRenameIn.Placeholder = "new name (without .json)"
	histRenameIn.CharLimit = 200
	histFindIn := textinput.New()
	histFindIn.Prompt = "┃ "
	histFindIn.Placeholder = "find text in the saved chats"
	histFindIn.CharLimit = 128
	snippetIn := textinput.New()
	snippetIn.Prompt = "┃ "
	snippetIn.Placeholder = "type a snippet, then Enter"
	snippetIn.CharLimit = 2000
	filterIn := textinput.New()
	filterIn.Prompt = "┃ "
	filterIn.Placeholder = "type to filter"
	filterIn.CharLimit = 64
	cvp := viewport.New(80, 15)
	cin := newConsoleInput()
	vp := viewport.New(80, 20)
	svp := viewport.New(80, 15)

	r, _ := glamour.NewTermRenderer(
		glamour.WithStylePath("dark"),
		glamour.WithWordWrap(70),
	)

	m := model{
		state:               stateLoading,
		textarea:            ta,
		promptInput:         pi,
		settingInputs:       sInputs,
		llamaInputs:         lInputs,
		hfTokenInput:        newHFTokenInput(),
		pullInputs:          pInputs,
		fileInput:           fi,
		hostInput:           hi,
		backend:             backend,
		keyInputs:           kInputs,
		filterInput:         filterIn,
		searchInput:         searchIn,
		historyFilterIn:     histFilterIn,
		historyRenameIn:     histRenameIn,
		historyFindIn:       histFindIn,
		snippetIn:           snippetIn,
		expInput:            newExplorerInput(),
		consoleVP:           cvp,
		consoleIn:           cin,
		snappedMsg:          -1,
		host:                host,
		viewport:            vp,
		selectVP:            svp,
		focusMode:           "textarea",
		selectedMsg:         -1,
		autoScroll:          true,
		systemPrompt:        cfg.SystemPrompt,
		config:              cfg,
		swapIndex:           -1,
		liveBuilder:         &strings.Builder{},
		liveThinkingBuilder: &strings.Builder{},
		showThinking:        true,
		renderer:            r,
		ollamaCmd:           ollamaCmd,
		ollamaMissing:       ollamaMissing,
		vulkanAtStart:       cfg.Vulkan,
		hf:                  newHFSession(),
	}

	if *consoleFlag {
		m.openConsole()
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Printf("Error: %v\n", err)
		os.Exit(1)
	}
}
