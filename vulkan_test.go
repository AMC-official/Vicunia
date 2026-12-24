package main

import (
	"fmt"
	"strings"
	"testing"
)

// mockVulkan replaces the real checks with fixed results for one test.
func mockVulkan(t *testing.T, runtimeOK, toolOK, deviceOK bool, compat string, infoErr error) {
	t.Helper()
	oldRuntime, oldTool, oldInfo, oldOllama := vulkanRuntimeProbe, vulkanToolProbe, vulkanInfoProbe, vulkanOllamaProbe
	vulkanRuntimeProbe = func() (bool, string) {
		if !runtimeOK {
			return false, "test: loader missing"
		}
		return true, "test: loader found"
	}
	vulkanToolProbe = func(string) (string, error) {
		if !toolOK {
			return "", fmt.Errorf("not found")
		}
		return "/usr/bin/vulkaninfo", nil
	}
	vulkanInfoProbe = func(string) (bool, string, error) {
		if infoErr != nil {
			return false, "", infoErr
		}
		if !deviceOK {
			return false, "test: no device", nil
		}
		return true, "test: device found", nil
	}
	vulkanOllamaProbe = func(string) (string, string) {
		return compat, "test: " + compat
	}
	t.Cleanup(func() {
		vulkanRuntimeProbe, vulkanToolProbe, vulkanInfoProbe, vulkanOllamaProbe = oldRuntime, oldTool, oldInfo, oldOllama
	})
}

func TestVulkanDiagnosticsMissingRuntime(t *testing.T) {
	mockVulkan(t, false, false, false, "unknown", nil)
	d := checkVulkanDiagnostics("0.5.0", nil)
	if d.Error != vulkanMissingRuntime || d.Available || d.Status != "unavailable" {
		t.Fatalf("missing runtime diagnostic = %+v", d)
	}
}

func TestVulkanDiagnosticsMissingToolIsWarning(t *testing.T) {
	mockVulkan(t, true, false, false, "unknown", nil)
	d := checkVulkanDiagnostics("0.5.0", nil)
	if d.Error != "" || d.Available || d.Status != "unverified" {
		t.Fatalf("missing tool must not be a hard failure: %+v", d)
	}
	if !strings.Contains(strings.Join(d.Warnings, "\n"), "vulkaninfo") {
		t.Fatalf("missing tool warning = %+v", d.Warnings)
	}
}

func TestVulkanDiagnosticsNoDevice(t *testing.T) {
	mockVulkan(t, true, true, false, "unknown", nil)
	d := checkVulkanDiagnostics("0.5.0", nil)
	if d.Error != vulkanNoDevice || d.Available || d.Status != "unavailable" {
		t.Fatalf("no device diagnostic = %+v", d)
	}
}

func TestVulkanDiagnosticsUnknownOllama(t *testing.T) {
	mockVulkan(t, true, true, true, "unknown", nil)
	d := checkVulkanDiagnostics("0.5.0", nil)
	if d.OllamaCompatibility != "unknown" || d.Verified || !d.Available {
		t.Fatalf("unknown compatibility = %+v", d)
	}
	if !strings.Contains(strings.Join(d.Warnings, "\n"), "not been confirmed") {
		t.Fatalf("unknown compatibility must warn: %+v", d.Warnings)
	}
}

func TestVulkanDiagnosticsConfirmed(t *testing.T) {
	mockVulkan(t, true, true, true, "compatible", nil)
	d := checkVulkanDiagnostics("0.5.0", nil)
	if !d.Available || !d.Verified || d.Error != "" || d.Status != "available" {
		t.Fatalf("confirmed diagnostic = %+v", d)
	}
}

func TestConsoleVulkan(t *testing.T) {
	isolate(t)
	mockVulkan(t, true, true, true, "unknown", nil)
	m := model{}

	m.consoleVulkan("")
	if !strings.Contains(lastLine(m), "Vulkan: off") {
		t.Fatalf("default state = %q", lastLine(m))
	}
	if m.config.Vulkan {
		t.Fatal("Vulkan must default to off")
	}

	m.consoleVulkan("maybe")
	if !strings.Contains(lastLine(m), "Usage: :vulkan on|off") || m.config.Vulkan {
		t.Fatalf("invalid argument changed state: %q %+v", lastLine(m), m.config)
	}

	m.consoleVulkan("on")
	if !m.config.Vulkan || !strings.Contains(strings.Join(m.consoleLines, "\n"), "Restart the Ollama server") {
		t.Fatalf(":vulkan on = %q config=%+v", strings.Join(m.consoleLines, "\n"), m.config)
	}
	if cfg := loadConfig(); !cfg.Vulkan {
		t.Fatal("enabled preference was not saved")
	}

	m.consoleVulkan("off")
	out := strings.Join(m.consoleLines, "\n")
	if m.config.Vulkan || !strings.Contains(out, "disabled") {
		t.Fatalf(":vulkan off = %q", lastLine(m))
	}
	if cfg := loadConfig(); cfg.Vulkan {
		t.Fatal("disabled preference was not saved")
	}
}

func TestOllamaServeCommandUsesVulkanEnv(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		want    string
	}{{true, "OLLAMA_VULKAN=1"}, {false, "OLLAMA_VULKAN=0"}} {
		cmd := ollamaServeCommand("ollama", Config{Vulkan: tc.enabled})
		found := false
		for _, env := range cmd.Env {
			if env == tc.want {
				found = true
			}
		}
		if !found {
			t.Errorf("enabled=%v: %s not in the server environment", tc.enabled, tc.want)
		}
	}
}
