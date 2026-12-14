package collector

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

// HostCollector reads real Linux host telemetry from /proc, /sys, and statfs without CGO.
type HostCollector struct {
	mu           sync.Mutex
	prevCPUTotal uint64
	prevCPUIdle  uint64
	prevNetRx    uint64
	prevNetTx    uint64
	prevSampleAt time.Time
}

func NewHostCollector() *HostCollector {
	return &HostCollector{}
}

func procRoot() string {
	if p := strings.TrimSpace(os.Getenv("NODOS_HOST_PROC")); p != "" {
		return filepath.Clean(p)
	}
	return "/proc"
}

func osReleasePath() string {
	if p := strings.TrimSpace(os.Getenv("NODOS_HOST_OS_RELEASE")); p != "" {
		return filepath.Clean(p)
	}
	return "/etc/os-release"
}

func (c *HostCollector) DiscoverSpec() protocol.HostSpec {
	memTotal, _ := readMemInfo()
	_, diskTotal := readRootDisk()
	return protocol.HostSpec{
		OS:             readOSPrettyName(),
		Kernel:         readFirstLine(filepath.Join(procRoot(), "sys", "kernel", "osrelease")),
		Arch:           runtime.GOARCH,
		CPUCores:       runtime.NumCPU(),
		CPUModel:       readCPUModel(),
		TotalMemBytes:  memTotal,
		TotalDiskBytes: diskTotal,
		PrivateIP:      detectLocalIP(),
	}
}

func (c *HostCollector) SampleHost() protocol.HostMetrics {
	now := time.Now().UTC()
	cpuPct := c.sampleCPU()
	memTotal, memAvail, swapTotal, swapFree := readMemDetailed()
	var memUsed, swapUsed uint64
	if memTotal >= memAvail {
		memUsed = memTotal - memAvail
	}
	if swapTotal >= swapFree {
		swapUsed = swapTotal - swapFree
	}
	diskUsed, diskTotal := readRootDisk()
	var diskPct float64
	if diskTotal > 0 {
		diskPct = (float64(diskUsed) / float64(diskTotal)) * 100
	}
	rxBytes, txBytes := readNetDev()

	c.mu.Lock()
	var rxBps, txBps float64
	if !c.prevSampleAt.IsZero() {
		elapsed := now.Sub(c.prevSampleAt).Seconds()
		if elapsed > 0.2 {
			if rxBytes >= c.prevNetRx {
				rxBps = float64(rxBytes-c.prevNetRx) / elapsed
			}
			if txBytes >= c.prevNetTx {
				txBps = float64(txBytes-c.prevNetTx) / elapsed
			}
		}
	}
	c.prevNetRx = rxBytes
	c.prevNetTx = txBytes
	c.prevSampleAt = now
	c.mu.Unlock()

	l1, l5, l15 := readLoadAvg()
	uptime := readUptime()

	return protocol.HostMetrics{
		Time:           now,
		CPUPct:         round2(cpuPct),
		MemUsedBytes:   memUsed,
		MemTotalBytes:  memTotal,
		SwapUsedBytes:  swapUsed,
		SwapTotalBytes: swapTotal,
		DiskUsedPct:    round2(diskPct),
		DiskUsedBytes:  diskUsed,
		DiskTotalBytes: diskTotal,
		NetRxBytes:     rxBytes,
		NetTxBytes:     txBytes,
		NetRxBps:       round2(rxBps),
		NetTxBps:       round2(txBps),
		Load1m:         l1,
		Load5m:         l5,
		Load15m:        l15,
		UptimeSec:      uptime,
	}
}

func (c *HostCollector) SampleProcesses(limit int) []protocol.ProcessInfo {
	if limit <= 0 {
		limit = 15
	}
	memTotalBytes, _ := readMemInfo()
	root := procRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	out := make([]protocol.ProcessInfo, 0, 32)
	pageSize := uint64(os.Getpagesize())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		statPath := filepath.Join(root, e.Name(), "stat")
		raw, err := os.ReadFile(statPath)
		if err != nil {
			continue
		}
		s := string(raw)
		lpar := strings.IndexByte(s, '(')
		rpar := strings.LastIndexByte(s, ')')
		if lpar < 0 || rpar <= lpar {
			continue
		}
		comm := s[lpar+1 : rpar]
		fields := strings.Fields(s[rpar+2:])
		if len(fields) < 22 {
			continue
		}
		rssPages, _ := strconv.ParseUint(fields[21], 10, 64)
		if rssPages == 0 {
			continue
		}
		memBytes := rssPages * pageSize
		memMB := float64(memBytes) / (1024 * 1024)

		var cpuApprox float64
		if memTotalBytes > 0 {
			cpuApprox = round2((float64(memBytes) / float64(memTotalBytes)) * 100)
		}

		cmdRaw, _ := os.ReadFile(filepath.Join(root, e.Name(), "cmdline"))
		cmd := strings.ReplaceAll(string(cmdRaw), "\x00", " ")
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			cmd = "[" + comm + "]"
		}
		if len(cmd) > 120 {
			cmd = cmd[:120] + "..."
		}
		out = append(out, protocol.ProcessInfo{
			PID:     pid,
			Name:    comm,
			User:    "linux",
			CPUPct:  cpuApprox,
			MemMB:   round2(memMB),
			Command: cmd,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].MemMB > out[j].MemMB
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (c *HostCollector) sampleCPU() float64 {
	raw, err := os.ReadFile(filepath.Join(procRoot(), "stat"))
	if err != nil {
		return 0
	}
	firstLine := strings.SplitN(string(raw), "\n", 2)[0]
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0
	}
	var total, idle uint64
	for i := 1; i < len(fields); i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		total += v
		if i == 4 || i == 5 { // idle + iowait
			idle += v
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prevCPUTotal == 0 || total <= c.prevCPUTotal {
		c.prevCPUTotal = total
		c.prevCPUIdle = idle
		return 0
	}
	deltaTotal := total - c.prevCPUTotal
	deltaIdle := idle - c.prevCPUIdle
	c.prevCPUTotal = total
	c.prevCPUIdle = idle
	if deltaTotal == 0 {
		return 0
	}
	pct := (float64(deltaTotal-deltaIdle) / float64(deltaTotal)) * 100
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func readMemInfo() (total, avail uint64) {
	t, a, _, _ := readMemDetailed()
	return t, a
}

func readMemDetailed() (total, avail, swapTotal, swapFree uint64) {
	root := procRoot()
	f, err := os.Open(filepath.Join(root, "meminfo"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 2 {
			continue
		}
		valKB, _ := strconv.ParseUint(parts[1], 10, 64)
		val := valKB * 1024
		switch strings.TrimSuffix(parts[0], ":") {
		case "MemTotal":
			total = val
		case "MemAvailable":
			avail = val
		case "SwapTotal":
			swapTotal = val
		case "SwapFree":
			swapFree = val
		}
	}

	// Cap memory metrics by cgroup v2 limits when running inside an unprivileged container without /host/proc.
	if root == "/proc" {
		if maxRaw, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
			maxStr := strings.TrimSpace(string(maxRaw))
			if maxStr != "" && maxStr != "max" {
				if limitBytes, perr := strconv.ParseUint(maxStr, 10, 64); perr == nil && limitBytes > 0 && (total == 0 || limitBytes < total) {
					if curRaw, cerr := os.ReadFile("/sys/fs/cgroup/memory.current"); cerr == nil {
						if curBytes, cperr := strconv.ParseUint(strings.TrimSpace(string(curRaw)), 10, 64); cperr == nil {
							total = limitBytes
							if limitBytes >= curBytes {
								avail = limitBytes - curBytes
							} else {
								avail = 0
							}
						}
					}
				}
			}
		}
	}

	// Read host-root cgroup usage when LXCFS scopes /host/proc/meminfo to the caller container's cgroup.
	if cgDir := strings.TrimSpace(os.Getenv("NODOS_HOST_CGROUP")); cgDir != "" && total > 0 {
		cgDir = filepath.Clean(cgDir)
		if curRaw, cerr := os.ReadFile(filepath.Join(cgDir, "memory.current")); cerr == nil {
			if cgCur, cperr := strconv.ParseUint(strings.TrimSpace(string(curRaw)), 10, 64); cperr == nil && cgCur > 0 {
				var inactiveFile uint64
				if statRaw, serr := os.ReadFile(filepath.Join(cgDir, "memory.stat")); serr == nil {
					for _, line := range strings.Split(string(statRaw), "\n") {
						parts := strings.Fields(line)
						if len(parts) == 2 && parts[0] == "inactive_file" {
							inactiveFile, _ = strconv.ParseUint(parts[1], 10, 64)
							break
						}
					}
				}
				cgUsed := cgCur
				if cgCur > inactiveFile {
					cgUsed = cgCur - inactiveFile
				}
				procUsed := uint64(0)
				if total >= avail {
					procUsed = total - avail
				}
				if cgUsed <= total && cgUsed > procUsed {
					avail = total - cgUsed
				}
			}
		}
	}

	if total > 0 && avail > total {
		avail = total
	}
	if swapTotal > 0 && swapFree > swapTotal {
		swapFree = swapTotal
	}
	return
}

func readRootDisk() (used, total uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0
	}
	total = st.Blocks * uint64(st.Bsize)
	avail := st.Bavail * uint64(st.Bsize)
	if total >= avail {
		used = total - avail
	}
	return used, total
}

func readNetDev() (rx, tx uint64) {
	f, err := os.Open(filepath.Join(procRoot(), "net", "dev"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		iface := strings.TrimSpace(line[:idx])
		if iface == "lo" || strings.HasPrefix(iface, "veth") {
			continue
		}
		fields := strings.Fields(line[idx+1:])
		if len(fields) >= 9 {
			r, _ := strconv.ParseUint(fields[0], 10, 64)
			t, _ := strconv.ParseUint(fields[8], 10, 64)
			rx += r
			tx += t
		}
	}
	return
}

func readLoadAvg() (l1, l5, l15 float64) {
	raw := readFirstLine(filepath.Join(procRoot(), "loadavg"))
	fields := strings.Fields(raw)
	if len(fields) >= 3 {
		l1, _ = strconv.ParseFloat(fields[0], 64)
		l5, _ = strconv.ParseFloat(fields[1], 64)
		l15, _ = strconv.ParseFloat(fields[2], 64)
	}
	return
}

func readUptime() uint64 {
	raw := readFirstLine(filepath.Join(procRoot(), "uptime"))
	fields := strings.Fields(raw)
	if len(fields) >= 1 {
		f, _ := strconv.ParseFloat(fields[0], 64)
		return uint64(f)
	}
	return 0
}

func readOSPrettyName() string {
	f, err := os.Open(osReleasePath())
	if err != nil {
		return runtime.GOOS
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

func readCPUModel() string {
	f, err := os.Open(filepath.Join(procRoot(), "cpuinfo"))
	if err != nil {
		return runtime.GOARCH
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "model name") {
			if idx := strings.IndexByte(line, ':'); idx >= 0 {
				return strings.TrimSpace(line[idx+1:])
			}
		}
	}
	return runtime.GOARCH
}

func readFirstLine(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
}

func detectLocalIP() string {
	conn, err := net.DialTimeout("udp", "8.8.8.8:80", time.Second)
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
