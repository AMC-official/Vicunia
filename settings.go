package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// --- Settings (system prompt + sampling options) ---

// numCtxSetting is the user's context-size setting, capped to what the current
// model supports. 0 means "not set": Ollama uses its own default.
func (m model) numCtxSetting() int {
	if m.isCloud() {
		return 0 // cloud models have their own limits; num_ctx is an Ollama setting
	}
	n := m.config.NumCtx
	if n <= 0 {
		return 0
	}
	if m.modelMaxCtx > 0 && n > m.modelMaxCtx {
		n = m.modelMaxCtx
	}
	return n
}

// effectiveCtx is what the context meter divides by.
func (m model) effectiveCtx() int {
	if m.isCloud() {
		if m.modelMaxCtx > 0 {
			return m.modelMaxCtx
		}
		return 128000
	}
	if n := m.numCtxSetting(); n > 0 {
		return n
	}
	return contextWindowTokens
}

// buildOptions turns the saved settings into Ollama's "options" object.
// Anything left blank is not sent, so the model's own default applies.
func buildOptions(cfg Config, numCtx int) map[string]interface{} {
	opts := map[string]interface{}{}
	if cfg.Temperature != nil {
		opts["temperature"] = *cfg.Temperature
	}
	if cfg.TopP != nil {
		opts["top_p"] = *cfg.TopP
	}
	if cfg.TopK != nil {
		opts["top_k"] = *cfg.TopK
	}
	if numCtx > 0 {
		opts["num_ctx"] = numCtx
	}
	if len(opts) == 0 {
		return nil
	}
	return opts
}

func formatFloat(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(*f, 'f', -1, 64)
}

// settingsFocusCount is the number of keyboard stops on the Settings screen:
// system prompt, four sampling fields, instant unload, idle timeout, five
// llama.cpp fields and the Hugging Face token.
const settingsFocusCount = 13

// lastSettingFocus is the stop where Enter saves instead of moving on.
const lastSettingFocus = settingsFocusCount - 1

// settingInputIndex maps a focus stop to its text field, or -1 when the stop
// is not a field (the system prompt and the instant unload toggle).
func settingInputIndex(focus int) int {
	switch {
	case focus >= 1 && focus <= 4:
		return focus - 1
	case focus == 6:
		return 4 // model idle timeout
	}
	return -1
}

// llamaInputIndex maps a focus stop to one of the llama.cpp fields, or -1.
func llamaInputIndex(focus int) int {
	if focus >= 7 && focus <= 11 {
		return focus - 7
	}
	return -1
}

// openSettings fills the form from the saved config and shows it.
func (m *model) openSettings() {
	m.promptInput.SetValue(m.systemPrompt)
	vals := [5]string{formatFloat(m.config.Temperature), formatFloat(m.config.TopP), "", "", strconv.Itoa(idleTimeoutMinutes(m.config))}
	if m.config.TopK != nil {
		vals[2] = strconv.Itoa(*m.config.TopK)
	}
	if m.config.NumCtx > 0 {
		vals[3] = strconv.Itoa(m.config.NumCtx)
	}
	for i := range m.settingInputs {
		m.settingInputs[i].SetValue(vals[i])
	}
	llamaVals := [5]string{m.config.LlamaCppModelsDir, m.config.LlamaCppServerPath}
	if m.config.LlamaCppPort > 0 {
		llamaVals[2] = strconv.Itoa(m.config.LlamaCppPort)
	}
	if m.config.LlamaCppCtx > 0 {
		llamaVals[3] = strconv.Itoa(m.config.LlamaCppCtx)
	}
	if m.config.LlamaCppGPULayers > 0 {
		llamaVals[4] = strconv.Itoa(m.config.LlamaCppGPULayers)
	}
	for i := range m.llamaInputs {
		m.llamaInputs[i].SetValue(llamaVals[i])
	}
	m.hfTokenInput.SetValue("")
	m.hfTokenClear = false
	m.settingsScroll = 0
	m.instantUnloadDraft = m.config.InstantUnload
	resetInstantUnloadCache()
	m.settingFocus = 0
	m.focusSetting()
	m.state = stateSettings
}

// toggleInstantUnload cycles the draft through automatic, on and off.
func (m *model) toggleInstantUnload() {
	switch {
	case m.instantUnloadDraft == nil:
		on := true
		m.instantUnloadDraft = &on
	case *m.instantUnloadDraft:
		off := false
		m.instantUnloadDraft = &off
	default:
		m.instantUnloadDraft = nil
	}
}

// focusSetting gives the keyboard to the field m.settingFocus points at.
func (m *model) focusSetting() {
	m.promptInput.Blur()
	for i := range m.settingInputs {
		m.settingInputs[i].Blur()
	}
	for i := range m.llamaInputs {
		m.llamaInputs[i].Blur()
	}
	m.hfTokenInput.Blur()
	switch {
	case m.settingFocus == 0:
		m.promptInput.Focus()
	case settingInputIndex(m.settingFocus) >= 0:
		m.settingInputs[settingInputIndex(m.settingFocus)].Focus()
	case llamaInputIndex(m.settingFocus) >= 0:
		m.llamaInputs[llamaInputIndex(m.settingFocus)].Focus()
	case m.settingFocus == 12:
		m.hfTokenInput.Focus()
	}
}

func (m *model) closeSettings() {
	m.promptInput.Blur()
	for i := range m.settingInputs {
		m.settingInputs[i].Blur()
	}
	for i := range m.llamaInputs {
		m.llamaInputs[i].Blur()
	}
	m.hfTokenInput.Blur()
	m.state = stateChat
	m.focusMode = "list"
}

// saveSettings validates the form. On a problem it stays on the screen and
// says why; otherwise it stores and saves everything.
func (m *model) saveSettings() tea.Cmd {
	cfg := m.config
	cfg.SystemPrompt = strings.TrimSpace(m.promptInput.Value())

	fail := func(msg string) tea.Cmd {
		m.statusMsg = "Not saved: " + msg
		m.statusIsError = true
		return clearStatusCmd(6 * time.Second)
	}

	if s := strings.TrimSpace(m.settingInputs[0].Value()); s == "" {
		cfg.Temperature = nil
	} else {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 || v > 2 {
			return fail("temperature must be a number from 0 to 2")
		}
		cfg.Temperature = &v
	}

	if s := strings.TrimSpace(m.settingInputs[1].Value()); s == "" {
		cfg.TopP = nil
	} else {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 || v > 1 {
			return fail("top P must be a number from 0 to 1")
		}
		cfg.TopP = &v
	}

	if s := strings.TrimSpace(m.settingInputs[2].Value()); s == "" {
		cfg.TopK = nil
	} else {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			return fail("top K must be a whole number, 1 or more")
		}
		cfg.TopK = &v
	}

	if s := strings.TrimSpace(m.settingInputs[3].Value()); s == "" {
		cfg.NumCtx = 0
	} else {
		v, err := strconv.Atoi(s)
		if err != nil || v < 512 {
			return fail("context tokens must be a whole number, 512 or more")
		}
		if m.modelMaxCtx > 0 && v > m.modelMaxCtx {
			return fail(fmt.Sprintf("this model supports at most %d context tokens", m.modelMaxCtx))
		}
		cfg.NumCtx = v
	}

	if s := strings.TrimSpace(m.settingInputs[4].Value()); s == "" {
		cfg.ModelIdleTimeoutMinutes = 0 // the default
	} else {
		v, err := parseTimeoutMinutes(s)
		if err != nil || !validIdleTimeout(v) {
			return fail(idleTimeoutRangeError)
		}
		cfg.ModelIdleTimeoutMinutes = v
	}
	// llama.cpp settings. They are separate from Ollama's settings, so a
	// change here never alters an Ollama value.
	if dir, err := validateLlamaDir(m.llamaInputs[0].Value()); err != nil {
		return fail("llama.cpp model folder: " + err.Error())
	} else {
		cfg.LlamaCppModelsDir = dir
	}
	if path, err := validateLlamaServer(m.llamaInputs[1].Value()); err != nil {
		return fail("llama-server: " + err.Error())
	} else {
		cfg.LlamaCppServerPath = path
	}
	cfg.LlamaCppPort = 0
	if s := strings.TrimSpace(m.llamaInputs[2].Value()); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return fail("llama.cpp port must be a whole number")
		}
		if err := llamaCppPortUsable(v, cfg); err != nil {
			return fail("llama.cpp port: " + err.Error())
		}
		cfg.LlamaCppPort = v
	}
	cfg.LlamaCppCtx = 0
	if s := strings.TrimSpace(m.llamaInputs[3].Value()); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return fail("llama.cpp context must be a whole number")
		}
		if err := validateLlamaCtx(v); err != nil {
			return fail("llama.cpp context: " + err.Error())
		}
		cfg.LlamaCppCtx = v
	}
	cfg.LlamaCppGPULayers = 0
	if s := strings.TrimSpace(m.llamaInputs[4].Value()); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return fail("llama.cpp GPU layers must be a whole number")
		}
		if err := validateLlamaGPULayers(v); err != nil {
			return fail("llama.cpp GPU layers: " + err.Error())
		}
		cfg.LlamaCppGPULayers = v
	}

	// Hugging Face token: its own private file, never config.json.
	if m.hfTokenClear {
		if err := saveHFToken(""); err != nil {
			return fail("could not clear the Hugging Face token")
		}
	} else if tok := strings.TrimSpace(m.hfTokenInput.Value()); tok != "" {
		if err := saveHFToken(tok); err != nil {
			return fail("could not save the Hugging Face token: " + err.Error())
		}
	}
	m.hfTokenInput.SetValue("")
	m.hfTokenClear = false

	cfg.InstantUnload = m.instantUnloadDraft

	m.config = cfg
	m.systemPrompt = cfg.SystemPrompt
	saveConfig(cfg)
	resetInstantUnloadCache()
	m.closeSettings()
	m.statusMsg = "Settings saved."
	m.statusIsError = false
	return clearStatusCmd(5 * time.Second)
}
