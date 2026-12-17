package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPIEventJSONRoundTrip(t *testing.T) {
	ev := apiEvent{Type: "token", Text: "hello"}
	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var got apiEvent
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "token" || got.Text != "hello" {
		t.Fatalf("got %+v", got)
	}

	// pending_change with files
	ev2 := apiEvent{Type: "pending_change", Files: []apiPendingFile{{Path: "a.go", Action: "write", Valid: true}}}
	data2, _ := json.Marshal(ev2)
	var got2 apiEvent
	json.Unmarshal(data2, &got2)
	if len(got2.Files) != 1 || got2.Files[0].Path != "a.go" {
		t.Fatalf("files: %+v", got2.Files)
	}
}

func newTestAPIServer() *apiServer {
	m := model{backend: backendOllama, host: "http://localhost:11434", systemPrompt: "sys"}
	m.models = []string{"test:1b"}
	m.cursor = 0
	m.supportsThinking = true
	m.supportsTools = true
	m.config = Config{Backend: backendOllama}
	srv := &apiServer{m: m, approveCh: make(chan apiApproveReq, 1)}
	return srv
}

func TestAPIStatus(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	srv.m.useThinking = true
	srv.m.useTools = false
	writesEnabled.Store(true)

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	rr := httptest.NewRecorder()
	srv.handleStatus(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status code %d", rr.Code)
	}
	var got map[string]interface{}
	json.Unmarshal(rr.Body.Bytes(), &got)
	if got["backend"] != backendOllama {
		t.Fatalf("backend = %v", got["backend"])
	}
	if got["model"] != "test:1b" {
		t.Fatalf("model = %v", got["model"])
	}
	if got["thinking"] != true {
		t.Fatalf("thinking = %v", got["thinking"])
	}
	if got["writes"] != true {
		t.Fatalf("writes = %v", got["writes"])
	}
}

func TestAPIConfigStateChanges(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	body := map[string]interface{}{"thinking": true, "tools": true, "writes": true}
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	if !srv.m.useThinking {
		t.Error("thinking not set")
	}
	if !srv.m.useTools {
		t.Error("tools not set")
	}
	if !writeToolsOn() {
		t.Error("writes not set")
	}
	// model/backend unchanged
	if srv.m.backend != backendOllama {
		t.Errorf("backend changed: %s", srv.m.backend)
	}
}

func TestAPICancel(t *testing.T) {
	srv := newTestAPIServer()
	called := false
	srv.cancel = func() { called = true }
	req := httptest.NewRequest(http.MethodPost, "/cancel", nil)
	rr := httptest.NewRecorder()
	srv.handleCancel(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	if !called {
		t.Error("cancel not called")
	}
}

func TestAPISessionLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	called := false
	srv.cancel = func() { called = true }
	srv.m.isThinking = true

	body := map[string]interface{}{
		"messages": []map[string]interface{}{
			{"role": "user", "content": "hi"},
			{"role": "assistant", "content": "hello", "thinking": "thought", "tool_calls": []map[string]interface{}{{"id": "1", "function": map[string]interface{}{"name": "calculate", "arguments": map[string]interface{}{"expression": "1+1"}}}}},
			{"role": "tool", "content": "2", "tool_name": "calculate", "tool_call_id": "1"},
		},
		"settings": map[string]interface{}{
			"system": "be brief", "temperature": 0.2, "top_p": 0.8, "top_k": 12,
			"context_tokens": 2048, "thinking": true, "tools": true, "writes": true,
			"model": "qwen3:8b", "backend": "ollama",
		},
	}
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/session/load", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleSessionLoad(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	if !called {
		t.Error("session load did not cancel the active reply")
	}
	if srv.m.isThinking {
		t.Error("still generating after session load")
	}
	var got map[string]interface{}
	json.Unmarshal(rr.Body.Bytes(), &got)
	if got["loaded"] != true {
		t.Errorf("loaded = %v", got["loaded"])
	}
	if got["message_count"] != float64(3) {
		t.Errorf("message_count = %v", got["message_count"])
	}
	if len(srv.m.messages) != 3 {
		t.Fatalf("messages = %d", len(srv.m.messages))
	}
	if srv.m.messages[0].Role != "You" || srv.m.messages[1].Role != "AI" || srv.m.messages[2].Role != "Tool" {
		t.Errorf("roles = %q %q %q", srv.m.messages[0].Role, srv.m.messages[1].Role, srv.m.messages[2].Role)
	}
	if srv.m.messages[1].Thinking != "thought" || len(srv.m.messages[1].ToolCalls) != 1 {
		t.Errorf("AI message lost thinking or tool calls: %+v", srv.m.messages[1])
	}
	if srv.m.messages[2].ToolName != "calculate" || srv.m.messages[2].ToolCallID != "1" {
		t.Errorf("tool result lost its call info: %+v", srv.m.messages[2])
	}
	if srv.m.config.SystemPrompt != "be brief" || srv.m.config.NumCtx != 2048 {
		t.Errorf("settings not applied: %+v", srv.m.config)
	}
	if !srv.m.useThinking || !srv.m.useTools || !writeToolsOn() {
		t.Errorf("toggles not applied: thinking=%v tools=%v writes=%v", srv.m.useThinking, srv.m.useTools, writeToolsOn())
	}

	// GET /session must return the full message fields too.
	req2 := httptest.NewRequest(http.MethodGet, "/session", nil)
	rr2 := httptest.NewRecorder()
	srv.handleSession(rr2, req2)
	var sess struct {
		Messages []ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	if len(sess.Messages) != 3 || sess.Messages[1].Thinking != "thought" || len(sess.Messages[1].ToolCalls) != 1 || sess.Messages[2].ToolName != "calculate" {
		t.Errorf("session reply lost fields: %+v", sess.Messages)
	}
}

func TestAPIMethodNotAllowed(t *testing.T) {
	srv := newTestAPIServer()
	for _, tc := range []struct {
		path string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{"/status", srv.handleStatus},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		rr := httptest.NewRecorder()
		tc.fn(rr, req)
		if rr.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: code %d", tc.path, rr.Code)
		}
	}
}

func TestAPIConfigValidationAndPartial(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	srv.m.modelMaxCtx = 4096

	// partial update: only temperature changes
	b, _ := json.Marshal(map[string]interface{}{"temperature": 0.5})
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	var got map[string]interface{}
	json.Unmarshal(rr.Body.Bytes(), &got)
	if srv.m.config.Temperature == nil || *srv.m.config.Temperature != 0.5 {
		t.Fatalf("temperature not applied: %+v", srv.m.config.Temperature)
	}
	res, _ := got["results"].(map[string]interface{})
	tr, _ := res["temperature"].(map[string]interface{})
	if tr["status"] != "applied" {
		t.Fatalf("temperature result = %+v", tr)
	}

	// bad value rejected, state unchanged
	b, _ = json.Marshal(map[string]interface{}{"temperature": 3.0})
	req = httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr = httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if srv.m.config.Temperature == nil || *srv.m.config.Temperature != 0.5 {
		t.Fatalf("rejected value changed state: %+v", srv.m.config.Temperature)
	}
	json.Unmarshal(rr.Body.Bytes(), &got)
	res, _ = got["results"].(map[string]interface{})
	tr, _ = res["temperature"].(map[string]interface{})
	if tr["status"] != "rejected" {
		t.Fatalf("temperature not rejected: %+v", tr)
	}

	// context_tokens accepted
	b, _ = json.Marshal(map[string]interface{}{"context_tokens": 2048})
	req = httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr = httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if srv.m.config.NumCtx != 2048 {
		t.Fatalf("context_tokens not applied: %d", srv.m.config.NumCtx)
	}
	json.Unmarshal(rr.Body.Bytes(), &got)
	if _, ok := got["note"]; !ok {
		t.Error("expected reload note")
	}

	// context_tokens too small rejected
	b, _ = json.Marshal(map[string]interface{}{"context_tokens": 100})
	req = httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr = httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if srv.m.config.NumCtx != 2048 {
		t.Fatalf("rejected context changed state: %d", srv.m.config.NumCtx)
	}

	// reset to default via 0
	b, _ = json.Marshal(map[string]interface{}{"context_tokens": 0})
	req = httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr = httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if srv.m.config.NumCtx != 0 {
		t.Fatalf("context not reset: %d", srv.m.config.NumCtx)
	}
}

func TestAPIConfigResetToDefaultNull(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	v := 0.7
	srv.m.config.Temperature = &v
	topP := 0.9
	srv.m.config.TopP = &topP

	b, _ := json.Marshal(map[string]interface{}{"temperature": nil, "top_p": nil})
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	if srv.m.config.Temperature != nil {
		t.Error("temperature not reset")
	}
	if srv.m.config.TopP != nil {
		t.Error("top_p not reset")
	}
	var got map[string]interface{}
	json.Unmarshal(rr.Body.Bytes(), &got)
	res, _ := got["results"].(map[string]interface{})
	tr, _ := res["temperature"].(map[string]interface{})
	if tr["status"] != "applied" {
		t.Fatalf("temperature result = %+v", tr)
	}
}

func TestAPIConfigOldClient(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	b, _ := json.Marshal(map[string]interface{}{"thinking": true, "tools": true, "writes": true})
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	if !srv.m.useThinking || !srv.m.useTools || !writeToolsOn() {
		t.Error("old client toggles not applied")
	}
	// no generation settings touched
	if srv.m.config.Temperature != nil || srv.m.config.TopP != nil || srv.m.config.TopK != nil || srv.m.config.NumCtx != 0 {
		t.Error("old client changed settings")
	}
}

func TestAPIConfigIgnoredOnCloud(t *testing.T) {
	srv := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	srv.m.backend = backendOpenRouter
	srv.m.models = []string{"m"}
	srv.m.cursor = 0
	srv.m.config.Backend = backendOpenRouter

	b, _ := json.Marshal(map[string]interface{}{"context_tokens": 4096, "top_k": 10})
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr := httptest.NewRecorder()
	srv.handleConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rr.Code, rr.Body.String())
	}
	var got map[string]interface{}
	json.Unmarshal(rr.Body.Bytes(), &got)
	res, _ := got["results"].(map[string]interface{})
	cr, _ := res["context_tokens"].(map[string]interface{})
	if cr["status"] != "ignored" {
		t.Fatalf("context_tokens not ignored on cloud: %+v", cr)
	}
	// top_k supported on openrouter -> applied
	tr, _ := res["top_k"].(map[string]interface{})
	if tr["status"] != "applied" {
		t.Fatalf("top_k not applied on openrouter: %+v", tr)
	}

	// OpenAI ignores top_k
	srv2 := newTestAPIServer()
	defer func() { writesEnabled.Store(false) }()
	srv2.m.backend = backendOpenAI
	srv2.m.models = []string{"m"}
	srv2.m.cursor = 0
	srv2.m.config.Backend = backendOpenAI
	b, _ = json.Marshal(map[string]interface{}{"top_k": 10})
	req = httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(b))
	rr = httptest.NewRecorder()
	srv2.handleConfig(rr, req)
	json.Unmarshal(rr.Body.Bytes(), &got)
	res, _ = got["results"].(map[string]interface{})
	tr, _ = res["top_k"].(map[string]interface{})
	if tr["status"] != "ignored" {
		t.Fatalf("top_k not ignored on openai: %+v", tr)
	}
}
