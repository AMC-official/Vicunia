package main

import (
	"math"
	"strings"
	"testing"
)

// --- console v2: system stats, :chat, saved logs, folders ---

func TestParseMeminfo(t *testing.T) {
	text := "MemTotal:        8000000 kB\nMemFree:          500000 kB\nMemAvailable:    3000000 kB\nSwapTotal:       2000000 kB\nSwapFree:        1500000 kB\n"
	total, used, swapTotal, swapUsed := parseMeminfo(text)
	if total != 8000000*1024 || used != 5000000*1024 || swapTotal != 2000000*1024 || swapUsed != 500000*1024 {
		t.Errorf("got %d %d %d %d", total, used, swapTotal, swapUsed)
	}

	// Old kernels have no MemAvailable: free + buffers + cache count as available.
	old := "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 150 kB\n"
	total, used, _, _ = parseMeminfo(old)
	if total != 1000*1024 || used != 700*1024 {
		t.Errorf("fallback: got %d %d", total, used)
	}
}

func TestParseProcStat(t *testing.T) {
	got, ok := parseProcStat("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8 9 10\n")
	if !ok || got.total != 1000 || got.idle != 850 {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := parseProcStat("cpu a b c d e f\n"); ok {
		t.Error("garbage should not parse")
	}
	if _, ok := parseProcStat("nothing here"); ok {
		t.Error("no cpu line should not parse")
	}
}

func TestParseCPTime(t *testing.T) {
	got, ok := parseCPTime("100 0 50 10 840\n")
	if !ok || got.total != 1000 || got.idle != 840 {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := parseCPTime("1 2 3"); ok {
		t.Error("too few numbers should not parse")
	}
	if _, ok := parseCPTime("100 0 50 10 -1"); ok {
		t.Error("a negative counter should not parse")
	}
	// Extra fields are ignored; the first five are used.
	if got, ok := parseCPTime("100 0 50 10 840 999"); !ok || got.total != 1000 || got.idle != 840 {
		t.Errorf("extra fields: got %+v, %v", got, ok)
	}
}

func TestCPUPercent(t *testing.T) {
	prev := cpuTimes{total: 1000, idle: 850}
	tests := []struct {
		cur  cpuTimes
		want float64
	}{
		{cpuTimes{total: 2000, idle: 1350}, 50},
		{cpuTimes{total: 2000, idle: 1850}, 0},
		{cpuTimes{total: 2000, idle: 850}, 100},
		{cpuTimes{total: 1000, idle: 850}, -1}, // no time has passed
		{cpuTimes{total: 900, idle: 800}, -1},  // counters went backwards
	}
	for _, tt := range tests {
		if got := cpuPercent(prev, tt.cur); math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("cpuPercent(%+v) = %v, want %v", tt.cur, got, tt.want)
		}
	}
	// The first sample has no previous counters, so it cannot give a value.
	if got := cpuPercent(cpuTimes{}, cpuTimes{total: 100, idle: 50}); got != -1 {
		t.Errorf("first sample = %v, want -1", got)
	}
	// Idle only and fully busy windows.
	if got := cpuPercent(cpuTimes{total: 100, idle: 100}, cpuTimes{total: 200, idle: 200}); got != 0 {
		t.Errorf("idle only = %v, want 0", got)
	}
	if got := cpuPercent(cpuTimes{total: 100, idle: 0}, cpuTimes{total: 200, idle: 0}); got != 100 {
		t.Errorf("fully busy = %v, want 100", got)
	}
}

const freeBSDSysctlSample = `hw.physmem: 8589934592
hw.pagesize: 4096
vm.stats.vm.v_page_count: 2000000
vm.stats.vm.v_active_count: 1200000
vm.stats.vm.v_wire_count: 250000
vm.stats.vm.v_free_count: 300000
vm.stats.vm.v_inactive_count: 200000
vm.stats.vm.v_laundry_count: 50000
vm.stats.vm.v_cache_count: 0
`

func TestParseFreeBSDMemory(t *testing.T) {
	// total comes from the managed page count, not hw.physmem; used is
	// active+wired. Free, inactive, laundry and cache pages are reusable.
	total, used := parseFreeBSDMemory(freeBSDSysctlSample)
	if want := uint64(2000000 * 4096); total != want {
		t.Errorf("total = %d, want %d", total, want)
	}
	if want := uint64((1200000 + 250000) * 4096); used != want {
		t.Errorf("used = %d, want %d", used, want)
	}

	// The order of the sysctl names must not matter.
	reordered := "vm.stats.vm.v_wire_count: 250000\nvm.stats.vm.v_active_count: 1200000\nvm.stats.vm.v_page_count: 2000000\nhw.pagesize: 4096\n"
	if total2, used2 := parseFreeBSDMemory(reordered); total2 != total || used2 != used {
		t.Errorf("reordered output: got %d %d, want %d %d", total2, used2, total, used)
	}
}

func TestParseFreeBSDMemoryFallbacks(t *testing.T) {
	// No page count: hw.physmem is the fallback total.
	total, used := parseFreeBSDMemory("hw.physmem: 8589934592\nhw.pagesize: 4096\nvm.stats.vm.v_active_count: 100\nvm.stats.vm.v_wire_count: 50\n")
	if total != 8589934592 || used != 150*4096 {
		t.Errorf("physmem fallback: got %d %d", total, used)
	}

	// No active/wired counts: do not guess a used value.
	if total, used := parseFreeBSDMemory("hw.pagesize: 4096\nvm.stats.vm.v_page_count: 1000\n"); total != 0 || used != 0 {
		t.Errorf("missing counts should give zeros, got %d %d", total, used)
	}

	// No page size or no data at all.
	if total, used := parseFreeBSDMemory("hw.physmem: 123\n"); total != 0 || used != 0 {
		t.Errorf("missing page size should give zeros, got %d %d", total, used)
	}
	if total, used := parseFreeBSDMemory("not sysctl output"); total != 0 || used != 0 {
		t.Errorf("garbage should give zeros, got %d %d", total, used)
	}

	// Big values must not overflow or wrap.
	big := "hw.pagesize: 4096\nvm.stats.vm.v_page_count: 1099511627776\nvm.stats.vm.v_active_count: 1099511627776\nvm.stats.vm.v_wire_count: 1\n"
	if total, used := parseFreeBSDMemory(big); total == 0 || used != total {
		t.Errorf("big values: used must cap at total, got %d %d", total, used)
	}
}

func TestHumanIBytes(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{8 << 30, "8.0 GiB"},
		{6_000_000_000, "5.6 GiB"},
		{1 << 40, "1.0 TiB"},
	}
	for _, tt := range tests {
		if got := humanIBytes(tt.in); got != tt.want {
			t.Errorf("humanIBytes(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseSwapinfo(t *testing.T) {
	one := "Device          1K-blocks     Used    Avail Capacity\n/dev/ada0p3       8388608     1024  8387584     0%\n"
	if total, used := parseSwapinfo(one); total != 8388608*1024 || used != 1024*1024 {
		t.Errorf("one device: got %d %d", total, used)
	}
	two := "Device          1K-blocks     Used    Avail Capacity\n/dev/ada0p3 1000 100 900 10%\n/dev/ada1p3 1000 200 800 20%\nTotal 2000 300 1700 15%\n"
	if total, used := parseSwapinfo(two); total != 2000*1024 || used != 300*1024 {
		t.Errorf("two devices: got %d %d", total, used)
	}
	// A Total line alone (as printed for several devices) must not be doubled.
	if total, used := parseSwapinfo("Total 4096 512 3584 12%\n"); total != 4096*1024 || used != 512*1024 {
		t.Errorf("total only: got %d %d", total, used)
	}
	// No swap configured: only the header, or nothing at all.
	if total, used := parseSwapinfo("Device 1K-blocks Used Avail Capacity\n"); total != 0 || used != 0 {
		t.Errorf("header only: got %d %d", total, used)
	}
	if total, used := parseSwapinfo(""); total != 0 || used != 0 {
		t.Errorf("no swap: got %d %d", total, used)
	}
	// Garbage lines are ignored.
	if total, used := parseSwapinfo("junk\nmd0 12 x 3 4%\n"); total != 0 || used != 0 {
		t.Errorf("garbage: got %d %d", total, used)
	}
}

func TestParseNvidiaSmi(t *testing.T) {
	gpus := parseNvidiaSmi("NVIDIA GeForce RTX 3060, 45, 3100, 12288\n\nNVIDIA Tesla, [N/A], 10, 20\n")
	if len(gpus) != 2 {
		t.Fatalf("got %d gpus: %+v", len(gpus), gpus)
	}
	if gpus[0].Name != "NVIDIA GeForce RTX 3060" || gpus[0].Util != 45 || gpus[0].MemUsed != 3100<<20 || gpus[0].MemTotal != 12288<<20 {
		t.Errorf("first gpu: %+v", gpus[0])
	}
	if gpus[1].Util != -1 {
		t.Errorf("an unknown utilization should be -1, got %v", gpus[1].Util)
	}
	if got := parseNvidiaSmi("garbage"); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestTextBar(t *testing.T) {
	if got := textBar(0.5, 10); strings.Count(got, "█") != 5 || strings.Count(got, "░") != 5 {
		t.Errorf("got %q", got)
	}
	if got := textBar(0, 4); got != "░░░░" {
		t.Errorf("got %q", got)
	}
	if got := textBar(7, 4); got != "████" {
		t.Errorf("above 1 should clamp, got %q", got)
	}
}

func TestToggleStatsStartsFreshWindow(t *testing.T) {
	m := &model{}
	m.cpuPrev = cpuTimes{total: 1000, idle: 900}
	m.toggleStats() // on
	if !m.showStats || m.cpuPrev.total != 0 {
		t.Errorf("turning stats on must drop the old CPU reading, got %+v", m.cpuPrev)
	}
	m.cpuPrev = cpuTimes{total: 2000, idle: 1500}
	m.toggleStats() // off
	if m.showStats || m.cpuPrev.total != 0 || m.haveStats {
		t.Errorf("turning stats off must clear the reading, got %+v", m.cpuPrev)
	}
}

func TestSystemStatsReport(t *testing.T) {
	s := SystemStats{
		CPU: 50, Cores: 4,
		MemTotal: 8 << 30, MemUsed: 4 << 30,
		SwapTotal: 2 << 30, SwapUsed: 1 << 30,
		GPUs: []GPUStat{{Name: "Test GPU", Util: 30, MemUsed: 1 << 30, MemTotal: 4 << 30}},
	}
	report := strings.Join(s.Lines(10), "\n")
	for _, want := range []string{"CPU", "RAM", "Swap", "GPU", "VRAM", "Test GPU", "50%", "4 cores", "4.0 GiB / 8.0 GiB", "1.0 GiB / 2.0 GiB"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report should mention %q:\n%s", want, report)
		}
	}

	bare := strings.Join((SystemStats{CPU: -1}).Lines(10), "\n")
	for _, want := range []string{"CPU   not available", "not detected", "Swap  none"} {
		if !strings.Contains(bare, want) {
			t.Errorf("the bare report should mention %q:\n%s", want, bare)
		}
	}

	inline := s.Inline()
	if !strings.Contains(inline, "CPU 50%") || !strings.Contains(inline, "RAM 50%") || !strings.Contains(inline, "GPU 30%") {
		t.Errorf("unexpected inline text %q", inline)
	}
}

// The ZFS ARC sits inside wired memory. Only the part above c_min is free for
// programs to take back.
func TestParseFreeBSDMemoryZFSARC(t *testing.T) {
	const base = "hw.pagesize: 4096\nvm.stats.vm.v_page_count: 2000000\nvm.stats.vm.v_active_count: 200000\nvm.stats.vm.v_wire_count: 800000\n"
	const all = uint64(1000000 * 4096)
	for _, tt := range []struct {
		name, arc string
		want      uint64
	}{
		{"no ZFS", "", all},
		{"above the floor", "kstat.zfs.misc.arcstats.size: 2000000000\nkstat.zfs.misc.arcstats.c_min: 500000000\n", all - 1500000000},
		{"below the floor", "kstat.zfs.misc.arcstats.size: 400000000\nkstat.zfs.misc.arcstats.c_min: 500000000\n", all},
		{"floor unknown", "kstat.zfs.misc.arcstats.size: 2000000000\n", all},
		{"bigger than used", "kstat.zfs.misc.arcstats.size: 90000000000\nkstat.zfs.misc.arcstats.c_min: 1\n", 0},
	} {
		if _, used := parseFreeBSDMemory(base + tt.arc); used != tt.want {
			t.Errorf("%s: used = %d, want %d", tt.name, used, tt.want)
		}
	}
}

// The UFS buffer cache is taken off wired memory, never off active memory.
func TestParseFreeBSDMemoryUFSBufspace(t *testing.T) {
	const base = "hw.pagesize: 4096\nvm.stats.vm.v_page_count: 2000000\nvm.stats.vm.v_active_count: 200000\nvm.stats.vm.v_wire_count: 800000\n"
	if _, used := parseFreeBSDMemory(base + "vfs.bufspace: 500000000\n"); used != 1000000*4096-500000000 {
		t.Errorf("used = %d, want active+wired less bufspace", used)
	}
	if _, used := parseFreeBSDMemory(base + "vfs.bufspace: 90000000000\n"); used != 200000*4096 {
		t.Errorf("used = %d, want only the active pages", used)
	}
}
