package main

// Vicunia is the official name of this project. The module path, binary name,
// config folder, data folder and API identifiers keep the old "ollama-tui"
// name so existing installs, scripts and configs keep working.
//
// Ollama is one supported inference backend. llama.cpp is a separate backend.
const appName = "Vicunia"

// backendLlamaCpp is the llama.cpp backend. It is local, but it is not
// Ollama: it has its own model folder, discovery and server process.
const backendLlamaCpp = "llamacpp"

// downloadSource picks which model source Ctrl+E offers.
type downloadSource int

const (
	sourceOllamaLibrary downloadSource = iota
	sourceHuggingFace
)

// isLlamaCpp reports whether the llama.cpp backend is in use.
func (m model) isLlamaCpp() bool { return m.backend == backendLlamaCpp }

// isOllama reports whether the local Ollama backend is in use. An empty
// backend means Ollama (it is the default).
func (m model) isOllama() bool { return m.backend == backendOllama || m.backend == "" }

// openAICompatible reports whether replies use the OpenAI chat-completions
// protocol (cloud providers and the local llama.cpp server).
func (m model) openAICompatible() bool { return m.isCloud() || m.isLlamaCpp() }

// openAIBase is where OpenAI-protocol requests go for the current backend.
func (m model) openAIBase() string {
	if m.isLlamaCpp() {
		return llamacppBaseURL(m.config)
	}
	return m.cloudBaseURL()
}

// canDownloadModels reports whether Ctrl+E has a model source for this backend.
func (m model) canDownloadModels() bool { return m.isOllama() || m.isLlamaCpp() }

// downloadSources lists the sources Ctrl+E offers for the active backend.
func (m model) downloadSources() []downloadSource {
	if m.isLlamaCpp() {
		return []downloadSource{sourceHuggingFace}
	}
	if m.isOllama() {
		return []downloadSource{sourceOllamaLibrary, sourceHuggingFace}
	}
	return nil
}

func downloadSourceLabel(s downloadSource) string {
	if s == sourceHuggingFace {
		return "Hugging Face"
	}
	return "Ollama Library"
}
