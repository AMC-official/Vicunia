package main

import "net/http"

// Version is the app version. Release builds set it from the git tag with
// -ldflags "-X main.Version=...", so there is one source of truth.
var Version = "2.0.1"

// withVersionHeader adds X-Ollama-TUI-Version to every API response.
func withVersionHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ollama-TUI-Version", Version)
		next.ServeHTTP(w, r)
	})
}
