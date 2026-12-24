package main

import (
	"fmt"
	"strconv"
	"strings"
)

// consoleLlamaCppDir shows or sets the llama.cpp model folder.
func (m *model) consoleLlamaCppDir(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.consolePrint("llama.cpp model folder: " + llamacppModelsDir(m.config))
		return
	}
	cfg := m.config
	cfg.LlamaCppModelsDir = expandHome(arg)
	m.config = cfg
	saveConfig(cfg)
	m.consolePrint("✓ llama.cpp model folder set to " + cfg.LlamaCppModelsDir)
}

// consoleLlamaCppServer shows or sets the llama-server binary path.
func (m *model) consoleLlamaCppServer(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		if m.config.LlamaCppServerPath == "" {
			m.consolePrint("llama-server path: from PATH (not set)")
		} else {
			m.consolePrint("llama-server path: " + m.config.LlamaCppServerPath)
		}
		return
	}
	cfg := m.config
	cfg.LlamaCppServerPath = expandHome(arg)
	m.config = cfg
	saveConfig(cfg)
	m.consolePrint("✓ llama-server path set to " + cfg.LlamaCppServerPath)
}

// consoleLlamaCppPort shows or sets the local llama.cpp server port.
func (m *model) consoleLlamaCppPort(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.consolePrint(fmt.Sprintf("llama.cpp port: %d", llamacppPort(m.config)))
		return
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 || n > 65535 {
		m.consolePrint("✗ Port must be a whole number from 1 to 65535.")
		return
	}
	cfg := m.config
	cfg.LlamaCppPort = n
	m.config = cfg
	saveConfig(cfg)
	m.consolePrint(fmt.Sprintf("✓ llama.cpp port set to %d", n))
}

// consoleLlamaCppGPU shows or sets the number of GPU layers (0 = CPU only).
func (m *model) consoleLlamaCppGPU(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.consolePrint(fmt.Sprintf("llama.cpp GPU layers: %d (0 = CPU only)", m.config.LlamaCppGPULayers))
		return
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 0 {
		m.consolePrint("✗ GPU layers must be a whole number, 0 or more.")
		return
	}
	cfg := m.config
	cfg.LlamaCppGPULayers = n
	m.config = cfg
	saveConfig(cfg)
	m.consolePrint(fmt.Sprintf("✓ llama.cpp GPU layers set to %d", n))
}

// consoleKeepGGUF shows or changes whether a verified import keeps the source.
func (m *model) consoleKeepGGUF(arg string) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	switch arg {
	case "":
		if m.config.KeepDownloadedGGUF {
			m.consolePrint("keep downloaded GGUF: on (the source file stays after a verified Ollama import)")
		} else {
			m.consolePrint("keep downloaded GGUF: off (the source file is removed after a verified Ollama import)")
		}
	case "on", "off":
		cfg := m.config
		cfg.KeepDownloadedGGUF = arg == "on"
		m.config = cfg
		saveConfig(cfg)
		m.consolePrint("✓ keep downloaded GGUF: " + arg)
	default:
		m.consolePrint("Usage: :keep-gguf on|off")
	}
}
