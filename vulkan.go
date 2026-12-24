package main

// Optional Vulkan acceleration for a local Ollama server.
//
// Ollama reads OLLAMA_VULKAN only when its server process starts. This file
// stores the user's preference, checks the computer where it can, and reports
// clearly what is known and what is not. It never changes a running server.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	vulkanUsage             = "Usage: :vulkan on|off"
	vulkanMissingRuntime    = "Vulkan could not be detected. Install the appropriate Vulkan runtime and GPU driver before enabling acceleration."
	vulkanMissingTool       = "`vulkaninfo` is unavailable. Full Vulkan diagnostics could not be performed. This does not necessarily mean Vulkan is missing."
	vulkanNoDevice          = "No usable Vulkan device was detected. Check your GPU driver and Vulkan installation."
	vulkanUnsupportedOllama = "The current Ollama installation does not appear to support Vulkan acceleration. Check your Ollama build and backend compatibility."
	vulkanUnknownOllama     = "Vulkan availability could not be verified. The preference was saved, but successful acceleration has not been confirmed."
	vulkanConfirmed         = "Vulkan support was detected on this computer."
)

// vulkanDiagnostics is what the checks found. "Available" means the hardware
// checks passed. "Verified" also needs a known, compatible Ollama build.
type vulkanDiagnostics struct {
	Status              string   `json:"status"` // available, unavailable, unverified
	RuntimeAvailable    bool     `json:"runtime_available"`
	RuntimeDetail       string   `json:"runtime_detail,omitempty"`
	DiagnosticTool      bool     `json:"diagnostic_tool_available"`
	DiagnosticToolName  string   `json:"diagnostic_tool,omitempty"`
	DeviceDetected      bool     `json:"device_detected"`
	DeviceDetail        string   `json:"device_detail,omitempty"`
	OllamaCompatibility string   `json:"ollama_compatibility"` // compatible, unsupported, unknown
	OllamaDetail        string   `json:"ollama_detail,omitempty"`
	Available           bool     `json:"available"`
	Verified            bool     `json:"verified"`
	Warnings            []string `json:"warnings,omitempty"`
	Error               string   `json:"error,omitempty"`
}

// The probes are variables so tests can use mocked results. Unit tests must
// never need a real Vulkan device.
var (
	vulkanRuntimeProbe = detectVulkanRuntime
	vulkanToolProbe    = exec.LookPath
	vulkanInfoProbe    = runVulkanInfo
	vulkanOllamaProbe  = probeOllamaVulkanCompatibility
)

// vulkanEnvValue is the value Ollama expects for OLLAMA_VULKAN.
func vulkanEnvValue(enabled bool) string {
	if enabled {
		return "1"
	}
	return "0"
}

// ollamaServeCommand starts `ollama serve` with the saved Vulkan preference.
// The setting reaches the real server process, not a fake API request.
func ollamaServeCommand(path string, cfg Config) *exec.Cmd {
	cmd := exec.Command(path, "serve")
	cmd.Env = append(os.Environ(), "OLLAMA_VULKAN="+vulkanEnvValue(cfg.Vulkan))
	return cmd
}

// detectVulkanRuntime looks for the Vulkan loader or its ICD configuration.
// It only reads files; it never installs anything.
func detectVulkanRuntime() (bool, string) {
	var libs []string
	var icdDirs []string
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		libs = []string{filepath.Join(root, "System32", "vulkan-1.dll")}
	case "darwin":
		libs = []string{"/usr/local/lib/libvulkan.dylib", "/opt/homebrew/lib/libvulkan.dylib", "/usr/local/lib/libvulkan.1.dylib"}
		icdDirs = []string{"/usr/local/share/vulkan/icd.d", "/opt/homebrew/share/vulkan/icd.d"}
	case "linux":
		libs = []string{
			"/usr/lib/x86_64-linux-gnu/libvulkan.so.1",
			"/usr/lib/aarch64-linux-gnu/libvulkan.so.1",
			"/usr/lib/libvulkan.so.1",
			"/usr/lib/libvulkan.so",
			"/usr/local/lib/libvulkan.so.1",
			"/usr/local/lib/libvulkan.so",
		}
		icdDirs = []string{"/usr/share/vulkan/icd.d", "/etc/vulkan/icd.d", "/usr/local/share/vulkan/icd.d"}
	default: // FreeBSD, OpenBSD and NetBSD
		libs = []string{"/usr/local/lib/libvulkan.so", "/usr/local/lib/libvulkan.so.1", "/usr/lib/libvulkan.so"}
		icdDirs = []string{"/usr/local/share/vulkan/icd.d", "/usr/local/etc/vulkan/icd.d", "/etc/vulkan/icd.d"}
	}
	for _, dir := range icdDirs {
		matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if len(matches) > 0 {
			return true, matches[0]
		}
	}
	for _, path := range libs {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return true, path
		}
	}
	return false, "Vulkan loader or ICD configuration was not found"
}

// runVulkanInfo uses the system diagnostic utility when it is installed.
func runVulkanInfo(path string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--summary").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return false, text, err
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "devicename") || strings.Contains(lower, "gpu") {
		return true, "vulkaninfo found a Vulkan device", nil
	}
	return false, "vulkaninfo found no usable Vulkan device", nil
}

// probeOllamaVulkanCompatibility reports only what can be supported. Ollama
// does not expose its active backend over the HTTP API, so the version alone
// cannot prove Vulkan support.
func probeOllamaVulkanCompatibility(version string) (string, string) {
	if strings.TrimSpace(version) == "" {
		return "unknown", "The Ollama version is unknown, so backend compatibility could not be checked."
	}
	return "unknown", "Ollama does not report its active backend over the API. Check that your Ollama build includes Vulkan support."
}

// checkVulkanDiagnostics collects the checks in one place. Missing tools give
// a warning, not a false hard failure.
func checkVulkanDiagnostics(ollamaVersion string, ollamaErr error) vulkanDiagnostics {
	var d vulkanDiagnostics
	d.RuntimeAvailable, d.RuntimeDetail = vulkanRuntimeProbe()
	if !d.RuntimeAvailable {
		d.Status = "unavailable"
		d.Error = vulkanMissingRuntime
	} else {
		path, err := vulkanToolProbe("vulkaninfo")
		if err != nil {
			d.Status = "unverified"
			d.Warnings = append(d.Warnings, vulkanMissingTool)
		} else {
			d.DiagnosticTool = true
			d.DiagnosticToolName = path
			ok, detail, err := vulkanInfoProbe(path)
			d.DeviceDetected = ok
			d.DeviceDetail = detail
			if err != nil {
				d.Status = "unverified"
				d.Warnings = append(d.Warnings, fmt.Sprintf("`vulkaninfo` could not complete the check: %v", err))
			} else if !ok {
				d.Status = "unavailable"
				d.Error = vulkanNoDevice
			} else {
				d.Status = "available"
				d.Available = true
			}
		}
	}

	if ollamaErr != nil {
		d.OllamaCompatibility = "unknown"
		d.OllamaDetail = "The Ollama server could not be checked: " + ollamaErr.Error()
	} else {
		d.OllamaCompatibility, d.OllamaDetail = vulkanOllamaProbe(ollamaVersion)
	}
	switch d.OllamaCompatibility {
	case "unsupported":
		if d.Error == "" {
			d.Status = "unavailable"
			d.Error = vulkanUnsupportedOllama
		} else {
			d.Warnings = append(d.Warnings, vulkanUnsupportedOllama)
		}
	case "compatible":
		d.Verified = d.Available
	case "unknown":
		d.Warnings = append(d.Warnings, vulkanUnknownOllama)
	}

	if d.Available && d.Error == "" && d.Status == "available" && d.OllamaCompatibility == "compatible" {
		d.Verified = true
	}
	return d
}

// vulkanRestartRequired says whether the saved preference differs from what
// this run started. An external server can never be restarted by us.
func (m *model) consoleVulkan(arg string) {
	enabled := m.config.Vulkan
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "on":
		enabled = true
	case "off":
		enabled = false
	case "":
	case "maybe", "enable", "disable", "yes", "no", "1", "0":
		m.consolePrint(vulkanUsage)
		return
	default:
		m.consolePrint(vulkanUsage)
		return
	}

	if strings.TrimSpace(arg) == "" {
		restart := vulkanRestartRequired(m.config.Vulkan, m.vulkanAtStart)
		state := "off"
		if m.config.Vulkan {
			state = "on"
		}
		lines := []string{"Vulkan: " + state + " (OLLAMA_VULKAN=" + vulkanEnvValue(m.config.Vulkan) + ")"}
		if restart {
			lines = append(lines, "Restart the Ollama server for the saved setting to take effect.")
		}
		if m.config.Vulkan {
			d := checkVulkanDiagnostics(m.ollamaVersion, m.ollamaVersionErr)
			lines = append(lines, vulkanDiagnosticLines(d, true)...)
		}
		m.consolePrint(lines...)
		return
	}

	changed := enabled != m.config.Vulkan
	m.config.Vulkan = enabled
	saveConfig(m.config)

	lines := []string{}
	if enabled {
		lines = append(lines, "Vulkan acceleration enabled. Restart the Ollama server for the setting to take effect.")
	} else {
		lines = append(lines, "Vulkan acceleration disabled. Restart the Ollama server for the setting to take effect.")
	}
	if !changed {
		lines = append(lines, "The preference was already "+map[bool]string{true: "on", false: "off"}[enabled]+".")
	}
	if enabled {
		d := checkVulkanDiagnostics(m.ollamaVersion, m.ollamaVersionErr)
		lines = append(lines, vulkanDiagnosticLines(d, true)...)
	}
	if m.ollamaCmd == nil {
		lines = append(lines, "ollama-tui did not start this Ollama server. Set OLLAMA_VULKAN="+vulkanEnvValue(enabled)+" and restart it yourself; ollama-tui cannot confirm its live configuration.")
	}
	m.consolePrint(lines...)
}

func vulkanRestartRequired(enabled, atStart bool) bool {
	// Both a server we started and an external server need a restart after a
	// preference change. For an external server we cannot do it ourselves.
	return enabled != atStart
}

// vulkanDiagnosticLines turns a diagnostic result into console text.
func vulkanDiagnosticLines(d vulkanDiagnostics, enabled bool) []string {
	var lines []string
	if enabled {
		switch d.Status {
		case "available":
			lines = append(lines, vulkanConfirmed)
		case "unverified":
			if d.Error == "" {
				lines = append(lines, vulkanUnknownOllama)
			}
		}
	}
	if d.Error != "" {
		lines = append(lines, "✗ "+d.Error)
	}
	for _, w := range d.Warnings {
		lines = append(lines, "! "+w)
	}
	if d.OllamaDetail != "" && d.OllamaCompatibility == "unknown" && enabled {
		lines = append(lines, "  "+d.OllamaDetail)
	}
	return lines
}
