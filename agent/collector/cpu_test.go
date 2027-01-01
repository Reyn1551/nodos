package collector

import (
	"testing"
	"time"
)

func TestLXCFSDetection(t *testing.T) {
	lxc := "36 29 0:31 / /proc rw - proc proc rw\n41 36 0:45 /proc/stat /proc/stat rw,nosuid,nodev,relatime - fuse.lxcfs lxcfs rw\n"
	if !lxcfsProvidesStat(lxc, "/proc/stat") {
		t.Fatal("an LXC container must be recognised")
	}
	if lxcfsProvidesStat(lxc, "/host/proc/stat") {
		t.Fatal("only the stat file that is read counts")
	}
	if lxcfsProvidesStat("36 29 0:31 / /proc rw - proc proc rw\n", "/proc/stat") {
		t.Fatal("a normal server has no lxcfs")
	}
}

func TestCgroupUsage(t *testing.T) {
	if n, ok := parseCgroupUsage("usage_usec 1500000\nuser_usec 1\nsystem_usec 2\n"); !ok || n != 1500000 {
		t.Fatalf("got %d %v", n, ok)
	}
	if _, ok := parseCgroupUsage("nr_periods 0\n"); ok {
		t.Fatal("a file without usage_usec must not count as 0% CPU")
	}
	// 1.5 CPU seconds in 10 seconds on 3 cores.
	if got := cpuShare(1.5, 10*time.Second, 3); got < 4.99 || got > 5.01 {
		t.Fatalf("got %.2f, want 5", got)
	}
	if cpuShare(100, time.Second, 1) != 100 || cpuShare(1, 0, 1) != 0 {
		t.Fatal("the share must stay between 0 and 100")
	}
}

func TestParseProcStat(t *testing.T) {
	// The name holds a space and parentheses on purpose.
	raw := "42 (my (odd) app) S 1 42 42 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 4 0 777 1000000 512 18446744073709551615"
	p, ok := parseProcStat(raw, 4096)
	if !ok || p.comm != "my (odd) app" || p.times.ticks != 300 || p.times.start != 777 || p.rss != 512*4096 {
		t.Fatalf("%+v %v", p, ok)
	}
	for _, bad := range []string{"", "42 (x", "42 (x)", "42 (x) S 1"} {
		if _, ok := parseProcStat(bad, 4096); ok {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestBusiestProcessesIncludesSmallButBusy(t *testing.T) {
	all := []procSample{{pid: 1, rss: 900}, {pid: 2, rss: 800}, {pid: 3, rss: 10, cpu: 95}, {pid: 4, rss: 5}}
	got := busiestProcesses(all, 2)
	if len(got) != 3 || got[0].pid != 1 || got[1].pid != 2 || got[2].pid != 3 {
		t.Fatalf("%+v", got)
	}
}
