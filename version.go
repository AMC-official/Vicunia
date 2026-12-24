package main

// Version is the Vicunia release version. It is the single source of truth:
// -ldflags "-X main.Version=..." can override it at build time.
var Version = "2.1.0"

// versionOutput is the text printed by --version. The command name stays
// "ollama-tui" so existing scripts that call it keep working.
func versionOutput() string {
	return "ollama-tui " + Version + " (" + appName + ")"
}
