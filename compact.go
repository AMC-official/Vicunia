package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// --- Compact a chat that fills the context window ---
//
// Every reply carries the whole talk, so a long chat costs more tokens each
// time, until the model starts to drop the oldest text or the server refuses
// the request. :compact asks the model to sum up the older part of the talk,
// keeps the last few messages as they are, and puts the summary in front of
// them. Nothing is sent anywhere new: the summary request goes to the same
// backend as the replies.
//
// The user asks for it (nothing happens on its own), and when the window is
// nearly full the app says so once, in a note under the chat.

const (
	compactKeepDefault = 6    // messages kept unchanged at the end of the chat
	compactHintPercent = 85   // context fill that earns the one-time hint
	compactMaxChars    = 4000 // limit for the summary request's input
)

// compactPrompt tells the model what the summary is for.
const compactPrompt = `Sum up the chat below in a few short paragraphs. Keep the facts, names,
numbers, code and decisions that later messages depend on. Write only the
summary, with no greeting and no offer to help.`

// compactDoneMsg is the answer of a compaction.
type compactDoneMsg struct {
	summary string
	keep    int
	count   int // messages the summary replaces
	err     string
}

// contextPercent is how full the context window looks right now.
func (m model) contextPercent() float64 {
	_, percent, _ := m.tokenMeter()
	return percent
}

// compactTranscript writes the older messages as plain text for the summary
// request. App notes are left out; they are not part of the talk.
func compactTranscript(msgs []ChatMessage) string {
	var b strings.Builder
	for _, msg := range msgs {
		switch msg.Role {
		case "You":
			fmt.Fprintf(&b, "User: %s\n\n", msg.Content)
		case "AI":
			fmt.Fprintf(&b, "Assistant: %s\n\n", msg.Content)
		case "Tool":
			fmt.Fprintf(&b, "[tool %s answered: %s]\n\n", msg.ToolName, shorten(msg.Content, 400))
		}
	}
	text := b.String()
	if r := []rune(text); len(r) > compactMaxChars {
		// Keep the start and the end: the question and the latest answers.
		half := compactMaxChars / 2
		text = string(r[:half]) + "\n\n[...cut...]\n\n" + string(r[len(r)-half:])
	}
	return text
}

// compactCmd asks the model to sum up all but the last keep messages. It
// answers with compactDoneMsg.
func (m model) compactCmd(keep int) tea.Cmd {
	n := len(m.messages)
	if keep <= 0 {
		keep = compactKeepDefault
	}
	if keep > n-2 {
		keep = n - 2
	}
	if n < 4 || keep < 1 {
		return func() tea.Msg { return compactDoneMsg{err: "the chat is too short to compact"} }
	}
	transcript := compactTranscript(m.messages[:n-keep])
	if strings.TrimSpace(transcript) == "" {
		return func() tea.Msg { return compactDoneMsg{err: "there is nothing to sum up"} }
	}
	count := n - keep
	msgs := buildChatMessages([]ChatMessage{{Role: "You", Content: compactPrompt + "\n\n" + transcript}}, m.systemPrompt, nil)

	// Everything the goroutine needs is copied here, so it never reads the
	// model while the screen moves on.
	host, modelName := m.host, m.currentModelName()
	backend := m.backend
	cfg := m.config
	cloud := m.isCloud()
	llamaCpp := m.isLlamaCpp()
	key, base := m.apiKey(), m.cloudBaseURL()
	numCtx := m.numCtxSetting()

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		ch := make(chan OllamaGenerateRes)
		switch {
		case cloud:
			go startGenerateCloud(ctx, backend, key, base, modelName, msgs, nil, buildOptions(cfg, 0), nil, ch)()
		case llamaCpp:
			go startGenerateLlamaCpp(ctx, cfg, modelName, msgs, buildOptions(cfg, 0), nil, ch)()
		default:
			go startGenerate(ctx, host, modelName, msgs, nil, buildOptions(cfg, numCtx), ollamaKeepAlive(cfg), nil, ch)()
		}
		var b strings.Builder
		for res := range ch {
			if res.Error != "" {
				return compactDoneMsg{err: res.Error}
			}
			b.WriteString(res.Response)
		}
		out := strings.TrimSpace(b.String())
		if out == "" {
			return compactDoneMsg{err: "the model sent no summary"}
		}
		return compactDoneMsg{summary: out, keep: keep, count: count}
	}
}

// applyCompact puts the summary in front of the kept messages. The summary is
// a "Summary" message: it is shown as a note and sent to the model as a system
// message, so the talk it replaces stays out of the request.
func (m *model) applyCompact(summary string, keep int) {
	n := len(m.messages)
	if keep <= 0 || keep >= n {
		return
	}
	count := n - keep
	rest := append([]ChatMessage(nil), m.messages[n-keep:]...)
	note := ChatMessage{
		Role:    "Summary",
		Content: fmt.Sprintf("Earlier part of this chat (%d messages, summed up):\n%s", count, summary),
	}
	m.messages = append([]ChatMessage{note}, rest...)
	m.renderedCache = nil
	m.cacheSigs = nil
	m.selectedMsg = -1
	m.autoScroll = true
	m.updateViewport()
	m.viewport.GotoBottom()
	m.saveSession()
}

// compactKeepFromArg reads the number of messages to keep from :compact.
func compactKeepFromArg(arg string) int {
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		return compactKeepDefault
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n < 1 {
		return compactKeepDefault
	}
	if n > 50 {
		n = 50
	}
	return n
}
