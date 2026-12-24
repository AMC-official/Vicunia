package main

import (
	"charm.land/glamour/v2"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"os"
	"path/filepath"
	"time"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.handleMsg(msg)
	if nm, ok := next.(model); ok {
		nm.fitChat()
		return nm, cmd
	}
	return next, cmd
}

func (m model) handleMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.viewport.Width = msg.Width - 4
		m.viewport.Height = msg.Height - (m.headerLines() + m.chatHelpLines() + 6)
		if m.viewport.Height < 1 {
			m.viewport.Height = 1
		}
		m.textarea.SetWidth(msg.Width - 8)
		// The three text boxes sit inside the page frame. Size the box
		// so its border lines up with the frame: the box style adds 2
		// border columns and 4 padding columns, and the textarea adds
		// 2 more for its prompt bar ("┃ "). The style width must stay
		// at least 6 over the textarea width, or Lipgloss re-wraps
		// the textarea's own lines and a wrapped line loses its prompt
		// bar (renderBoxTextBox). gotoTopText clears the stale scroll
		// offset a resize can leave behind in a text box (see below).
		boxW := m.pageInnerWidth() - 10
		if boxW < 10 {
			boxW = 10
		}
		m.promptInput.SetWidth(boxW)
		m.promptInput.MaxWidth = boxW + 2
		gotoTopText(&m.promptInput)
		m.fileInput.SetWidth(boxW)
		m.fileInput.MaxWidth = boxW + 2
		gotoTopText(&m.fileInput)
		m.hostInput.SetWidth(boxW)
		m.hostInput.MaxWidth = boxW + 2
		gotoTopText(&m.hostInput)
		w := msg.Width - 10 - settingsCol
		if w < 10 {
			w = 10
		}
		for i := range m.settingInputs {
			m.settingInputs[i].SetWidth(w)
		}
		for i := range m.llamaInputs {
			m.llamaInputs[i].SetWidth(w)
		}
		pw := msg.Width - 30
		if pw < 10 {
			pw = 10
		}
		for i := range m.pullInputs {
			m.pullInputs[i].SetWidth(pw)
		}
		kw := msg.Width - 30
		if kw < 10 {
			kw = 10
		}
		for i := range m.keyInputs {
			m.keyInputs[i].Width = kw
		}
		m.hfTokenInput.Width = kw
		m.filterInput.Width = kw
		m.searchInput.Width = kw
		m.expInput.Width = kw
		m.historyFilterIn.Width = kw
		m.historyRenameIn.Width = kw
		m.snippetIn.Width = kw
		// The description screen sits inside the page frame too.
		m.expDescVP.Width = m.pageInnerWidth()
		m.expDescVP.Height = m.pageInnerHeight() - 11
		if m.expDescVP.Height < 1 {
			m.expDescVP.Height = 1
		}
		// The text view fills the whole window, with no frame.
		if m.state == stateSelectText {
			m.sizeSelectView()
		}
		// The console sits inside the page frame: size its output area to the
		// space left inside the frame, not to the whole window. Frame lines:
		// margin, border, title, blank, rule, output, rule, input, blank, help,
		// border, margin. The console still scrolls inside its own area.
		m.consoleVP.Width = m.pageInnerWidth()
		innerH := m.pageInnerHeight() - 9 // title, two blanks, two rules, input, help lines
		if innerH < 1 {
			innerH = 1
		}
		m.consoleVP.Height = innerH
		cwid := m.pageInnerWidth()
		m.consoleIn.Width = cwid
		if m.consoleIn.Width < 10 {
			m.consoleIn.Width = 10
		}
		m.refreshConsole()
		// The editor sizes itself from the same window message.
		if m.state == stateAlpaca {
			next, cmd := m.alpaca.Update(msg)
			if a, ok := next.(AlpacaModel); ok {
				m.alpaca = a
			}
			cmds = append(cmds, cmd)
		}

		// Recreate the Glamour renderer only when the width really changed: a
		// resize sends many size messages, and each renderer costs a lot.
		if m.rendererWidth != msg.Width {
			r, _ := glamour.NewTermRenderer(
				glamour.WithStylePath("dark"),
				glamour.WithWordWrap(msg.Width-10),
			)
			m.renderer = r
			m.rendererWidth = msg.Width
		}

		m.updateViewport()

	case clearStatusMsg:
		m.statusMsg = ""
		m.statusIsError = false

	case ollamaMissingMsg:
		m.state = stateError
		m.errText = "you need to install Ollama CLI tools\n\nGet it at: https://ollama.com/\n\nPress r to try again, Esc to quit (it asks first)."

	case noModelsMsg:
		m.listError = ""
		// An empty library is fine now: the model screen lets you add one.
		m.models = nil
		m.cursor = 0
		m.state = stateSelectModel
		// An empty llama.cpp list gets its own note on the model screen (see
		// view.go): a status message here would also show under the chat input.
		if !m.isLlamaCpp() {
			m.statusMsg = "No models installed yet - press Ctrl+P to pull one."
			m.statusIsError = false
		}

	case ollamaStartedMsg:
		if m.isCloud() {
			return m, nil // the user moved on to a cloud backend meanwhile
		}
		if msg.cmd != nil && m.ollamaCmd == nil {
			m.ollamaCmd = msg.cmd // so quitting can offer to stop it
		}
		if msg.missing {
			m.listError = "Ollama is not installed (or not in your PATH)."
			m.state = stateSelectModel
			return m, nil
		}
		cmds = append(cmds, fetchModels(m.host))
	case cloudModelsMsg:
		if msg.provider != m.backend {
			return m, nil // a late answer from a backend we already left
		}
		m.models = make([]string, 0, len(msg.models))
		m.cloudInfo = make(map[string]cloudModel, len(msg.models))
		m.listError = ""
		for _, cm := range msg.models {
			m.models = append(m.models, cm.ID)
			m.cloudInfo[cm.ID] = cm
		}
		if m.cursor >= len(m.models) {
			m.cursor = 0
		}
		if m.state == stateLoading {
			m.markSavedModel() // a fresh list starts on the model used last
		}
		m.moveCursor(0) // the filter must not hide the marked row
		m.state = stateSelectModel
		m.statusMsg = fmt.Sprintf("%s: %d models. Press / to filter.", backendLabel(m.backend), len(m.models))
		m.statusIsError = false
		cmds = append(cmds, clearStatusCmd(5*time.Second))

	case modelCapabilitiesMsg:
		m.applyCaps(msg)

	case fileAttachedMsg:
		if m.swapIndex == -1 {
			m.attachments = append(m.attachments, msg.attachment)
		} else {
			m.attachments[m.swapIndex] = msg.attachment
			m.swapIndex = -1
		}
		m.state = stateAttachmentList
		m.statusMsg = fmt.Sprintf("Attached: %s", msg.attachment.Name)
		cmds = append(cmds, clearStatusCmd(5*time.Second))

	case alpacaOpenMsg:
		m.alpaca = msg.editor.WithSize(m.width, m.height)
		m.alpacaIndex = msg.index
		m.state = stateAlpaca
		m.statusMsg = ""
		m.statusIsError = false
		m.textarea.Blur()
		cmds = append(cmds, msg.cmd)

	case alpacaToastMsg:
		// The editor clears its own "Saved!" note after a few seconds.
		if m.state == stateAlpaca {
			next, cmd := m.alpaca.Update(msg)
			if a, ok := next.(AlpacaModel); ok {
				m.alpaca = a
			}
			cmds = append(cmds, cmd)
		}

	case FileSavedMsg:
		// Keep the attachment text in step while the editor is still open.
		if m.alpacaIndex >= 0 && m.alpacaIndex < len(m.attachments) && msg.Path == m.alpaca.Path {
			m.attachments[m.alpacaIndex].Text = normalizeText(msg.Content, limitsOn())
		}

	case AlpacaClosedMsg:
		switch {
		case m.alpacaIndex >= 0 && m.alpacaIndex < len(m.attachments):
			// A known attachment: take the text back into it.
			if msg.Saved {
				m.attachments[m.alpacaIndex].Text = normalizeText(msg.Content, limitsOn())
			}
			if m.alpaca.Path != "" {
				os.Remove(m.alpaca.Path) // the edited copy is not needed now
			}
			m.state = stateAttachmentList
			if msg.Saved {
				m.statusMsg = "File saved and reloaded."
			} else {
				m.statusMsg = "Editing closed."
			}
		case msg.Path != "":
			// A new file was saved, now or earlier in this editor. It goes
			// into the Attachment Manager at once, with the saved text, and
			// the list opens on that row.
			m.attachSavedFile(msg.Path, msg.Content)
		default:
			// A new text closed without a save: there is nothing to attach,
			// so the attach screen comes back for another try.
			m.state = stateFileAttach
			m.fileInput.Focus()
			m.statusMsg = "New file was not saved."
		}
		m.alpaca = AlpacaModel{}
		m.alpacaIndex = -1
		m.statusIsError = false
		cmds = append(cmds, clearStatusCmd(5*time.Second))

	case fileErrorMsg:
		m.state = stateChat
		m.focusMode = "textarea"
		m.swapIndex = -1
		m.textarea.Focus()
		m.statusMsg = "File error: " + msg.err
		m.statusIsError = true
		cmds = append(cmds, clearStatusCmd(5*time.Second))

	case hfRepoMsg:
		if m.state != stateHF || m.hf.phase != hfLoadingFiles {
			return m, nil
		}
		if msg.err != nil {
			m.hf.err = msg.err.Error()
			m.hf.phase = hfRepoInput
			m.hf.input.Focus()
			return m, nil
		}
		files := hfGGUFFiles(msg.repo)
		if len(files) == 0 {
			m.hf.err = "this repository has no GGUF files"
			m.hf.phase = hfRepoInput
			m.hf.input.Focus()
			return m, nil
		}
		m.hf.files = files
		m.hf.cursor = 0
		m.hf.err = ""
		m.hf.phase = hfPickFile

	case hfEventMsg:
		if m.hf.ch == nil || msg.ch != m.hf.ch {
			return m, nil
		}
		ev := msg.ev
		if ev.total > 0 {
			m.hf.total = ev.total
		}
		if ev.done > 0 {
			m.hf.done = ev.done
		}
		if ev.status != "" {
			m.hf.status = ev.status
		}
		if ev.err != "" {
			m.hf.err = ev.err
			m.hf.status = "Failed: " + ev.err
			m.hf.phase = hfDone
			if m.hf.cancel != nil {
				m.hf.cancel()
			}
			m.hf.ch = nil
			return m, nil
		}
		if ev.res != nil {
			m.hf.phase = hfDone
			m.hf.err = ""
			m.hf.res = ev.res
			m.hf.status = ev.status
			if ev.model != "" {
				m.statusMsg = "Imported " + ev.model + " into Ollama"
				m.statusIsError = false
				cmds = append(cmds, clearStatusCmd(6*time.Second))
			}
			if m.hf.cancel != nil {
				m.hf.cancel()
			}
			m.hf.ch = nil
			return m, nil
		}
		cmds = append(cmds, waitHF(m.hf.ch))

	case hfDoneMsg:
		if m.hf.ch == nil || msg.ch != m.hf.ch {
			return m, nil
		}
		m.hf.ch = nil
		if m.hf.phase == hfDownloading {
			m.hf.phase = hfDone
			if m.hf.err == "" {
				m.hf.err = "the download stopped before it finished"
				m.hf.status = "Failed: " + m.hf.err
			}
		}

	case modelsFetchedMsg:
		if m.isCloud() {
			return m, nil // a late answer from the local server after switching away
		}
		m.models = msg.models
		m.listError = ""
		switch {
		case m.selectAfterFetch != "":
			// the model that was just pulled comes back marked
			for idx, name := range m.models {
				if name == m.selectAfterFetch {
					m.cursor = idx
					break
				}
			}
			m.selectAfterFetch = ""
		case m.state == stateLoading:
			// A fresh list (start, backend switch, reload) starts on the model
			// used last. A refresh after a delete leaves the selection alone.
			m.markSavedModel()
		}
		if m.cursor >= len(m.models) {
			m.cursor = 0
		}
		m.moveCursor(0) // the filter must not hide the marked row
		m.state = stateSelectModel

	case historyFilesMsg:
		m.historyFiles = msg.files
		m.historyCursor = 0
		m.state = stateHistory

	case streamChunkMsg:
		// Ignore chunks from a stream that was stopped or replaced: they would
		// otherwise land in a different message or chat.
		if m.streamChan == nil || msg.ch != m.streamChan {
			return m, nil
		}
		if msg.Response != "" || (msg.Thinking != "" && m.useThinking) || (len(msg.ToolCalls) > 0 && m.useTools) {
			m.gotOutput = true
		}
		if msg.Usage != nil {
			m.addUsage(*msg.Usage)
		}
		if len(msg.ToolCalls) > 0 && m.useTools {
			m.pendingCalls = append(m.pendingCalls, msg.ToolCalls...)
		}
		if last := len(m.messages) - 1; last >= 0 && m.messages[last].Role == "AI" {
			if msg.Thinking != "" && m.useThinking {
				m.liveThinkingBuilder.WriteString(msg.Thinking)
				m.messages[last].Thinking = m.liveThinkingBuilder.String()
			}
			if msg.Response != "" {
				m.liveBuilder.WriteString(msg.Response)
				m.messages[last].Content = m.liveBuilder.String()
			}
			if msg.Error != "" {
				errText := "⚠️ Error: " + msg.Error
				if m.messages[last].Content == "" && m.messages[last].Thinking == "" {
					// Nothing was generated: turn the empty AI bubble into a note.
					m.messages[last].Role = "System"
					m.messages[last].Content = errText
				} else {
					m.messages = append(m.messages, ChatMessage{Role: "System", Content: errText})
				}
				m.statusMsg = msg.Error
				m.statusIsError = true
				cmds = append(cmds, clearStatusCmd(5*time.Second))
			}
		}
		// The user reads older messages: mark the new text instead of pulling
		// the view down to it.
		if !m.autoScroll {
			m.missedNew = true
		}
		// Redrawing (markdown!) on every single chunk gets slower and slower as the
		// reply grows, so the text is drawn by the next render tick instead.
		m.dirty = true
		cmds = append(cmds, waitForStream(m.streamChan))

	case pullCheckedMsg:
		// The explorer reuses this check for the exact size, then checks
		// the disk space before it asks for confirmation.
		if m.state == stateExplorer {
			if m.expPhase != expCheckingSize || msg.ref != m.expSelRef {
				return m, nil
			}
			switch {
			case msg.err != nil:
				m.expErr = msg.err.Error()
				m.expPhase = expTags
			case msg.notFound:
				m.expErr = fmt.Sprintf("%s was not found in the Ollama library.", msg.ref)
				m.expPhase = expTags
			default:
				m.expSize = msg.size
				m.expPhase = expCheckingSpace
				cmds = append(cmds, checkDiskSpaceCmd())
			}
			return m, tea.Batch(cmds...)
		}
		// Ignore answers to a check the user has already left.
		if m.state != stateModelPull || m.pullStep != pullChecking || msg.ref != m.pullModel {
			return m, nil
		}
		switch {
		case msg.err != nil:
			m.pullStep = pullInput
			m.pullErr = msg.err.Error()
			m.focusPull()
		case msg.notFound:
			m.pullStep = pullInput
			m.pullErr = fmt.Sprintf("%s was not found in the Ollama library.", msg.ref)
			m.focusPull()
		default:
			m.pullSize = msg.size
			m.pullFree = 0
			m.pullFreeErr = ""
			m.pullStep = pullCheckingSpace
			cmds = append(cmds, checkDiskSpaceCmd())
		}
		return m, tea.Batch(cmds...)

	case pullProgressMsg:
		if m.pullChan == nil || msg.ch != m.pullChan {
			return m, nil
		}
		ev := msg.ev
		if ev.Err != "" {
			if m.pullCancel != nil {
				m.pullCancel()
			}
			m.pullChan = nil
			m.pullStep = pullInput
			m.pullErr = ev.Err
			m.focusPull()
			return m, nil
		}
		if ev.Status != "" {
			m.pullStatus = ev.Status
		}
		if ev.Status == "success" {
			m.pullSuccess = true
		}
		if ev.Total > 0 {
			m.pullTotal = ev.Total
			if ev.Completed > m.pullDone {
				m.pullDone = ev.Completed
			}
		}
		cmds = append(cmds, waitForPull(m.pullChan))

	case explorerListMsg:
		if m.state != stateExplorer || m.expPhase != expLoadingList {
			return m, nil // the user left the explorer while this loaded
		}
		if msg.err != nil {
			m.expErr = msg.err.Error()
			m.expModels = nil
			m.expCursor = 0
			m.expPhase = expBrowse
		} else {
			m.expModels = msg.models
			m.expCursor = 0
			m.expErr = ""
			m.expPhase = expBrowse
		}

	case explorerDetailMsg:
		if m.state != stateExplorer || m.expPhase != expLoadingDetail || msg.name != m.expDetailName {
			return m, nil
		}
		if msg.err != nil {
			m.expErr = msg.err.Error()
			m.expPhase = expBrowse
		} else {
			d := msg.detail
			m.expDetail = &d
			m.expTagCursor = 0
			m.expErr = ""
			m.expPhase = expTags
		}

	case explorerSpaceMsg:
		// The manual pull asks the same question, so the answer can
		// land on either screen. Late answers are ignored by phase.
		if m.state == stateModelPull && m.pullStep == pullCheckingSpace {
			switch {
			case msg.err != nil:
				m.pullFree = 0
				m.pullFreeErr = msg.err.Error()
				m.pullStep = pullConfirm // the user decides; the screen warns
			default:
				m.pullFree = msg.free
				m.pullFreeErr = ""
				m.pullMemFree = memFreeBest(msg.ram, msg.vram)
				if ok, _ := enoughSpace(m.pullSize, msg.free); ok {
					m.pullStep = pullConfirm
				} else {
					m.pullStep = pullBlocked
				}
			}
			break
		}
		if m.state != stateExplorer || m.expPhase != expCheckingSpace {
			return m, nil
		}
		if msg.err != nil {
			m.expFree = 0
			m.expFreeErr = msg.err.Error()
			m.expPhase = expConfirm // the user decides; the modal warns
		} else {
			m.expFree = msg.free
			m.expFreeErr = ""
			m.expMemFree = memFreeBest(msg.ram, msg.vram)
			if ok, _ := enoughSpace(m.expSize, msg.free); ok {
				m.expPhase = expConfirm
			} else {
				m.expPhase = expBlocked
			}
		}

	case pullDoneMsg:
		if m.pullChan == nil || msg.ch != m.pullChan {
			return m, nil
		}
		m.pullChan = nil
		if m.pullCancel != nil {
			m.pullCancel()
		}
		if m.pullSuccess {
			m.selectAfterFetch = m.pullModel
			m.state = stateSelectModel
			m.expPhase = expBrowse
			m.statusMsg = "Downloaded " + m.pullModel
			m.statusIsError = false
			cmds = append(cmds, fetchModels(m.host), clearStatusCmd(5*time.Second))
		} else {
			m.pullStep = pullInput
			m.pullErr = "The download stopped before it finished. Try again, it resumes where it left off."
			m.focusPull()
		}

	case deleteDoneMsg:
		if msg.err != nil {
			m.statusMsg = "Delete failed: " + msg.err.Error()
			m.statusIsError = true
		} else {
			m.statusMsg = "Deleted " + msg.name
			m.statusIsError = false
			if m.isLlamaCpp() {
				cmds = append(cmds, fetchLlamaCppModels(m.config))
			} else {
				cmds = append(cmds, fetchModels(m.host))
			}
		}
		cmds = append(cmds, clearStatusCmd(5*time.Second))
	case renderTickMsg:
		// Draw the streamed text at most ten times a second.
		if m.streamChan == nil || msg.ch != m.streamChan {
			return m, nil // the final redraw happens when the stream ends
		}
		if m.dirty {
			m.dirty = false
			m.updateViewport()
		}
		cmds = append(cmds, renderTickCmd(m.streamChan))

	case consoleOutMsg:
		m.consolePrint(msg.lines...)

	case consoleKilledMsg:
		m.ollamaCmd = nil
		m.consolePrint(msg.lines...)
	case consoleChatChunkMsg:
		if m.ccChan == nil || msg.ch != m.ccChan {
			return m, nil
		}
		if msg.Error != "" {
			m.consolePrint("✗ " + msg.Error)
			m.endConsoleChat()
			return m, nil
		}
		if m.ccFirst.IsZero() && (msg.Response != "" || msg.Thinking != "") {
			m.ccFirst = time.Now()
		}
		m.ccText += msg.Response
		if msg.Response != "" {
			m.ccTokens = append(m.ccTokens, msg.Response)
		}
		m.ccThinking += msg.Thinking
		if msg.Usage != nil {
			m.ccUsage = msg.Usage
		}
		m.refreshConsole()
		cmds = append(cmds, waitForConsoleChat(m.ccChan))

	case consoleChatDoneMsg:
		if m.ccChan != nil && msg.ch == m.ccChan {
			m.finishConsoleChat()
		}

	case compactDoneMsg:
		if msg.err != "" {
			m.statusMsg = "Compact failed: " + msg.err
			m.statusIsError = true
			if m.console {
				m.consolePrint("✗ Compact failed: " + msg.err)
			}
		} else {
			m.applyCompact(msg.summary, msg.keep)
			m.statusMsg = fmt.Sprintf("Compacted %d messages into one summary.", msg.count)
			m.statusIsError = false
			if m.console {
				m.consolePrint(fmt.Sprintf("✓ Compacted %d messages into one summary.", msg.count))
			}
		}
		cmds = append(cmds, clearStatusCmd(5*time.Second))

	case imageReadyMsg, imageFallbackMsg, imageDoneMsg:
		cmds = append(cmds, m.onImageMsg(msg))

	case consoleStartedMsg:
		if msg.cmd != nil && m.ollamaCmd == nil {
			m.ollamaCmd = msg.cmd
			m.vulkanAtStart = m.config.Vulkan
		}
		m.consolePrint(msg.lines...)
		// Only refresh the model list when the model screen is what is showing.
		if msg.ready && !m.isCloud() && (m.state == stateSelectModel || m.state == stateLoading) {
			cmds = append(cmds, fetchModels(m.host))
		}

	case statsTickMsg:
		if m.showStats && msg.gen == m.statsGen {
			cmds = append(cmds, collectStatsCmd(m.cpuPrev, m.statsGen))
		}

	case statsMsg:
		if !m.showStats || msg.gen != m.statsGen {
			return m, nil
		}
		m.stats = msg.stats
		m.cpuPrev = msg.cpu
		m.haveStats = true
		cmds = append(cmds, statsTickCmd(m.statsGen))
	case tickMsg:
		// Keep ticking only for the stream that is still running. Returning from
		// Update is enough to make Bubble Tea redraw the status bar.
		if m.isThinking && m.streamChan != nil && msg.ch == m.streamChan {
			cmds = append(cmds, tickCmd(m.streamChan))
		}

	case streamDoneMsg:
		if m.streamChan != nil && msg.ch == m.streamChan {
			m.isThinking = false
			m.streamChan = nil
			if m.cancelStream != nil {
				m.cancelStream()
			}
			m.dirty = false
			if len(m.pendingCalls) > 0 {
				// The model asked for tools: run them and let it carry on.
				toolCmd := m.runPendingTools()
				cmds = append(cmds, toolCmd)
			} else if last := len(m.messages) - 1; last >= 0 && m.messages[last].Role == "AI" {
				// Print how long the reply took under it.
				m.messages[last].Elapsed = formatDuration(time.Since(m.genStart))
			}
			// A nearly full context window is the moment to offer a summary.
			// It is said once per chat, and nothing happens by itself.
			if !m.compactHinted && m.contextPercent() >= compactHintPercent && len(m.messages) > compactKeepDefault+2 {
				m.compactHinted = true
				m.messages = append(m.messages, ChatMessage{Role: "System", Content: fmt.Sprintf(
					"Context %d%% full: :compact sums up the older part of this chat.", int(m.contextPercent()))})
			}
			// A model that had to wait for this reply is unloaded now.
			cmds = append(cmds, m.takeDeferredUnload())
			// Keep the chat on disk, so a crash or a closed terminal cannot
			// lose it. The next run offers it back.
			m.saveSession()
			m.updateViewport()
			if m.autoScroll {
				m.viewport.GotoBottom()
			} else {
				m.missedNew = true // the finished reply is above the view, too
			}
		}

	case instantUnloadMsg:
		switch {
		case !msg.ok:
			m.statusMsg = "Could not unload " + msg.model + ": " + msg.detail
			m.statusIsError = true
		case msg.detail != "":
			m.statusMsg = "Instant unload, " + msg.model + ": " + msg.detail
			m.statusIsError = false
		default:
			m.statusMsg = "Unloaded the previous model: " + msg.model
			m.statusIsError = false
		}
		cmds = append(cmds, clearStatusCmd(6*time.Second))

	case errMsg:
		// Instead of crashing, show the error and return to the previous state
		m.statusMsg = msg.err.Error()
		m.statusIsError = true
		m.models = nil // the old list may belong to a server we can no longer reach
		m.cloudInfo = nil
		m.listError = msg.err.Error()
		m.state = stateSelectModel // Go back to model selection so they can fix the host
		cmds = append(cmds, clearStatusCmd(5*time.Second))
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		// The Alpaca editor owns the keyboard while it is open: every key,
		// including Ctrl+C, means what its own help bar says.
		if m.state == stateAlpaca {
			next, cmd := m.alpaca.Update(msg)
			if a, ok := next.(AlpacaModel); ok {
				m.alpaca = a
			}
			return m, cmd
		}
		// Ctrl+C keeps its own meaning on the approval screen (never write),
		// so it goes to the exit question like everywhere else.
		if m.state == stateApproveWrite && msg.String() != "ctrl+c" {
			return m.updateApproveKey(msg)
		}
		next, keyCmd, handled := m.updateKeyA(msg, cmds)
		if handled {
			return next, keyCmd
		}
		return m.updateKeyB(msg, cmds)
	}

	return m, tea.Batch(cmds...)
}

// attachSavedFile puts a file the Alpaca editor wrote into the Attachment
// Manager and opens that list on the new row. The text comes from the disk, so
// edits that were not saved before the editor closed are not kept.
func (m *model) attachSavedFile(path, content string) {
	text := content
	if t, err := ReadEditableFile(path); err == nil {
		text = t
	}
	name := filepath.Base(path)
	for i := range m.attachments {
		if m.attachments[i].Path == path {
			m.attachments[i].Text = normalizeText(text, limitsOn())
			m.attachCursor = i
			m.state = stateAttachmentList
			m.statusMsg = "Updated: " + name
			return
		}
	}
	m.attachments = append(m.attachments, Attachment{
		Name: name,
		Path: path,
		Text: normalizeText(text, limitsOn()),
	})
	m.attachCursor = len(m.attachments) - 1
	m.state = stateAttachmentList
	m.statusMsg = "Attached: " + name
}
