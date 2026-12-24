package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockMemory replaces the hardware and model-size checks with fixed numbers.
func mockMemory(t *testing.T, ramTotal, modelSize int64) {
	t.Helper()
	oldMem, oldModel := instantUnloadMemoryProbe, instantUnloadModelProbe
	instantUnloadMemoryProbe = func() (int64, int64) { return ramTotal, ramTotal }
	instantUnloadModelProbe = func(string, string) int64 { return modelSize }
	resetInstantUnloadCache()
	t.Cleanup(func() {
		instantUnloadMemoryProbe, instantUnloadModelProbe = oldMem, oldModel
		resetInstantUnloadCache()
	})
}

// isolateConfig keeps the tests away from the real config file.
func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), ".config"))
}

func boolPtr(v bool) *bool { return &v }

func TestDefaultIdleTimeoutIsFiveMinutes(t *testing.T) {
	if got := idleTimeoutMinutes(Config{}); got != 5 {
		t.Fatalf("default timeout = %d, want 5", got)
	}
	if got := ollamaKeepAlive(Config{}); got != "5m" {
		t.Fatalf("default keep_alive = %q, want 5m", got)
	}
	if got := ollamaKeepAlive(Config{ModelIdleTimeoutMinutes: 30}); got != "30m" {
		t.Fatalf("stored keep_alive = %q, want 30m", got)
	}
}

func TestAutoInstantUnloadWeakHardware(t *testing.T) {
	on, why := instantUnloadDefault(4<<30, 0)
	if !on || !strings.Contains(why, "RAM") {
		t.Fatalf("weak hardware default = %v (%q), want on", on, why)
	}
}

func TestAutoInstantUnloadLargeModel(t *testing.T) {
	on, _ := instantUnloadDefault(64<<30, 40<<30)
	if !on {
		t.Fatal("a model that takes most of the RAM must turn instant unload on by default")
	}
}

func TestAutoInstantUnloadNoPressure(t *testing.T) {
	on, _ := instantUnloadDefault(64<<30, 4<<30)
	if on {
		t.Fatal("no memory pressure must keep Ollama's normal keep-alive")
	}
	if on, _ := instantUnloadDefault(0, 0); on {
		t.Fatal("unknown hardware must keep Ollama's normal keep-alive")
	}
}

func TestExplicitInstantUnloadPersists(t *testing.T) {
	isolateConfig(t)
	mockMemory(t, 4<<30, 0) // weak hardware would say on
	for _, want := range []bool{true, false} {
		cfg := Config{InstantUnload: boolPtr(want)}
		saveConfig(cfg)
		loaded := loadConfig()
		if loaded.InstantUnload == nil || *loaded.InstantUnload != want {
			t.Fatalf("saved %v, loaded %+v", want, loaded.InstantUnload)
		}
		if got, auto, _ := (model{config: loaded}).instantUnloadState(); got != want || auto {
			t.Fatalf("state = %v automatic=%v, want %v manual", got, auto, want)
		}
	}
}

func TestAutomaticDefaultNeverOverridesManualChoice(t *testing.T) {
	mockMemory(t, 64<<30, 4<<30) // strong hardware would say off
	m := model{config: Config{InstantUnload: boolPtr(true)}, host: "http://localhost:1"}
	m.models = []string{"big:70b"}
	if on, auto, _ := m.instantUnloadState(); !on || auto {
		t.Fatalf("manual on = %v automatic=%v", on, auto)
	}

	mockMemory(t, 2<<30, 0) // weak hardware would say on
	m.config.InstantUnload = boolPtr(false)
	if on, auto, _ := m.instantUnloadState(); on || auto {
		t.Fatalf("manual off = %v automatic=%v", on, auto)
	}
}

func TestAutomaticDefaultIsReportedAsAutomatic(t *testing.T) {
	mockMemory(t, 2<<30, 0)
	m := model{config: Config{}, host: "http://localhost:11434"}
	m.models = []string{"small:1b"}
	on, auto, why := m.instantUnloadState()
	if !on || !auto || why == "" {
		t.Fatalf("automatic state = %v automatic=%v why=%q", on, auto, why)
	}
	if got := instantUnloadText(on, auto); got != "on (automatic)" {
		t.Fatalf("text = %q", got)
	}
}

func TestIdleTimeoutValidationAndPersistence(t *testing.T) {
	isolateConfig(t)
	m := model{config: Config{}, host: "http://localhost:11434"}

	m.consoleIdleTimeout("0")
	if !strings.Contains(strings.Join(m.consoleLines, "\n"), idleTimeoutRangeError) {
		t.Fatalf("0 minutes must be rejected: %v", m.consoleLines)
	}
	m.consoleIdleTimeout("1441")
	if !strings.Contains(strings.Join(m.consoleLines, "\n"), idleTimeoutRangeError) {
		t.Fatalf("1441 minutes must be rejected: %v", m.consoleLines)
	}
	m.consoleLines = nil
	m.consoleIdleTimeout("10")
	if m.config.ModelIdleTimeoutMinutes != 10 {
		t.Fatalf("stored timeout = %d, want 10", m.config.ModelIdleTimeoutMinutes)
	}
	if got := loadConfig().ModelIdleTimeoutMinutes; got != 10 {
		t.Fatalf("saved timeout = %d, want 10", got)
	}
	if got := ollamaKeepAlive(loadConfig()); got != "10m" {
		t.Fatalf("keep_alive = %q, want 10m", got)
	}
}

func TestInstantUnloadConsoleCommand(t *testing.T) {
	isolateConfig(t)
	mockMemory(t, 64<<30, 0)
	m := model{config: Config{}, host: "http://localhost:11434"}

	m.consoleInstantUnload("maybe")
	if !strings.Contains(strings.Join(m.consoleLines, "\n"), instantUnloadUsage) {
		t.Fatalf("bad argument must show the usage: %v", m.consoleLines)
	}
	m.consoleLines = nil
	m.consoleInstantUnload("on")
	if m.config.InstantUnload == nil || !*m.config.InstantUnload {
		t.Fatal(":instant-unload on was not saved")
	}
	if got := loadConfig().InstantUnload; got == nil || !*got {
		t.Fatal(":instant-unload on did not persist")
	}
	m.consoleInstantUnload("off")
	if got := loadConfig().InstantUnload; got == nil || *got {
		t.Fatal(":instant-unload off did not persist")
	}
}

// fakeOllama records the requests it gets and answers like Ollama.
type fakeOllama struct {
	mu       sync.Mutex
	loaded   []runningModel
	genCalls []map[string]interface{}
}

func (f *fakeOllama) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ps":
			f.mu.Lock()
			models := f.loaded
			f.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]interface{}{"models": models})
		case "/api/generate":
			var body map[string]interface{}
			json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.genCalls = append(f.genCalls, body)
			f.mu.Unlock()
			io.WriteString(w, `{"done":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestOllamaRequestsCarryKeepAlive(t *testing.T) {
	var got map[string]interface{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = body
		mu.Unlock()
		io.WriteString(w, `{"done":true}`+"\n")
	}))
	defer srv.Close()

	run := func(cfg Config) map[string]interface{} {
		ch := make(chan OllamaGenerateRes, 4)
		done := make(chan struct{})
		go func() {
			startGenerate(context.Background(), srv.URL, "m", nil, nil, nil, ollamaKeepAlive(cfg), nil, ch)()
			close(done)
		}()
		for range ch {
		}
		<-done
		mu.Lock()
		defer mu.Unlock()
		return got
	}

	if body := run(Config{}); body["keep_alive"] != "5m" {
		t.Fatalf("default keep_alive = %v, want 5m", body["keep_alive"])
	}
	if body := run(Config{ModelIdleTimeoutMinutes: 20}); body["keep_alive"] != "20m" {
		t.Fatalf("stored keep_alive = %v, want 20m", body["keep_alive"])
	}
}

func TestSwitchingModelsUnloadsPreviousWhenEnabled(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "old:1b"}}}
	srv := fake.server()
	defer srv.Close()

	m := model{config: Config{InstantUnload: boolPtr(true)}, host: srv.URL, backend: backendOllama}
	m.models = []string{"old:1b", "new:2b"}
	m.cursor = 0

	cmd := m.modelSwitchUnload("old:1b", "new:2b")
	if cmd == nil {
		t.Fatal("instant unload on must unload the previous model")
	}
	msg, ok := cmd().(instantUnloadMsg)
	if !ok || !msg.ok || msg.model != "old:1b" {
		t.Fatalf("unload msg = %+v", msg)
	}
	if len(fake.genCalls) != 1 {
		t.Fatalf("generate calls = %d, want 1", len(fake.genCalls))
	}
	call := fake.genCalls[0]
	if call["model"] != "old:1b" || call["keep_alive"] != float64(0) || call["prompt"] != "" {
		t.Fatalf("unload body = %+v", call)
	}
}

func TestSwitchingModelsDoesNotUnloadWhenDisabled(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "old:1b"}}}
	srv := fake.server()
	defer srv.Close()

	m := model{config: Config{InstantUnload: boolPtr(false)}, host: srv.URL, backend: backendOllama}
	m.models = []string{"old:1b", "new:2b"}
	if cmd := m.modelSwitchUnload("old:1b", "new:2b"); cmd != nil {
		t.Fatal("instant unload off must send no unload request")
	}
	if len(fake.genCalls) != 0 {
		t.Fatalf("generate calls = %d, want 0", len(fake.genCalls))
	}
}

func TestSelectingTheSameModelDoesNotUnload(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "same:1b"}}}
	srv := fake.server()
	defer srv.Close()

	m := model{config: Config{InstantUnload: boolPtr(true)}, host: srv.URL, backend: backendOllama}
	m.models = []string{"same:1b"}
	m.cursor = 0
	if cmd := m.modelSwitchUnload("same:1b", "same:1b"); cmd != nil {
		t.Fatal("the active model must not be unloaded")
	}
	if len(fake.genCalls) != 0 {
		t.Fatalf("generate calls = %d, want 0", len(fake.genCalls))
	}
}

func TestActiveGenerationIsNotInterrupted(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "old:1b"}}}
	srv := fake.server()
	defer srv.Close()

	m := model{config: Config{InstantUnload: boolPtr(true)}, host: srv.URL, backend: backendOllama, isThinking: true}
	m.models = []string{"old:1b", "new:2b"}

	if cmd := m.modelSwitchUnload("old:1b", "new:2b"); cmd != nil {
		t.Fatal("no unload while a reply is being generated")
	}
	if len(fake.genCalls) != 0 {
		t.Fatalf("generate calls = %d, want 0", len(fake.genCalls))
	}
	if m.unloadAfterReply != "old:1b" {
		t.Fatalf("deferred unload = %q, want old:1b", m.unloadAfterReply)
	}
	m.isThinking = false
	cmd := m.takeDeferredUnload()
	if cmd == nil {
		t.Fatal("the deferred unload must run after the reply")
	}
	if msg, ok := cmd().(instantUnloadMsg); !ok || !msg.ok {
		t.Fatalf("deferred unload msg = %+v", msg)
	}
	if m.unloadAfterReply != "" {
		t.Fatal("the deferred unload must be cleared")
	}
}

func TestBackendSwitchDoesNotUnloadOllamaModels(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "old:1b"}}}
	srv := fake.server()
	defer srv.Close()

	m := model{config: Config{InstantUnload: boolPtr(true)}, host: srv.URL, backend: backendOpenRouter}
	m.models = []string{"old:1b", "new:2b"}
	if cmd := m.modelSwitchUnload("old:1b", "new:2b"); cmd != nil {
		t.Fatal("cloud backends must not unload Ollama models")
	}
	if len(fake.genCalls) != 0 {
		t.Fatalf("generate calls = %d, want 0", len(fake.genCalls))
	}
}

func TestUnloadSkipsModelsThatAreNotLoaded(t *testing.T) {
	fake := &fakeOllama{}
	srv := fake.server()
	defer srv.Close()

	detail, ok := unloadModelNow(srv.URL, "never:1b")
	if !ok || !strings.Contains(detail, "not loaded") {
		t.Fatalf("unloaded a model that was not loaded: %q ok=%v", detail, ok)
	}
	if len(fake.genCalls) != 0 {
		t.Fatal("no unload request for a model that is not loaded")
	}
}

func TestUnloadReportsServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	if detail, ok := unloadModelNow(srv.URL, "any:1b"); ok || detail == "" {
		t.Fatalf("a failed unload must be reported: %q ok=%v", detail, ok)
	}
}

func TestExistingUnloadCommandStillWorks(t *testing.T) {
	fake := &fakeOllama{loaded: []runningModel{{Name: "old:1b"}}}
	srv := fake.server()
	defer srv.Close()

	msg, ok := consoleUnload(srv.URL, "")().(consoleOutMsg)
	if !ok {
		t.Fatal("unexpected message type")
	}
	if !strings.Contains(strings.Join(msg.lines, "\n"), "✓ Unloaded old:1b") {
		t.Fatalf("unload output = %v", msg.lines)
	}
	if len(fake.genCalls) != 1 {
		t.Fatalf("generate calls = %d, want 1", len(fake.genCalls))
	}
}

func TestAPIMemoryReadsAndWrites(t *testing.T) {
	isolateConfig(t)
	mockMemory(t, 64<<30, 0)
	srv := newTestAPIServer()

	get := func() map[string]interface{} {
		rr := httptest.NewRecorder()
		srv.routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/memory", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /memory = %d", rr.Code)
		}
		var got map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &got)
		return got
	}
	post := func(body map[string]interface{}) map[string]interface{} {
		b, _ := json.Marshal(body)
		rr := httptest.NewRecorder()
		srv.routes().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/memory", strings.NewReader(string(b))))
		var got map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &got)
		return got
	}
	_ = post // used below

	got := get()
	if got["idle_timeout_minutes"] != float64(5) {
		t.Fatalf("default timeout over API = %v", got["idle_timeout_minutes"])
	}
	if got["instant_unload_preference"] != "auto" || got["instant_unload_automatic"] != true {
		t.Fatalf("default preference = %v automatic=%v", got["instant_unload_preference"], got["instant_unload_automatic"])
	}

	post(map[string]interface{}{"instant_unload": false, "idle_timeout_minutes": 30})
	if srv.m.config.InstantUnload == nil || *srv.m.config.InstantUnload {
		t.Fatal("API did not save instant_unload=false")
	}
	if got := loadConfig(); got.ModelIdleTimeoutMinutes != 30 || got.InstantUnload == nil || *got.InstantUnload {
		t.Fatalf("API values did not persist: %+v", got)
	}
	got = get()
	if got["instant_unload"] != false || got["instant_unload_automatic"] != false || got["idle_timeout_minutes"] != float64(30) {
		t.Fatalf("API read back = %+v", got)
	}
	if got["keep_alive"] != "30m" {
		t.Fatalf("keep_alive over API = %v", got["keep_alive"])
	}

	rr := httptest.NewRecorder()
	srv.routes().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/memory", strings.NewReader(`{"idle_timeout_minutes":0}`)))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "1 and 1440") {
		t.Fatalf("invalid timeout: %d %s", rr.Code, rr.Body.String())
	}
}

func TestAPIConfigMemoryFields(t *testing.T) {
	isolateConfig(t)
	mockMemory(t, 2<<30, 0)
	srv := newTestAPIServer()

	post := func(body string) map[string]interface{} {
		rr := httptest.NewRecorder()
		srv.routes().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/config", strings.NewReader(body)))
		var got map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &got)
		return got
	}

	got := post(`{"instant_unload": true, "idle_timeout_minutes": 45}`)
	applied, _ := got["applied"].(map[string]interface{})
	if applied["instant_unload"] != true || applied["idle_timeout_minutes"] != float64(45) {
		t.Fatalf("applied = %+v", applied)
	}
	if srv.m.config.InstantUnload == nil || !*srv.m.config.InstantUnload || srv.m.config.ModelIdleTimeoutMinutes != 45 {
		t.Fatalf("config = %+v", srv.m.config)
	}

	got = post(`{"idle_timeout_minutes": 5000}`)
	rejected, _ := got["rejected"].(map[string]interface{})
	if rejected["idle_timeout_minutes"] != idleTimeoutRangeError {
		t.Fatalf("rejected = %+v", rejected)
	}
	if srv.m.config.ModelIdleTimeoutMinutes != 45 {
		t.Fatal("a rejected value must not be saved")
	}

	// null puts the preference back on the automatic default.
	post(`{"instant_unload": null}`)
	if srv.m.config.InstantUnload != nil {
		t.Fatalf("null must reset to automatic: %v", *srv.m.config.InstantUnload)
	}
}

func TestConfigLoadKeepsOldFilesWorking(t *testing.T) {
	isolateConfig(t)
	path := getConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"backend":"ollama","system_prompt":"hi"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig()
	if cfg.InstantUnload != nil {
		t.Fatal("an old config must stay on the automatic default")
	}
	if cfg.ModelIdleTimeoutMinutes != 0 || idleTimeoutMinutes(cfg) != 5 {
		t.Fatalf("old config timeout = %d", cfg.ModelIdleTimeoutMinutes)
	}
	if cfg.SystemPrompt != "hi" {
		t.Fatalf("old settings lost: %+v", cfg)
	}
}

func TestUnloadMessageShowsInStatus(t *testing.T) {
	m := model{state: stateChat, host: "http://localhost:1", backend: backendOllama}
	next, _ := m.Update(instantUnloadMsg{model: "old:1b", ok: true})
	got := next.(model)
	if !strings.Contains(got.statusMsg, "old:1b") || got.statusIsError {
		t.Fatalf("status = %q error=%v", got.statusMsg, got.statusIsError)
	}
	next, _ = got.Update(instantUnloadMsg{model: "old:1b", detail: "server gone", ok: false})
	got = next.(model)
	if !got.statusIsError || !strings.Contains(got.statusMsg, "server gone") {
		t.Fatalf("failure status = %q error=%v", got.statusMsg, got.statusIsError)
	}
	_ = time.Now
}
