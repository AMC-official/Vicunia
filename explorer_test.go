package main

import (
	"fmt"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Real snippets of the ollama.com pages (kept small; the parser only needs
// the href lines, the description, the pulls count and the size/badge rows).
const explorerListFixture = `<ul role="list">
<li><a href="/library/llama3.1" class="group w-full space-y-5">
<div title="llama3.1"><h2><div><span>llama3.1</span></div></h2>
<p class="max-w-lg break-words text-neutral-800 text-md">Llama 3.1 is a new state-of-the-art model from Meta available in 8B, 70B and 405B parameter sizes.</p></div>
<div><span class="inline-flex items-center rounded-md bg-[#ddf4ff] px-2 py-0.5 text-xs font-medium text-blue-600 sm:text-[13px]">8b</span>
<span class="inline-flex items-center rounded-md bg-[#ddf4ff] px-2 py-0.5 text-xs font-medium text-blue-600 sm:text-[13px]">70b</span></div>
<p><span title="121,800,000 downloads"><svg></svg><span>121.8M</span></span>
<span title="89 tags"><svg></svg><span>89 tags</span></span></p>
</a></li>
<li><a href="/library/llama3"><h2><span>llama3</span></h2>
<p class="mt-1 line-clamp-2 text-[15px]">Meta Llama 3: The most capable openly available LLM to date</p>
<span title="26,107,631 downloads"><svg></svg><span>26.1M</span></span>
<span><svg></svg><span>68 tags</span></span>
</a></li>
<li><a href="/library/llama3.1/tags">View all</a></li>
</ul>`

const explorerTagsFixture = `<!doctype html><html><head>
<meta name="description" content="Meta Llama 3: The most capable openly available LLM to date">
</head><body>
<a href="/library/llama3:8b" class="md:hidden"><span>llama3:8b</span>
<span>50d3c0b5a72f • 4.7GB • 8K context window • Text input • 2 years ago</span></a>
<div class="hidden md:flex"><a href="/library/llama3:8b">llama3:8b</a>
<p class="col-span-2 text-neutral-500">4.7GB</p><p class="col-span-2 text-neutral-500">8K</p></div>
<a href="/library/llama3:8b-instruct-q4_K_M" class="md:hidden"><span>llama3:8b-instruct-q4_K_M</span>
<span>9b8f3f3385bf • 4.9GB • 8K context window • Text input • 2 years ago</span></a>
<div class="hidden md:flex"><a href="/library/llama3:8b-instruct-q4_K_M">llama3:8b-instruct-q4_K_M</a>
<p class="col-span-2 text-neutral-500">4.9GB</p><p class="col-span-2 text-neutral-500">8K</p></div>
<a href="/library/llama3:70b-instruct-q4_K_M" class="md:hidden"><span>llama3:70b-instruct-q4_K_M</span>
<span>abc123 • 40GB • 8K context window</span></a>
</body></html>`

func TestParseLibraryPageListHTML(t *testing.T) {
	models := parseLibraryPage(explorerListFixture)
	if len(models) != 2 {
		t.Fatalf("got %d models, want 2: %+v", len(models), models)
	}
	if models[0].Name != "llama3.1" {
		t.Errorf("first model = %q, want llama3.1", models[0].Name)
	}
	if !strings.Contains(models[0].Desc, "Llama 3.1 is a new state-of-the-art") {
		t.Errorf("desc[0] = %q", models[0].Desc)
	}
	if models[0].Pulls != "121.8M" {
		t.Errorf("pulls[0] = %q, want 121.8M", models[0].Pulls)
	}
	if strings.Join(models[0].Params, ",") != "8b,70b" {
		t.Errorf("params[0] = %v, want [8b 70b]", models[0].Params)
	}
	if models[0].Tags != 89 {
		t.Errorf("tags[0] = %d, want 89", models[0].Tags)
	}
	if models[1].Name != "llama3" || models[1].Pulls != "26.1M" {
		t.Errorf("models[1] = %+v", models[1])
	}
}

func TestParseTagListPageHTML(t *testing.T) {
	d := parseTagListPage(explorerTagsFixture, "llama3")
	if len(d.Tags) != 3 {
		t.Fatalf("got %d tags, want 3 (mobile+desktop duplicates must merge): %+v", len(d.Tags), d.Tags)
	}
	if d.Tags[0].Tag != "8b" || d.Tags[1].Tag != "8b-instruct-q4_K_M" {
		t.Fatalf("tag order wrong: %+v", d.Tags)
	}
	t1 := d.Tags[1]
	if t1.SizeStr != "4.9GB" {
		t.Errorf("size[1] = %q, want 4.9GB", t1.SizeStr)
	}
	if t1.Context != "8K" {
		t.Errorf("context[1] = %q, want 8K", t1.Context)
	}
	if t1.Params != "8b" || t1.Quant != "Q4_K_M" {
		t.Errorf("params/quant[1] = %q / %q, want 8b / Q4_K_M", t1.Params, t1.Quant)
	}
	if d.Tags[2].SizeStr != "40GB" || d.Tags[2].Params != "70b" {
		t.Errorf("tags[2] = %+v", d.Tags[2])
	}
	if !strings.Contains(d.Desc, "Meta Llama 3") {
		t.Errorf("desc = %q", d.Desc)
	}
}

func TestCompactCount(t *testing.T) {
	if got := compactCount(26107631); got != "26.1M" {
		t.Errorf("compactCount = %q, want 26.1M", got)
	}
	if got := compactCount(42); got != "42" {
		t.Errorf("compactCount(42) = %q", got)
	}
}

func TestEnoughSpaceBuffer(t *testing.T) {
	if ok, need := enoughSpace(100, 110); !ok || need != 110 {
		t.Errorf("enoughSpace(100,110) = %v, %d; want true, 110", ok, need)
	}
	if ok, _ := enoughSpace(100, 109); ok {
		t.Error("enoughSpace(100,109) = true, want false (inside the 10% buffer)")
	}
	if ok, _ := enoughSpace(0, 0); !ok {
		t.Error("unknown size (0) must never block")
	}
}

func TestFreeDiskSpaceRealDisk(t *testing.T) {
	free, err := freeDiskSpace(existingDir(modelsDir()))
	if err != nil {
		t.Fatalf("freeDiskSpace: %v", err)
	}
	if free <= 0 {
		t.Errorf("free = %d, want > 0", free)
	}
	if msg := checkDiskSpaceCmd()(); msg == nil {
		t.Fatal("checkDiskSpaceCmd returned nil")
	}
}

func TestModelsDirEnv(t *testing.T) {
	t.Setenv("OLLAMA_MODELS", "/tmp/custom-models")
	if got := modelsDir(); got != "/tmp/custom-models" {
		t.Errorf("modelsDir = %q", got)
	}
	t.Setenv("OLLAMA_MODELS", "")
	if got := modelsDir(); !strings.HasSuffix(got, ".ollama/models") {
		t.Errorf("default modelsDir = %q, want it to end with .ollama/models", got)
	}
}

func TestIsLocalHost(t *testing.T) {
	cases := map[string]bool{
		"http://localhost:11434": true, "http://127.0.0.1:11434": true,
		"http://[::1]:11434": true, "": true,
		"http://192.168.1.50:11434": false, "http://gpu-box:11434": false,
	}
	for in, want := range cases {
		if got := (model{host: in}).isLocalHost(); got != want {
			t.Errorf("isLocalHost(%q) = %v, want %v", in, got, want)
		}
	}
}

// fakeExplorerServer serves the list, the tag table and the registry
// manifest for llama3:8b, so the whole fetch chain can run in a test.
func fakeExplorerServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/library", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, explorerListFixture)
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, explorerListFixture)
	})
	mux.HandleFunc("/library/llama3/tags", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, explorerTagsFixture)
	})
	mux.HandleFunc("/v2/library/llama3/manifests/8b", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"schemaVersion":2,"config":{"size":100},"layers":[{"size":4700000000}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old, oldURL, oldReg := explorerBaseURL, apiClient, registryBaseURL
	explorerBaseURL = srv.URL
	registryBaseURL = srv.URL
	apiClient = &http.Client{Timeout: 5_000_000_000}
	t.Cleanup(func() { explorerBaseURL, apiClient, registryBaseURL = old, oldURL, oldReg })
	return srv
}

func updateExplorer(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	mm, ok := next.(model)
	if !ok {
		t.Fatalf("Update returned %T, want model", next)
	}
	return mm, cmd
}

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func runExplorerCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command, got nil")
	}
	return cmd()
}

func TestExplorerFlowToConfirmAndBlock(t *testing.T) {
	fakeExplorerServer(t)
	// Fake the disk: 4 GB free — enough for the 4b… here 4.7GB+10% is NOT
	// enough, so first check the blocked path, then raise the free space.
	oldFree := freeSpaceFn
	t.Cleanup(func() { freeSpaceFn = oldFree })

	m := model{state: stateSelectModel, host: "http://localhost:11434", width: 100, height: 30}
	m.expInput = newExplorerInput()
	for i := range m.pullInputs { // the pull screen fields startExplorerPull prefills
		m.pullInputs[i] = textarea.New()
		m.pullInputs[i].SetHeight(1)
	}

	// Ctrl+E opens the source chooser; its first entry is the Ollama
	// Library, which opens the explorer and loads the popular list.
	next, _ := updateExplorer(t, m, keyMsg("ctrl+e"))
	m = next
	if m.state != stateDownloadSource {
		t.Fatalf("after ctrl+e: state=%v, want the source chooser", m.state)
	}
	next, cmd := updateExplorer(t, m, keyMsg("enter"))
	m = next
	if m.state != stateExplorer || m.expPhase != expLoadingList {
		t.Fatalf("after choosing the Ollama Library: state=%v phase=%v", m.state, m.expPhase)
	}
	msg := runExplorerCmd(t, cmd)
	m, _ = updateExplorer(t, m, msg)
	if m.expPhase != expBrowse || len(m.expModels) != 2 || m.expModels[0].Name != "llama3.1" {
		t.Fatalf("after list: phase=%v models=%+v err=%q", m.expPhase, m.expModels, m.expErr)
	}

	// j moves to llama3, Enter opens its tags.
	next, _ = updateExplorer(t, m, keyMsg("j"))
	m = next
	if m.expCursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.expCursor)
	}
	next, cmd = updateExplorer(t, m, keyMsg("enter"))
	m = next
	if m.expPhase != expLoadingDetail {
		t.Fatalf("phase = %v, want loading detail", m.expPhase)
	}
	m, _ = updateExplorer(t, m, runExplorerCmd(t, cmd))
	if m.expPhase != expTags || m.expDetail == nil || len(m.expDetail.Tags) != 3 {
		t.Fatalf("after detail: phase=%v detail=%+v err=%q", m.expPhase, m.expDetail, m.expErr)
	}
	if v := m.explorerScreen(); !strings.Contains(v, "llama3") || !strings.Contains(v, "8b-instruct-q4_K_M") {
		t.Errorf("tag screen does not show the model and tags:\n%s", v)
	}

	// Select the first tag (8b) and confirm the size check runs.
	next, cmd = updateExplorer(t, m, keyMsg("enter"))
	m = next
	if m.expPhase != expCheckingSize || m.expSelRef != "llama3:8b" {
		t.Fatalf("after tag enter: phase=%v ref=%q", m.expPhase, m.expSelRef)
	}
	next, _ = updateExplorer(t, m, runExplorerCmd(t, cmd))
	m = next
	if m.expSize != 4700000100 {
		t.Fatalf("expSize = %d, want 4700000100 (manifest total)", m.expSize)
	}
	if m.expPhase != expCheckingSpace {
		t.Fatalf("phase = %v, want checking space", m.expPhase)
	}

	// Blocked: only ~4.0 GB free for a 4.7 GB model (+10% buffer).
	freeSpaceFn = func(dir string) (int64, error) { return 4_000_000_000, nil }
	m, _ = updateExplorer(t, m, checkDiskSpaceCmd()())
	if m.expPhase != expBlocked {
		t.Fatalf("phase = %v, want blocked", m.expPhase)
	}
	view := m.explorerScreen()
	if !strings.Contains(view, "Not enough disk space. Required:") || !strings.Contains(view, "Please free up space.") {
		t.Errorf("blocked screen missing the warning:\n%s", view)
	}
	// Enter/y must not start the download while blocked.
	next, cmd = updateExplorer(t, m, keyMsg("y"))
	m = next
	if cmd != nil || m.state != stateExplorer || m.pullChan != nil {
		t.Fatalf("blocked + y started a download (state=%v chan=%v)", m.state, m.pullChan != nil)
	}

	// Free space appears: r re-checks, then the confirmation shows.
	freeSpaceFn = func(dir string) (int64, error) { return 30_000_000_000, nil }
	next, cmd = updateExplorer(t, m, keyMsg("r"))
	m = next
	if m.expPhase != expCheckingSpace {
		t.Fatalf("after r: phase=%v, want checking space", m.expPhase)
	}
	m, _ = updateExplorer(t, m, runExplorerCmd(t, cmd))
	if m.expPhase != expConfirm {
		t.Fatalf("phase = %v, want confirm (free err=%q)", m.expPhase, m.expFreeErr)
	}
	view = m.explorerScreen()
	if !strings.Contains(view, "Download llama3:8b?") || !strings.Contains(view, "y download") || !strings.Contains(view, "n/Esc back") {
		t.Errorf("confirm screen wrong:\n%s", view)
	}

	// y starts the existing pull flow.
	next, cmd = updateExplorer(t, m, keyMsg("y"))
	m = next
	if m.state != stateModelPull || m.pullStep != pullDownloading || m.pullModel != "llama3:8b" || m.pullChan == nil {
		t.Fatalf("after y: state=%v step=%v ref=%q chan nil=%v", m.state, m.pullStep, m.pullModel, m.pullChan == nil)
	}
	if cmd == nil {
		t.Fatal("expected the pull command batch")
	}
	if m.pullCancel != nil {
		m.pullCancel()
	}
}
