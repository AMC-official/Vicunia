package main

// Instant model unloading and the configurable model idle timeout.
//
// These settings only change what Ollama-TUI asks the Ollama server to do.
// They never stop the server. Both apply to the local Ollama backend only,
// and the server may be shared with other applications.

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	defaultIdleTimeoutMinutes = 5
	minIdleTimeoutMinutes     = 1
	maxIdleTimeoutMinutes     = 1440
	instantUnloadUsage        = "Usage: :instant-unload on|off"
	idleTimeoutUsage          = "Usage: :idle-timeout <minutes> (1 to 1440)"
	idleTimeoutRangeError     = "Idle timeout must be between 1 and 1440 minutes."
	// A computer with this much RAM or less gets instant unloading by default.
	lowMemoryThresholdBytes = 8 << 30
	instantUnloadShareNote  = "Instant unload changes the shared Ollama server, so other applications that use it are affected too."
)

// idleTimeoutMinutes is the saved timeout, or the default when unset. A stored
// value outside the allowed range is clamped, so a hand-edited config file
// cannot produce a request Ollama would reject.
func idleTimeoutMinutes(cfg Config) int {
	n := cfg.ModelIdleTimeoutMinutes
	switch {
	case n == 0:
		return defaultIdleTimeoutMinutes
	case n < minIdleTimeoutMinutes:
		return minIdleTimeoutMinutes
	case n > maxIdleTimeoutMinutes:
		return maxIdleTimeoutMinutes
	}
	return n
}

// parseTimeoutMinutes reads a whole number of minutes from text.
func parseTimeoutMinutes(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}

// validIdleTimeout reports whether n is a usable timeout in minutes.
func validIdleTimeout(n int) bool {
	return n >= minIdleTimeoutMinutes && n <= maxIdleTimeoutMinutes
}

// ollamaKeepAlive is the keep_alive value sent with Ollama requests.
func ollamaKeepAlive(cfg Config) string {
	return fmt.Sprintf("%dm", idleTimeoutMinutes(cfg))
}

// --- The automatic default ---

// The probes are variables so tests can use fixed numbers. A unit test must
// never need a real GPU or a real Ollama server.
var (
	instantUnloadMemoryProbe = probeMemoryTotals
	instantUnloadModelProbe  = probeModelSizeBytes
)

// probeMemoryTotals returns the physical RAM and the free memory a model can
// use (the bigger of free RAM and the free memory of the biggest GPU). 0 means
// "not known".
func probeMemoryTotals() (total, free int64) {
	s, _ := readSystemStats(cpuTimes{}, true)
	total = int64(s.MemTotal)
	ram := int64(0)
	if s.MemTotal > s.MemUsed {
		ram = int64(s.MemTotal - s.MemUsed)
	}
	vram := int64(0)
	for _, g := range s.GPUs {
		if g.MemTotal > g.MemUsed {
			if f := int64(g.MemTotal - g.MemUsed); f > vram {
				vram = f
			}
		}
	}
	return total, memFreeBest(ram, vram)
}

// probeModelSizeBytes asks the server for the disk size of one model. This is
// an estimate of its runtime memory use, never an exact prediction. 0 means
// the size is not known.
func probeModelSizeBytes(host, name string) int64 {
	if host == "" || name == "" || name == "(none)" {
		return 0
	}
	var tags struct {
		Models []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"models"`
	}
	if err := httpJSON("GET", host+"/api/tags", nil, &tags); err != nil {
		return 0
	}
	base := modelBaseName(name)
	for _, t := range tags.Models {
		if t.Name == name || modelBaseName(t.Name) == base {
			return t.Size
		}
	}
	return 0
}

// modelBaseName drops the ":latest" tag so "llama3" and "llama3:latest" match.
func modelBaseName(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), ":latest")
}

// instantUnloadDefault picks the automatic value from what is known about the
// computer and the model. Unknown memory numbers give Ollama's normal
// behaviour (no instant unloading).
func instantUnloadDefault(ramTotal, modelSize int64) (bool, string) {
	switch {
	case ramTotal <= 0:
		return false, "the memory of this computer is unknown, so Ollama's normal keep-alive applies"
	case ramTotal <= lowMemoryThresholdBytes:
		return true, fmt.Sprintf("this computer has only %s of RAM", humanBytes(ramTotal))
	case modelSize > 0 && modelSize*2 >= ramTotal:
		return true, fmt.Sprintf("the model is %s and the computer has %s of RAM", humanBytes(modelSize), humanBytes(ramTotal))
	}
	return false, "no memory pressure was detected"
}

type instantUnloadCacheEntry struct {
	key  string
	on   bool
	why  string
	when time.Time
}

var (
	instantUnloadCacheMu  sync.Mutex
	instantUnloadCacheVal instantUnloadCacheEntry
	instantUnloadCacheTTL = 3 * time.Second
)

// resetInstantUnloadCache forgets the cached automatic answer. Tests and
// settings changes call it so the next read probes again.
func resetInstantUnloadCache() {
	instantUnloadCacheMu.Lock()
	instantUnloadCacheVal = instantUnloadCacheEntry{}
	instantUnloadCacheMu.Unlock()
}

// autoInstantUnload calculates the automatic default for one model and caches
// it briefly: the UI asks for it on every redraw, and the probes cost time.
func autoInstantUnload(host, name string) (bool, string) {
	key := host + "|" + name
	instantUnloadCacheMu.Lock()
	if instantUnloadCacheVal.key == key && time.Since(instantUnloadCacheVal.when) < instantUnloadCacheTTL {
		entry := instantUnloadCacheVal
		instantUnloadCacheMu.Unlock()
		return entry.on, entry.why
	}
	instantUnloadCacheMu.Unlock()

	ramTotal, _ := instantUnloadMemoryProbe()
	size := int64(0)
	if host != "" {
		size = instantUnloadModelProbe(host, name)
	}
	on, why := instantUnloadDefault(ramTotal, size)

	instantUnloadCacheMu.Lock()
	instantUnloadCacheVal = instantUnloadCacheEntry{key: key, on: on, why: why, when: time.Now()}
	instantUnloadCacheMu.Unlock()
	return on, why
}

// instantUnloadState reports the effective setting, whether it came from the
// automatic default, and the reason a user can read.
func (m model) instantUnloadState() (on, auto bool, reason string) {
	if m.config.InstantUnload != nil {
		if *m.config.InstantUnload {
			return true, false, "set by you"
		}
		return false, false, "set by you"
	}
	if m.isCloud() {
		return false, true, "cloud backends do not keep models in Ollama"
	}
	on, why := autoInstantUnload(m.host, m.currentModelName())
	return on, true, why
}

// onOffText is "on" or "off".
func onOffText(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// instantUnloadText is the state as shown in the settings and the summary.
func instantUnloadText(on, auto bool) string {
	if auto {
		return onOffText(on) + " (automatic)"
	}
	return onOffText(on) + " (manual)"
}

// --- Unloading one model ---

// modelLoaded reports whether the server has this model in memory.
func modelLoaded(list []runningModel, name string) bool {
	base := modelBaseName(name)
	for _, r := range list {
		if r.Name == name || modelBaseName(r.Name) == base {
			return true
		}
	}
	return false
}

// unloadModelNow frees one model from the Ollama server. It reports what
// happened; a failure never blocks the new model. ok is false only when the
// unload was asked for and failed.
func unloadModelNow(host, name string) (detail string, ok bool) {
	loaded, err := listRunning(host)
	if err != nil {
		return "could not ask Ollama which models are loaded: " + err.Error(), false
	}
	if !modelLoaded(loaded, name) {
		return "it was not loaded in memory", true
	}
	body := map[string]interface{}{"model": name, "prompt": "", "keep_alive": 0, "stream": false}
	if err := httpJSON("POST", host+"/api/generate", body, nil); err != nil {
		return err.Error(), false
	}
	return "", true
}

// instantUnloadMsg is the result of an unload that ran in the background.
type instantUnloadMsg struct {
	model  string
	detail string
	ok     bool
}

func unloadModelCmd(host, name string) tea.Cmd {
	return func() tea.Msg {
		detail, ok := unloadModelNow(host, name)
		return instantUnloadMsg{model: name, detail: detail, ok: ok}
	}
}

// modelSwitchUnload prepares the unload of the model the user leaves. It
// returns nil when instant unloading does not apply: same model, no model,
// a cloud backend, or the setting is off. An active reply is never
// interrupted; the unload waits until it is done.
func (m *model) modelSwitchUnload(prev, next string) tea.Cmd {
	if m.isLlamaCpp() {
		// llama.cpp keeps one model in memory: a switch stops its server,
		// but never during a reply.
		if prev == "" || prev == "(none)" || prev == next || m.isThinking {
			return nil
		}
		return stopLlamaModelCmd("")
	}
	if m.isCloud() || prev == "" || prev == "(none)" || prev == next {
		return nil
	}
	on, _, _ := m.instantUnloadState()
	if !on {
		return nil
	}
	if m.isThinking || m.ccChan != nil {
		m.unloadAfterReply = prev
		return nil
	}
	return unloadModelCmd(m.host, prev)
}

// takeDeferredUnload returns the unload that waited for a reply to finish.
func (m *model) takeDeferredUnload() tea.Cmd {
	name := m.unloadAfterReply
	m.unloadAfterReply = ""
	if name == "" {
		return nil
	}
	return unloadModelCmd(m.host, name)
}

// --- Console commands ---

// consoleInstantUnload shows or changes the instant unload preference.
func (m *model) consoleInstantUnload(arg string) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "on", "off":
		v := strings.EqualFold(strings.TrimSpace(arg), "on")
		cfg := m.config
		cfg.InstantUnload = &v
		m.config = cfg
		saveConfig(cfg)
		resetInstantUnloadCache()
		on, auto, why := m.instantUnloadState()
		m.consolePrint("✓ Saved. Instant unload: " + instantUnloadText(on, auto) + " (" + why + ").")
		m.consolePrint("  " + instantUnloadShareNote)
	case "":
		on, auto, why := m.instantUnloadState()
		m.consolePrint("Instant unload: " + instantUnloadText(on, auto))
		m.consolePrint("  Why: " + why + ".")
		m.consolePrint("  " + instantUnloadShareNote)
		m.consolePrint("  Use :instant-unload on|off to set it yourself.")
	default:
		m.consolePrint(instantUnloadUsage)
	}
}

// consoleIdleTimeout shows or changes the model idle timeout in minutes.
func (m *model) consoleIdleTimeout(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.consolePrint(fmt.Sprintf("Model idle timeout: %d minutes (Ollama keeps a model loaded this long after its last request).", idleTimeoutMinutes(m.config)))
		m.consolePrint(fmt.Sprintf("  Use :idle-timeout <minutes> to change it (%d to %d).", minIdleTimeoutMinutes, maxIdleTimeoutMinutes))
		return
	}
	n, err := parseTimeoutMinutes(arg)
	if err != nil || !validIdleTimeout(n) {
		m.consolePrint("✗ " + idleTimeoutRangeError)
		return
	}
	cfg := m.config
	cfg.ModelIdleTimeoutMinutes = n
	m.config = cfg
	saveConfig(cfg)
	m.consolePrint(fmt.Sprintf("✓ Saved. Ollama now keeps a model loaded for %d minutes after its last request.", n))
}
