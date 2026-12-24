//go:build freebsd && integration

package main

// This test reads the live counters of the machine it runs on, so it only
// builds for FreeBSD and only runs with the integration tag. Run it on a
// FreeBSD host:
//
//	go test -tags integration -run TestFreeBSDStatsLive -v
//
// It was written but not run here: the development host is Linux and has no
// FreeBSD system, so these checks have not passed anywhere yet.

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFreeBSDStatsLive(t *testing.T) {
	first, cur := readSystemStats(cpuTimes{}, false)

	if first.Cores < 1 {
		t.Errorf("cores = %d, want at least 1", first.Cores)
	}
	if first.MemTotal == 0 {
		t.Fatal("no total memory; is sysctl in the PATH?")
	}
	if first.MemUsed > first.MemTotal {
		t.Errorf("used %d > total %d", first.MemUsed, first.MemTotal)
	}

	// The total must be the pages the VM manages, not hw.physmem. Those two
	// differ by the firmware-reserved pages, so this catches a wrong source.
	out, err := runCmd("sysctl", "-n", "vm.stats.vm.v_page_count", "hw.pagesize")
	if err != nil {
		t.Fatalf("sysctl: %v", err)
	}
	f := strings.Fields(out)
	if len(f) < 2 {
		t.Fatalf("sysctl printed %q, want a page count and a page size", out)
	}
	pages, err1 := strconv.ParseUint(f[0], 10, 64)
	page, err2 := strconv.ParseUint(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		t.Fatalf("sysctl values %q are not numbers", out)
	}
	if want := pages * page; want != first.MemTotal {
		t.Errorf("total = %d, want %d (page count times page size)", first.MemTotal, want)
	}

	// Swap may be absent; when it is there, used cannot be more than total.
	if first.SwapUsed > first.SwapTotal {
		t.Errorf("swap used %d > total %d", first.SwapUsed, first.SwapTotal)
	}

	// A second reading a moment later gives a CPU figure. The counters can
	// be equal on a very short or very idle window; then the code returns -1,
	// which is also a correct answer.
	time.Sleep(250 * time.Millisecond)
	second, _ := readSystemStats(cur, false)
	if second.CPU < 0 {
		t.Log("CPU is -1 (counters did not move); a busy-machine check was skipped")
	} else if second.CPU < 0 || second.CPU > 100 {
		t.Errorf("CPU = %.1f%%, want a value from 0 to 100", second.CPU)
	}
}
