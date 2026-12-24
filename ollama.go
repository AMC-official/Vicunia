package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/ledongthuc/pdf"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func fetchCapabilities(host, modelName string) tea.Cmd {
	return func() tea.Msg {
		maxCtx := 0

		// Preferred: ask Ollama itself. Recent versions return a "capabilities"
		// list, and model_info says how many context tokens the model supports.
		body, _ := json.Marshal(map[string]string{"model": modelName, "name": modelName})
		if resp, err := apiClient.Post(host+"/api/show", "application/json", bytes.NewReader(body)); err == nil {
			defer resp.Body.Close()
			var show OllamaShowRes
			if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&show) == nil {
				maxCtx = contextLengthFromInfo(show.ModelInfo)
				if len(show.Capabilities) > 0 {
					caps := modelCapabilitiesMsg{model: modelName, maxCtx: maxCtx}
					for _, c := range show.Capabilities {
						switch c {
						case "vision":
							caps.vision = true
						case "thinking":
							caps.thinking = true
						case "tools":
							caps.tools = true
						}
					}
					return caps
				}
			}
		}

		// Fallback for older servers: guess from the model name.
		name := strings.ToLower(modelName)
		vision := strings.Contains(name, "vision") || strings.Contains(name, "llava") || strings.Contains(name, "bakllava")
		thinking := strings.Contains(name, "deepseek-r1") || strings.Contains(name, "qwen") || strings.Contains(name, "marco-o1")
		tools := strings.Contains(name, "llama3.1") || strings.Contains(name, "llama3.2") || strings.Contains(name, "qwen")
		return modelCapabilitiesMsg{model: modelName, vision: vision, thinking: thinking, tools: tools, maxCtx: maxCtx}
	}
}

// contextLengthFromInfo reads "<architecture>.context_length" from the
// model_info object that /api/show returns. 0 means "unknown".
func contextLengthFromInfo(info map[string]interface{}) int {
	if arch, ok := info["general.architecture"].(string); ok {
		if v, ok := info[arch+".context_length"].(float64); ok {
			return int(v)
		}
	}
	for k, v := range info {
		if strings.HasSuffix(k, ".context_length") {
			if f, ok := v.(float64); ok {
				return int(f)
			}
		}
	}
	return 0
}
func waitForStream(ch chan OllamaGenerateRes) tea.Cmd {
	return func() tea.Msg {
		res, ok := <-ch
		if !ok {
			return streamDoneMsg{ch: ch}
		}
		return streamChunkMsg{ch: ch, Response: res.Response, Thinking: res.Thinking, Error: res.Error, ToolCalls: res.ToolCalls, Usage: res.Usage}
	}
}

// buildChatMessages turns the on-screen history into the message list Ollama
// expects. UI-only "System" notes are skipped; the system prompt goes first.
// Images are attached to the most recent user message only.
func buildChatMessages(history []ChatMessage, systemPrompt string, images []string) []OllamaChatMsg {
	var out []OllamaChatMsg
	if strings.TrimSpace(systemPrompt) != "" {
		out = append(out, OllamaChatMsg{Role: "system", Content: systemPrompt})
	}
	for _, h := range history {
		switch h.Role {
		case "You":
			content := h.Content
			if h.Context != "" {
				content = h.Context + "User Prompt: " + h.Content
			}
			out = append(out, OllamaChatMsg{Role: "user", Content: content, Images: h.Images})
		case "AI":
			content := strings.TrimSuffix(h.Content, " [Stopped by user]")
			if strings.TrimSpace(content) == "" && len(h.ToolCalls) == 0 {
				continue
			}
			out = append(out, OllamaChatMsg{Role: "assistant", Content: content, ToolCalls: h.ToolCalls})
		case "Summary":
			// A compacted chat sends the summary as a system message, so the
			// messages it replaced cost nothing.
			out = append(out, OllamaChatMsg{Role: "system", Content: h.Content})
		case "Tool":
			out = append(out, OllamaChatMsg{Role: "tool", ToolName: h.ToolName, ToolCallID: h.ToolCallID, Content: h.Content})
		}
	}
	if len(images) > 0 {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].Role == "user" {
				out[i].Images = images
				break
			}
		}
	}
	return out
}

// startGenerate streams a reply into ch and closes it when finished.
// Connection problems, HTTP errors and {"error": "..."} lines are reported to
// the UI, so a failed request never looks like an empty answer.
// keepAlive is the keep_alive value for this request ("5m" and so on). An
// empty value leaves the choice to the server.
func startGenerate(ctx context.Context, host, modelName string, msgs []OllamaChatMsg, think *bool, options map[string]interface{}, keepAlive string, tools []ToolDef, ch chan OllamaGenerateRes) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)

		// send returns false if the stream was cancelled while waiting.
		send := func(res OllamaGenerateRes) bool {
			select {
			case ch <- res:
				return true
			case <-ctx.Done():
				return false
			}
		}

		reqBody, err := json.Marshal(OllamaChatReq{
			Model:     modelName,
			Messages:  msgs,
			Stream:    true,
			Think:     think,
			KeepAlive: keepAlive,
			Options:   options,
			Tools:     tools,
		})
		if err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}

		req, err := http.NewRequestWithContext(ctx, "POST", host+"/api/chat", bytes.NewBuffer(reqBody))
		if err != nil {
			send(OllamaGenerateRes{Error: err.Error()})
			return nil
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				send(OllamaGenerateRes{Error: fmt.Sprintf("failed to reach %s: %v", host, err)})
			}
			return nil
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			detail := strings.TrimSpace(string(body))
			var e struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(body, &e) == nil && e.Error != "" {
				detail = e.Error
			}
			send(OllamaGenerateRes{Error: fmt.Sprintf("Ollama answered %s: %s", resp.Status, detail)})
			return nil
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			var line OllamaChatRes
			if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
				continue
			}
			if line.Error != "" {
				send(OllamaGenerateRes{Error: line.Error})
				return nil
			}
			if line.Message.Content != "" || line.Message.Thinking != "" || len(line.Message.ToolCalls) > 0 {
				if !send(OllamaGenerateRes{Response: line.Message.Content, Thinking: line.Message.Thinking, ToolCalls: line.Message.ToolCalls}) {
					return nil
				}
			}
			if line.Done && (line.PromptEvalCount > 0 || line.EvalCount > 0) {
				u := &UsageInfo{Prompt: line.PromptEvalCount, Completion: line.EvalCount}
				if line.EvalDuration > 0 {
					u.TokensPerSec = float64(line.EvalCount) / (float64(line.EvalDuration) / 1e9)
				}
				if !send(OllamaGenerateRes{Usage: u}) {
					return nil
				}
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			send(OllamaGenerateRes{Error: "connection lost: " + err.Error()})
		}
		return nil
	}
}

func loadHistoryFiles() tea.Msg {
	return historyFilesMsg{files: loadHistoryFileList()}
}

// --- File Parsing Helpers ---
func readTextFile(path string, capped bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Read at most maxAttachBytes, so a huge file cannot fill up memory
	// (unless the user turned the limits off with :limits off).
	// normalizeText cuts the text to maxAttachChars later anyway.
	data, err := io.ReadAll(limitedReader(f, maxAttachBytes, capped))
	return string(data), err
}

func readPDF(path string, capped bool) (string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Reader.GetPlainText builds the whole document in memory before it
	// returns, so this cap would come too late. Read page by page and stop
	// when the cap is hit; the text is cut to maxAttachChars later anyway.
	limit := int64(-1) // no limit (the user turned :limits off)
	if capped {
		limit = maxAttachBytes
	}
	var buf bytes.Buffer
	for i := 1; i <= r.NumPage(); i++ {
		text, err := r.Page(i).GetPlainText(nil)
		if err != nil {
			return "", err
		}
		if limit >= 0 && int64(buf.Len())+int64(len(text)) > limit {
			// Keep only what the cap still allows, then stop reading pages.
			if left := limit - int64(buf.Len()); left > 0 {
				buf.WriteString(text[:left])
			}
			break
		}
		buf.WriteString(text)
	}
	return buf.String(), nil
}

func extractXMLFromZip(path, targetFile string, capped bool) (string, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == targetFile {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			// LimitReader also stops a zip bomb (a small zip that expands huge).
			data, err := io.ReadAll(limitedReader(rc, maxXMLBytes, capped))
			return string(data), err
		}
	}
	return "", fmt.Errorf("could not find %s", targetFile)
}

func stripXML(xmlContent string) string {
	decoder := xml.NewDecoder(strings.NewReader(xmlContent))
	var textBuilder strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		if t, ok := token.(xml.CharData); ok {
			text := strings.TrimSpace(string(t))
			if text != "" {
				textBuilder.WriteString(text + " ")
			}
		}
	}
	return textBuilder.String()
}

// cutText caps text at maxAttachChars (plus a marker) when capped is true.
func cutText(s string, capped bool) string {
	if capped && len(s) > maxAttachChars {
		return strings.ToValidUTF8(s[:maxAttachChars], "") + "\n...[TRUNCATED]..."
	}
	return s
}

// normalizeText flattens whitespace and caps the size of attachment text.
func normalizeText(content string, capped bool) string {
	content = strings.Join(strings.Fields(content), " ")
	return cutText(content, capped)
}

func processFile(path string) tea.Msg {
	path = strings.TrimSpace(path)
	path = strings.Trim(path, `"'`)
	path = strings.ReplaceAll(path, `\ `, " ") // terminals escape spaces in dragged paths
	path = filepath.Clean(path)
	ext := strings.ToLower(filepath.Ext(path))
	capped := limitsOn() // one decision for the whole attach

	var content string
	var err error
	isImage := false
	base64Str := ""

	switch {
	case textExts[ext]:
		content, err = readTextFile(path, capped)
	case ext == ".pdf":
		content, err = readPDF(path, capped)
	case ext == ".docx":
		var xmlStr string
		xmlStr, err = extractXMLFromZip(path, "word/document.xml", capped)
		if err == nil {
			content = stripXML(xmlStr)
		}
	case ext == ".odt":
		var xmlStr string
		xmlStr, err = extractXMLFromZip(path, "content.xml", capped)
		if err == nil {
			content = stripXML(xmlStr)
		}
	case ext == ".abw":
		var xmlStr string
		xmlStr, err = readTextFile(path, capped)
		if err == nil {
			content = stripXML(xmlStr)
		}
	case ext == ".png", ext == ".jpg", ext == ".jpeg", ext == ".webp":
		isImage = true
		f, errOpen := os.Open(path)
		if errOpen != nil {
			err = errOpen
			break
		}
		data, errRead := io.ReadAll(limitedReader(f, maxImageBytes+1, capped))
		f.Close()
		if errRead != nil {
			err = errRead
		} else if capped && int64(len(data)) > maxImageBytes {
			err = fmt.Errorf("image is too large (max %d MB)", maxImageBytes/1024/1024)
		} else {
			base64Str = base64.StdEncoding.EncodeToString(data)
		}
	default:
		return fileErrorMsg{err: fmt.Sprintf("unsupported file type: %s", ext)}
	}

	if err != nil {
		return fileErrorMsg{err: err.Error()}
	}

	if !isImage {
		content = normalizeText(content, capped)
	} else {
		content = "[Image Data]"
	}

	return fileAttachedMsg{attachment: Attachment{Name: filepath.Base(path), Path: path, Text: content, IsImage: isImage, Base64: base64Str}}
}

// --- Ollama server version detection ---

// minOllamaVersion is the lowest Ollama version this build requires. It is
// configurable through the environment so no version is hard-coded here.
var minOllamaVersion = strings.TrimSpace(os.Getenv("OLLAMA_TUI_MIN_OLLAMA_VERSION"))

// ollamaVersionResponse is the body of GET /api/version.
type ollamaVersionResponse struct {
	Version string `json:"version"`
}

// fetchOllamaVersion asks the configured Ollama server for its version.
// It uses the shared apiClient and the configured server URL.
func fetchOllamaVersion(host string) (string, error) {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	if host == "" {
		host = defaultHost
	}
	resp, err := apiClient.Get(host + "/api/version")
	if err != nil {
		return "", fmt.Errorf("failed to reach %s: %w", host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("Ollama answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var payload ollamaVersionResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("invalid JSON from %s: %w", host, err)
	}
	v := strings.TrimSpace(payload.Version)
	if v == "" {
		return "", fmt.Errorf("missing version field from %s", host)
	}
	if !validOllamaVersion(v) {
		return "", fmt.Errorf("unexpected version format: %q", v)
	}
	return v, nil
}

// fetchVersion is an alias kept for callers that use the shorter name.
func fetchVersion(host string) (string, error) { return fetchOllamaVersion(host) }

// getOllamaVersion is an alias kept for callers that use the getter-style name.
func getOllamaVersion(host string) (string, error) { return fetchOllamaVersion(host) }

// validOllamaVersion accepts simple dotted (pre)release versions such as 0.5.1.
func validOllamaVersion(v string) bool {
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if v == "" {
		return false
	}
	// split off pre-release / build metadata
	core := v
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	if core == "" {
		return false
	}
	for _, part := range strings.Split(core, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// versionComponents turns a version string into its numeric parts.
func versionComponents(v string) []int {
	v = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
	core := v
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	var out []int
	for _, part := range strings.Split(core, ".") {
		n := 0
		for _, r := range part {
			if r < '0' || r > '9' {
				n = 0
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

// compareVersions reports -1, 0 or 1 for a < b, a == b, a > b.
func compareVersions(a, b string) int {
	pa, pb := versionComponents(a), versionComponents(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	// A release version sorts after its pre-release counterpart.
	aPre := strings.Contains(a, "-")
	bPre := strings.Contains(b, "-")
	if aPre && !bPre {
		return -1
	}
	if !aPre && bPre {
		return 1
	}
	return 0
}

// compareVersion is an alias for compareVersions.
func compareVersion(a, b string) int { return compareVersions(a, b) }

// compareSemver is an alias for compareVersions.
func compareSemver(a, b string) int { return compareVersions(a, b) }

// versionCompare is an alias for compareVersions.
func versionCompare(a, b string) int { return compareVersions(a, b) }

// semverCompare is an alias for compareVersions.
func semverCompare(a, b string) int { return compareVersions(a, b) }

// versionLess reports whether a is older than b.
func versionLess(a, b string) bool { return compareVersions(a, b) < 0 }

// versionGreaterThan reports whether a is newer than b.
func versionGreaterThan(a, b string) bool { return compareVersions(a, b) > 0 }

// versionEqual reports whether a and b are the same version.
func versionEqual(a, b string) bool { return compareVersions(a, b) == 0 }

// ollamaCompatibilityStatus returns "compatible", "incompatible" or "unknown".
func ollamaCompatibilityStatus(detected, minimum string, err error) string {
	if err != nil || strings.TrimSpace(detected) == "" {
		return "unknown"
	}
	if strings.TrimSpace(minimum) == "" {
		return "unknown"
	}
	if compareVersions(detected, minimum) >= 0 {
		return "compatible"
	}
	return "incompatible"
}

// detectOllamaVersion stores the detected version on the model.
func (m *model) detectOllamaVersion() {
	if m == nil || m.isCloud() {
		m.ollamaVersion = ""
		m.ollamaVersionErr = nil
		return
	}
	v, err := fetchOllamaVersion(m.host)
	m.ollamaVersion = v
	m.ollamaVersionErr = err
}

// detectVersion is an alias for detectOllamaVersion.
func (m *model) detectVersion() { m.detectOllamaVersion() }
