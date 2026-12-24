package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

// updateKeyB handles the keys of the model screen and the chat screen.
// The other screens are handled by updateKeyA (input.go): Update calls that
// one first and comes here when it reports handled=false.
// lastAnswer is the index of the newest AI reply that has text, or -1 when
// the chat has no answer yet. Alt+C copies it.
func (m model) lastAnswer() int {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "AI" && strings.TrimSpace(m.messages[i].Content) != "" {
			return i
		}
	}
	return -1
}

// lastUserIndex is the index of the newest "You" message, or -1.
func (m model) lastUserIndex() int {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "You" {
			return i
		}
	}
	return -1
}

// regenerateLast asks the last question again: the old answer and its tool
// calls are dropped. Notes the app adds with a send (a picture or file note)
// stay, so the model sees the same files again. A note about a failed
// request ("⚠️ Error: ...") is dropped with the answer: it is not part of
// the talk. It reports false when there is no question to ask again.
func (m *model) regenerateLast() bool {
	u := m.lastUserIndex()
	if u < 0 {
		return false
	}
	kept := m.messages[:u+1]
	for _, msg := range m.messages[u+1:] {
		if msg.Role == "System" && !strings.HasPrefix(msg.Content, "⚠️ Error:") {
			kept = append(kept, msg)
		}
	}
	m.messages = kept
	m.endSearch(false)
	m.selectedMsg = -1
	m.snappedMsg = -1
	m.missedNew = false
	m.renderedCache = nil
	return true
}

// editLastQuestion puts the last question back into the input box for editing.
// The old exchange is removed, so sending the edited text does not leave the
// question twice in the chat. It reports false when there is no question.
func (m *model) editLastQuestion() bool {
	u := m.lastUserIndex()
	if u < 0 {
		return false
	}
	text := m.messages[u].Content
	// Notes with the send (picture or file) did not come from the user. They
	// go with the exchange, so the edited text is sent on its own. (Keep the
	// attachments themselves: they are still open in the input box.)
	m.messages = m.messages[:u]
	m.endSearch(false)
	m.selectedMsg = -1
	m.snappedMsg = -1
	m.missedNew = false
	m.renderedCache = nil
	m.focusMode = "textarea"
	m.textarea.SetValue(text)
	m.textarea.CursorEnd()
	m.textarea.Focus()
	m.autoScroll = true
	m.updateViewport()
	return true
}

// saveModelPref stores the thinking/tools switches for the model in use, so
// they come back the same way the next time that model is picked. Other
// models keep their own choice.
func (m *model) saveModelPref() {
	if len(m.models) == 0 || m.cursor < 0 || m.cursor >= len(m.models) {
		return
	}
	name := m.models[m.cursor]
	if m.config.ModelPrefs == nil {
		m.config.ModelPrefs = make(map[string]ModelPref)
	}
	p := m.config.ModelPrefs[name]
	p.Thinking = m.useThinking
	p.Tools = m.useTools
	m.config.ModelPrefs[name] = p
	saveConfig(m.config)
}

// --- Finding text in the chat ---

// openSearch starts the find box in the chat history.
func (m *model) openSearch() {
	m.searchMode = true
	m.searchTerm = ""
	m.searchInput.SetValue("")
	m.searchInput.Focus()
	m.searchHits = nil
	m.searchPos = -1
}

// endSearch leaves the find box. Keep shows the term and its hits; without
// keep the find is cleared and the selection stays where it is.
func (m *model) endSearch(keep bool) {
	m.searchMode = false
	m.searchInput.Blur()
	if keep {
		return
	}
	m.searchTerm = ""
	m.searchInput.SetValue("")
	m.searchHits = nil
	m.searchPos = -1
}

// findInChat marks every message that holds the term and jumps to the first
// hit at or after the selected message.
func (m *model) findInChat() {
	m.searchHits = m.searchHits[:0]
	term := strings.ToLower(strings.TrimSpace(m.searchTerm))
	if term != "" {
		for i, msg := range m.messages {
			if strings.Contains(strings.ToLower(msg.Content), term) {
				m.searchHits = append(m.searchHits, i)
			}
		}
	}
	if len(m.searchHits) == 0 {
		m.searchPos = -1
		// Draw again even when nothing matches: the marks of the old term
		// are still on screen, and deleting the last letter must remove
		// them too.
		m.updateViewport()
		return
	}
	from := m.selectedMsg
	if from < 0 {
		from = 0
	}
	m.searchPos = 0
	for k, idx := range m.searchHits {
		if idx >= from {
			m.searchPos = k
			break
		}
	}
	m.jumpToHit()
}

// jumpToHit selects the marked hit and scrolls it into view.
func (m *model) jumpToHit() {
	if m.searchPos < 0 || m.searchPos >= len(m.searchHits) {
		return
	}
	i := m.searchHits[m.searchPos]
	if i < 0 || i >= len(m.messages) {
		return // the chat changed since the find
	}
	m.selectedMsg = i
	m.autoScroll = m.selectedMsg == len(m.messages)-1
	m.snappedMsg = -1 // let updateViewport scroll to the new message
	m.updateViewport()
}

// stepHit moves to the next (+1) or previous (-1) hit and wraps around.
func (m *model) stepHit(d int) {
	if len(m.searchHits) == 0 {
		return
	}
	if m.searchPos < 0 {
		m.searchPos = 0
	} else {
		m.searchPos = (m.searchPos + d + len(m.searchHits)) % len(m.searchHits)
	}
	m.jumpToHit()
}

// showSearchStatus puts the find result on the status line for a moment.
func (m *model) showSearchStatus(d time.Duration) tea.Cmd {
	m.statusMsg = m.searchStatus()
	m.statusIsError = len(m.searchHits) == 0
	return clearStatusCmd(d)
}

// searchStatus is the short line under the help: how many hits, which one.
// It is empty when no find is active.
func (m model) searchStatus() string {
	if strings.TrimSpace(m.searchTerm) == "" {
		return ""
	}
	if len(m.searchHits) == 0 {
		return "No matches for \"" + m.searchTerm + "\"."
	}
	return fmt.Sprintf("Match %d of %d for \"%s\"", m.searchPos+1, len(m.searchHits), m.searchTerm)
}

func (m model) updateKeyB(msg tea.KeyMsg, cmds []tea.Cmd) (tea.Model, tea.Cmd) {
	if m.state == stateSelectModel {
		// A delete is waiting for y/n.
		if m.deleteTarget != "" {
			switch msg.String() {
			case "y", "Y":
				name := m.deleteTarget
				m.deleteTarget = ""
				if m.isLlamaCpp() {
					return m, deleteLlamaCppModelCmd(m.config, name)
				}
				return m, deleteModel(m.host, name)
			case "n", "N", "esc":
				m.deleteTarget = ""
			}
			return m, nil
		}
		// Typing in the filter box.
		if m.filterMode {
			switch msg.String() {
			case "esc":
				m.filterMode = false
				m.filterInput.Blur()
				m.filterInput.SetValue("")
				m.filter = ""
				m.moveCursor(0)
				return m, nil
			case "enter":
				m.filterMode = false
				m.filterInput.Blur()
				return m, nil
			case "up":
				m.moveCursor(-1)
				return m, nil
			case "down":
				m.moveCursor(1)
				return m, nil
			}
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(msg)
			m.filter = m.filterInput.Value()
			m.moveCursor(0)
			return m, cmd
		}
		switch msg.String() {
		case "up", "k":
			m.moveCursor(-1)
		case "down", "j":
			m.moveCursor(1)
		case ":":
			m.openConsole()
			return m, nil
		case "/":
			m.filterMode = true
			m.filterInput.SetValue(m.filter)
			m.filterInput.Focus()
			return m, nil
		case "esc":
			if m.filter != "" {
				m.filter = ""
				m.filterInput.SetValue("")
				m.moveCursor(0)
			}
		case "ctrl+b":
			// Ollama -> OpenRouter -> OpenAI -> Ollama ...
			cmd := m.switchBackend()
			return m, cmd
		case "ctrl+r":
			// Try loading the list again: server started, key added, network back...
			cmd := m.reloadModels()
			return m, cmd
		case "ctrl+k":
			m.openKeys()
			return m, nil
		case "ctrl+p":
			if !m.isOllama() {
				cmd := m.localOnlyStatus()
				return m, cmd
			}
			m.openPull()
			return m, nil
		case "ctrl+e":
			// Backend-aware: Ollama offers the library and Hugging Face;
			// llama.cpp offers Hugging Face only; cloud has neither.
			if !m.canDownloadModels() {
				cmd := m.localOnlyStatus()
				return m, cmd
			}
			sources := m.downloadSources()
			if len(sources) == 1 {
				m.openHF()
				return m, nil
			}
			return m, m.openDownloadSource()
		case "delete", "d":
			// Ask first.
			if !m.isOllama() && !m.isLlamaCpp() {
				cmd := m.localOnlyStatus()
				return m, cmd
			}
			m.moveCursor(0)
			if len(m.visibleModels()) > 0 {
				m.deleteTarget = m.models[m.cursor]
			}
		case "shift+delete", "D":
			// No questions asked.
			if !m.isOllama() && !m.isLlamaCpp() {
				cmd := m.localOnlyStatus()
				return m, cmd
			}
			m.moveCursor(0)
			if len(m.visibleModels()) > 0 {
				if m.isLlamaCpp() {
					return m, deleteLlamaCppModelCmd(m.config, m.models[m.cursor])
				}
				return m, deleteModel(m.host, m.models[m.cursor])
			}
		case "ctrl+h":
			if m.isCloud() {
				cmd := m.localOnlyStatus()
				return m, cmd
			}
			m.state = stateHostInput
			m.hostInput.SetValue(m.host)
			m.hostInput.Focus()
			return m, nil
		case "enter":
			m.moveCursor(0) // make sure the selection is one the filter shows
			if len(m.models) == 0 || len(m.visibleModels()) == 0 {
				return m, nil // nothing to select (e.g. the host was unreachable)
			}
			// Cloud models need a key before the first message (a server of
			// your own may not need one).
			if m.isCloud() && m.apiKey() == "" && !m.customOpenAI() {
				m.openKeys()
				m.statusMsg = "Add your " + backendLabel(m.backend) + " API key first."
				m.statusIsError = true
				return m, clearStatusCmd(5 * time.Second)
			}
			prevModel := m.currentModelName()   // the model the user leaves
			m.rememberModel(m.models[m.cursor]) // marked again next time
			m.state = stateChat
			m.focusMode = "textarea"
			m.selectedMsg = -1
			m.autoScroll = true
			m.filter = ""
			m.filterMode = false
			m.filterInput.SetValue("")

			if m.isSwitchingModel {
				m.messages = append(m.messages, ChatMessage{Role: "System", Content: fmt.Sprintf("Switched model to: %s", m.models[m.cursor])})
				m.isSwitchingModel = false
			} else if len(m.messages) == 0 {
				m.messages = append(m.messages, ChatMessage{Role: "System", Content: fmt.Sprintf("Loaded model: %s", m.models[m.cursor])})
			}

			m.updateViewport()
			m.textarea.Focus()
			switch {
			case m.isCloud():
				m.applyCaps(m.cloudCaps(m.models[m.cursor]))
			case m.isLlamaCpp():
				// llama.cpp reports no capabilities; the server starts when
				// the first message is sent. A previous model is stopped.
				m.applyCaps(modelCapabilitiesMsg{model: m.models[m.cursor]})
				cmds = append(cmds, m.modelSwitchUnload(prevModel, m.models[m.cursor]))
			default:
				cmds = append(cmds, fetchCapabilities(m.host, m.models[m.cursor]), m.modelSwitchUnload(prevModel, m.models[m.cursor]))
			}
			// Offer the chat the last run saved, once, for the same model.
			// It comes before the first message, so nothing is written over.
			if !m.sessionAsked && len(m.messages) <= 1 {
				if s := m.sessionFor(); s != nil {
					m.resume = s
					m.sessionAsked = true
					m.state = stateResume
				}
			}
		}
		return m, tea.Batch(cmds...)
	}

	if m.state == stateChat {
		if msg.String() == "pgup" || msg.String() == "pgdown" {
			// Page through the chat. The view stops following the reply while
			// the user reads older messages, and follows again at the bottom.
			if msg.String() == "pgup" {
				m.viewport.PageUp()
			} else {
				m.viewport.PageDown()
			}
			m.autoScroll = m.viewport.AtBottom()
			if m.autoScroll {
				m.missedNew = false
			}
			// The selection stays put, so the next redraw keeps the view here.
			return m, nil
		}

		if msg.String() == "alt+c" {
			// Copy the newest answer without leaving the input box.
			if i := m.lastAnswer(); i >= 0 {
				if err := clipboard.WriteAll(m.messages[i].Content); err != nil {
					m.statusMsg = "Copy failed: " + err.Error() + " (is xclip installed?)"
					m.statusIsError = true
				} else {
					m.statusMsg = "Copied the last answer."
					m.statusIsError = false
				}
			} else {
				m.statusMsg = "No answer to copy yet."
				m.statusIsError = true
			}
			cmds = append(cmds, clearStatusCmd(3*time.Second))
			return m, tea.Batch(cmds...)
		}

		if msg.String() == "alt+s" && m.isThinking {
			if m.cancelStream != nil {
				m.cancelStream()
			}
			m.streamChan = nil // anything still in flight is ignored
			m.pendingCalls = nil
			m.isThinking = false
			if last := len(m.messages) - 1; last >= 0 && m.messages[last].Role == "AI" {
				m.messages[last].Content += " [Stopped by user]"
				m.messages[last].Elapsed = formatDuration(time.Since(m.genStart))
			}
			m.saveSession()
			m.updateViewport()
			return m, nil
		}

		if msg.String() == "esc" && (m.searchMode || m.searchTerm != "") {
			// Esc clears the find in the chat before it leaves list mode.
			m.endSearch(false)
			m.statusMsg = ""
			m.updateViewport()
			return m, nil
		}

		if msg.String() == "tab" || msg.String() == "esc" {
			if m.focusMode == "textarea" {
				m.focusMode = "list"
				m.textarea.Blur()
				if m.selectedMsg == -1 {
					m.selectedMsg = len(m.messages) - 1
				}
			} else {
				m.focusMode = "textarea"
				m.textarea.Focus()
			}
			m.updateViewport()
			return m, nil
		}

		if msg.String() == "ctrl+t" {
			if m.supportsThinking {
				m.useThinking = !m.useThinking
				m.saveModelPref()
				m.statusMsg = fmt.Sprintf("Thinking: %v", m.useThinking)
				cmds = append(cmds, clearStatusCmd(3*time.Second))
			} else {
				m.statusMsg = "Sorry, this model does not support Thinking."
				m.statusIsError = true
				cmds = append(cmds, clearStatusCmd(5*time.Second))
			}
			return m, tea.Batch(cmds...)
		}
		if msg.String() == "ctrl+y" {
			if m.supportsTools {
				m.useTools = !m.useTools
				m.saveModelPref()
				m.statusMsg = fmt.Sprintf("Tools: %v", m.useTools)
				cmds = append(cmds, clearStatusCmd(3*time.Second))
			} else {
				m.statusMsg = "Sorry, this model does not support Tools."
				m.statusIsError = true
				cmds = append(cmds, clearStatusCmd(5*time.Second))
			}
			return m, tea.Batch(cmds...)
		}

		if msg.String() == "alt+t" {
			m.showThinking = !m.showThinking
			m.statusMsg = fmt.Sprintf("Show Thinking: %v", m.showThinking)
			cmds = append(cmds, clearStatusCmd(3*time.Second))
			m.updateViewport()
			return m, tea.Batch(cmds...)
		}

		if m.focusMode == "list" {
			// Typing in the find box: every key belongs to it.
			if m.searchMode {
				switch msg.String() {
				case "esc":
					m.endSearch(false)
					m.updateViewport()
					return m, nil
				case "enter":
					m.endSearch(true)
					cmds = append(cmds, m.showSearchStatus(5*time.Second))
					return m, tea.Batch(cmds...)
				case "up":
					m.stepHit(-1)
					return m, nil
				case "down":
					m.stepHit(1)
					return m, nil
				}
				var cmd tea.Cmd
				m.searchInput, cmd = m.searchInput.Update(msg)
				m.searchTerm = m.searchInput.Value()
				m.findInChat()
				return m, cmd
			}
			switch msg.String() {
			case "/":
				m.openSearch()
				return m, nil
			case "n", "p":
				d := 1
				if msg.String() == "p" {
					d = -1
				}
				m.stepHit(d)
				cmds = append(cmds, m.showSearchStatus(3*time.Second))
				return m, tea.Batch(cmds...)
			case "up", "k":
				if m.selectedMsg > 0 {
					m.selectedMsg--
					m.autoScroll = false
					m.updateViewport()
				}
			case "down", "j":
				if m.selectedMsg < len(m.messages)-1 {
					m.selectedMsg++
					if m.selectedMsg == len(m.messages)-1 {
						m.autoScroll = true
					}
					m.updateViewport()
				}
			case "z", "w":
				m.viewport.LineUp(1)
				m.autoScroll = false
			case "s":
				m.viewport.LineDown(1)
				m.autoScroll = m.viewport.AtBottom() // back at the bottom: follow the reply again
			case "R":
				// Ask the last question again (the old answer is dropped).
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				if m.regenerateLast() {
					cmds = append(cmds, m.beginReply(nil, true, m.useTools))
				} else {
					m.statusMsg = "No question to ask again yet."
					m.statusIsError = true
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				}
			case "E":
				// Put the last question back in the input box to change it.
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				if !m.editLastQuestion() {
					m.statusMsg = "No question to edit yet."
					m.statusIsError = true
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				} else {
					m.statusMsg = "Last question is in the input box. Change it, then press Enter to send."
					m.statusIsError = false
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				}
				return m, tea.Batch(cmds...)
			case "C":
				if m.selectedMsg >= 0 && m.selectedMsg < len(m.messages) {
					if err := clipboard.WriteAll(m.messages[m.selectedMsg].Content); err != nil {
						m.statusMsg = "Copy failed: " + err.Error() + " (is xclip installed?)"
						m.statusIsError = true
					} else {
						m.statusMsg = "Copied to clipboard!"
						m.statusIsError = false
					}
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				}
			case "T":
				// Plain text of one message, so a part of it can be selected.
				if m.selectedMsg >= 0 && m.selectedMsg < len(m.messages) {
					m.openSelectText(m.selectedMsg)
					return m, nil
				}
			case "V":
				if ref, ok := m.imageForMessage(m.selectedMsg); ok {
					cmds = append(cmds, m.viewImage(ref))
				} else {
					m.statusMsg = "No images in this chat."
					m.statusIsError = true
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				}
			// N / S / B / Ctrl+O change the conversation, so they are blocked while
			// a reply is streaming: a late chunk would land in the wrong chat.
			case "N":
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				m.messages = []ChatMessage{{Role: "System", Content: fmt.Sprintf("Started new chat with %s", m.models[m.cursor])}}
				clearSession() // the old chat must not be offered next time
				m.selectedMsg = 0
				m.autoScroll = true
				m.updateViewport()
				m.statusMsg = "Started new chat."
				m.statusIsError = false
				cmds = append(cmds, clearStatusCmd(5*time.Second))
			case "S":
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				m.state = stateSelectModel
				m.isSwitchingModel = true
			case ":":
				m.openConsole()
			case "P":
				m.openSettings()
			case "J":
				dir := historyDir()
				// The name comes from the first question, with the date in
				// front. freeName keeps an older chat with the same name.
				filename := filepath.Base(freeName(dir, autoChatName(m.messages)+".json"))
				data, _ := json.MarshalIndent(m.messages, "", "  ")
				err := os.MkdirAll(dir, 0755)
				if err == nil {
					err = os.WriteFile(filepath.Join(dir, filename), data, 0644)
				}
				if err != nil {
					m.statusMsg = "Save failed: " + err.Error()
					m.statusIsError = true
				} else {
					m.statusMsg = "Saved: " + filename
					m.statusIsError = false
				}
				cmds = append(cmds, clearStatusCmd(5*time.Second))
			case "B":
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				if m.selectedMsg >= 0 && m.selectedMsg < len(m.messages) {
					m.messages = m.messages[:m.selectedMsg+1]
					m.messages = append(m.messages, ChatMessage{Role: "System", Content: "--- Branched from here ---"})
					m.selectedMsg = len(m.messages) - 1
					m.autoScroll = true
					m.saveSession()
					m.updateViewport()
					m.statusMsg = "Branched chat."
					m.statusIsError = false
					cmds = append(cmds, clearStatusCmd(5*time.Second))
				}
			case "ctrl+o":
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					break
				}
				return m, loadHistoryFiles
			case "ctrl+l":
				if len(m.attachments) > 0 {
					m.state = stateAttachmentList
					m.attachCursor = 0
				}
			}
			return m, tea.Batch(cmds...)
		}

		if msg.String() == "ctrl+u" && m.focusMode == "textarea" {
			// Snippets only read the list and fill the input box, so they
			// are also safe while a reply streams in. (While streaming,
			// focus stays in the textarea; insertSnippet only sets text.)
			m.openSnippets()
			return m, nil
		}

		// The text box takes keys while a reply streams in too, so the next
		// question can be typed now. The screens that leave the chat keep
		// waiting, because a late chunk would land on them.
		if m.focusMode == "textarea" {
			var cmd tea.Cmd

			if msg.String() == "ctrl+f" {
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					return m, tea.Batch(cmds...)
				}
				m.state = stateFileAttach
				m.swapIndex = -1
				m.textarea.Blur()
				m.fileInput.Focus()
				return m, nil
			}
			if msg.String() == "ctrl+l" {
				if m.isThinking {
					cmds = append(cmds, m.setBusyStatus())
					return m, tea.Batch(cmds...)
				}
				if len(m.attachments) > 0 {
					m.state = stateAttachmentList
					m.attachCursor = 0
				}
				return m, nil
			}

			// Enter is handled before the textarea sees it: otherwise the textarea
			// inserts a newline first and every prompt is sent with a trailing "\n".
			// Alt+Enter and Ctrl+J (and Shift+Enter, in terminals that report it) add a new line.
			if isNewlineKey(msg.String()) {
				m.textarea, cmd = m.textarea.Update(tea.KeyMsg{Type: tea.KeyEnter})
				cmds = append(cmds, cmd)
				return m, tea.Batch(cmds...)
			}
			if msg.String() == "enter" {
				if m.isThinking {
					// The text stays in the box, so Enter sends it later.
					m.statusMsg = "Your text is kept. Press Enter again when the reply ends."
					m.statusIsError = false
					cmds = append(cmds, clearStatusCmd(4*time.Second))
					return m, tea.Batch(cmds...)
				}
				userPrompt := strings.TrimSpace(m.textarea.Value())
				if userPrompt == "" {
					return m, nil
				}

				// Text files become context for this message; images go along as images.
				var attachCtx strings.Builder
				var imageB64 []string
				for _, a := range m.attachments {
					if a.IsImage {
						imageB64 = append(imageB64, a.Base64)
					} else {
						attachCtx.WriteString(fmt.Sprintf("--- %s ---\n%s\n\n", a.Name, a.Text))
					}
				}
				ctxText := ""
				if attachCtx.Len() > 0 {
					ctxText = "Context from attached files:\n" + attachCtx.String()
				}

				m.messages = append(m.messages, ChatMessage{Role: "You", Content: userPrompt, Context: ctxText})
				for _, a := range m.attachments {
					if a.IsImage {
						m.messages = append(m.messages, ChatMessage{Role: "System", Content: imageNotePrefix + a.Name})
					} else {
						m.messages = append(m.messages, ChatMessage{Role: "System", Content: fmt.Sprintf("📎 Attached: %s", a.Name)})
					}
				}

				// The whole conversation is sent, not just the last prompt. It is
				// built here (on the UI goroutine) so the streaming goroutine never
				// touches m.messages while it is being updated.
				m.textarea.Reset()
				m.rememberImages(m.attachments) // so the picture can be shown again later
				m.attachments = nil

				// Everything the model should see is built inside beginReply.
				replyCmd := m.beginReply(imageB64, true, m.useTools)
				cmds = append(cmds, replyCmd)
				return m, tea.Batch(cmds...)
			}

			m.textarea, cmd = m.textarea.Update(msg)
			cmds = append(cmds, cmd)
		}
	}
	return m, tea.Batch(cmds...)
}
