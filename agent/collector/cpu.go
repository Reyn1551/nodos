package collector

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

// clockTicks is USER_HZ, the unit of CPU times in /proc. It is 100 on every architecture the agent ships for.
const clockTicks = 100

// lxcfsProvidesStat reports whether /proc/stat comes from lxcfs, which means the host is an LXC container.
// The counters there can include the work of other containers on the same machine, so a quiet server
// looks busy. The cgroup of the container only counts its own work.
func lxcfsProvidesStat(mountinfo, statPath string) bool {
	for _, line := range strings.Split(mountinfo, "\n") {
		before, after, ok := strings.Cut(line, " - ")
		f := strings.Fields(before)
		if ok && len(f) >= 5 && f[4] == statPath && strings.HasPrefix(after, "fuse.lxcfs") {
			return true
		}
	}
	return false
}

func cgroupRoot() string {
	if p := strings.TrimSpace(os.Getenv("NODOS_HOST_CGROUP")); p != "" {
		return filepath.Clean(p)
	}
	return "/sys/fs/cgroup"
}

// parseCgroupUsage returns usage_usec from a cgroup v2 cpu.stat file.
func parseCgroupUsage(raw string) (uint64, bool) {
	for _, line := range strings.Split(raw, "\n") {
		if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// sampleCgroupCPU measures CPU from the cgroup. ok is false when the host is not an LXC container with cgroup v2.
func (c *HostCollector) sampleCgroupCPU() (pct float64, ok bool) {
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil || !lxcfsProvidesStat(string(mounts), filepath.Join(procRoot(), "stat")) {
		return 0, false
	}
	raw, err := os.ReadFile(filepath.Join(cgroupRoot(), "cpu.stat"))
	if err != nil {
		return 0, false
	}
	usage, ok := parseCgroupUsage(string(raw))
	if !ok {
		return 0, false
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	prev, prevAt := c.prevCgroupUsec, c.prevCgroupAt
	c.prevCgroupUsec, c.prevCgroupAt = usage, now
	if prevAt.IsZero() || usage < prev {
		return 0, true
	}
	return cpuShare(float64(usage-prev)/1e6, now.Sub(prevAt), runtime.NumCPU()), true
}

// cpuShare turns CPU seconds used in a period into a percentage of the whole machine.
func cpuShare(cpuSeconds float64, elapsed time.Duration, cores int) float64 {
	if elapsed <= 0 || cores <= 0 {
		return 0
	}
	return min(max(cpuSeconds/elapsed.Seconds()/float64(cores)*100, 0), 100)
}

// procTimes identifies a process (PIDs are reused, start times are not) and its CPU time so far.
type procTimes struct {
	start uint64
	ticks uint64
}

type procSample struct {
	pid   int
	comm  string
	rss   uint64 // bytes
	times procTimes
	cpu   float64
}

// parseProcStat reads the fields of /proc/<pid>/stat that the process list needs.
func parseProcStat(raw string, pageSize uint64) (procSample, bool) {
	// The name sits in parentheses and may itself contain spaces and parentheses.
	lpar, rpar := strings.IndexByte(raw, '('), strings.LastIndexByte(raw, ')')
	if lpar < 0 || rpar <= lpar || rpar+2 > len(raw) {
		return procSample{}, false
	}
	f := strings.Fields(raw[rpar+1:])
	if len(f) < 22 {
		return procSample{}, false
	}
	num := func(i int) uint64 { n, _ := strconv.ParseUint(f[i], 10, 64); return n }
	return procSample{comm: raw[lpar+1 : rpar], rss: num(21) * pageSize, times: procTimes{start: num(19), ticks: num(11) + num(12)}}, true
}

// SampleProcesses returns the processes that use the most memory and the ones that use the most CPU.
// CPU is the share of the whole machine since the previous call, so it adds up to the CPU meter.
func (c *HostCollector) SampleProcesses(limit int) []protocol.ProcessInfo {
	if limit <= 0 {
		limit = 15
	}
	root := procRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	now := time.Now()
	pageSize := uint64(os.Getpagesize())
	samples := make([]procSample, 0, 64)
	current := make(map[int]procTimes, 64)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, e.Name(), "stat"))
		if err != nil {
			continue
		}
		p, ok := parseProcStat(string(raw), pageSize)
		if !ok || p.rss == 0 { // kernel threads have no memory of their own
			continue
		}
		p.pid = pid
		current[pid] = p.times
		samples = append(samples, p)
	}

	c.mu.Lock()
	prev, elapsed := c.prevProcs, now.Sub(c.prevProcsAt)
	c.prevProcs, c.prevProcsAt = current, now
	c.mu.Unlock()
	for i, p := range samples {
		if old, ok := prev[p.pid]; ok && old.start == p.times.start && p.times.ticks >= old.ticks {
			samples[i].cpu = cpuShare(float64(p.times.ticks-old.ticks)/clockTicks, elapsed, runtime.NumCPU())
		}
	}

	users := accountNames()
	out := make([]protocol.ProcessInfo, 0, limit)
	for _, p := range busiestProcesses(samples, limit) {
		dir := filepath.Join(root, strconv.Itoa(p.pid))
		cmdRaw, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		cmd := strings.TrimSpace(strings.ReplaceAll(string(cmdRaw), "\x00", " "))
		if cmd == "" {
			cmd = "[" + p.comm + "]"
		}
		if len(cmd) > 120 {
			cmd = strings.ToValidUTF8(cmd[:120], "") + "..."
		}
		out = append(out, protocol.ProcessInfo{
			PID: p.pid, Name: p.comm, User: processOwner(dir, users), Command: cmd,
			CPUPct: round2(p.cpu), MemMB: round2(float64(p.rss) / (1024 * 1024)),
		})
	}
	return out
}

// busiestProcesses picks the top by memory, plus any of the top by CPU that is not among them.
func busiestProcesses(all []procSample, limit int) []procSample {
	sort.Slice(all, func(i, j int) bool { return all[i].rss > all[j].rss })
	n := min(limit, len(all))
	out := append([]procSample(nil), all[:n]...)
	rest := append([]procSample(nil), all[n:]...)
	sort.Slice(rest, func(i, j int) bool { return rest[i].cpu > rest[j].cpu })
	for _, p := range rest[:min(limit, len(rest))] {
		if p.cpu < 0.1 {
			break
		}
		out = append(out, p)
	}
	return out
}

func accountNames() map[string]string {
	names := map[string]string{}
	if !hostFilesReadable() {
		return names
	}
	raw, _ := os.ReadFile(hostPath("/etc/passwd"))
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Split(line, ":"); len(f) >= 3 && names[f[2]] == "" {
			names[f[2]] = f[0]
		}
	}
	return names
}

// processOwner returns the account name of a process, or its uid when no account of the host has it (containers).
func processOwner(dir string, names map[string]string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "status"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "Uid:"); ok {
			if f := strings.Fields(v); len(f) >= 2 { // real, effective, saved, filesystem
				if name := names[f[1]]; name != "" {
					return name
				}
				return "uid " + f[1]
			}
		}
	}
	return ""
}
