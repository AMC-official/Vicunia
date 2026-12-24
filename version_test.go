package main

import "testing"

func TestVersion(t *testing.T) {
	if Version != "2.1.0" {
		t.Fatalf("Version = %q", Version)
	}
	if versionOutput() != "ollama-tui 2.1.0 ("+appName+")" {
		t.Fatalf("versionOutput = %q", versionOutput())
	}
}
