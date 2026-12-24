package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// --- Settings validators for llama.cpp ---
//
// These keep llama.cpp configuration separate from Ollama's. A blank value
// means "use the default".

// validateLlamaDir checks a model folder. A missing folder is an error here;
// the caller may offer to create it. It returns the cleaned path ("" = default).
func validateLlamaDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	dir = expandHome(dir)
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("use an absolute path, or ~ for your home folder")
	}
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("the folder does not exist")
		}
		return "", fmt.Errorf("the folder cannot be read")
	}
	if !info.IsDir() {
		return "", fmt.Errorf("that path is not a folder")
	}
	return filepath.Clean(dir), nil
}

// validateLlamaServer checks an explicit llama-server path. Blank is allowed
// and means "find it in PATH".
func validateLlamaServer(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	path = expandHome(path)
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("use an absolute path, or leave it blank to use PATH")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("the file does not exist")
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("the file is not executable")
	}
	return filepath.Clean(path), nil
}

// llmacppPortUsable reports why a port cannot be used, or nil.
func llamaCppPortUsable(port int, cfg Config) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("the port must be a whole number from 1 to 65535")
	}
	// A server we already run on this port is fine.
	if llamacppPort(cfg) == port && llamacppReachable(cfg) {
		return nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("the port is already in use")
	}
	ln.Close()
	return nil
}

// validateLlamaCtx checks the context size. 0 means the server default.
func validateLlamaCtx(n int) error {
	if n == 0 {
		return nil
	}
	if n < 512 {
		return fmt.Errorf("context tokens must be 0 (server default) or 512 or more")
	}
	if n > 16_000_000 {
		return fmt.Errorf("context tokens look too large")
	}
	return nil
}

// validateLlamaGPULayers checks -ngl. 0 means CPU only.
func validateLlamaGPULayers(n int) error {
	if n < 0 {
		return fmt.Errorf("GPU layers must be 0 (CPU only) or more")
	}
	return nil
}
