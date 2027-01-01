package collector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

const (
	secUnknown  = "unknown"
	secActive   = "active"
	secInactive = "inactive"

	maxAuthLogBytes = 24 << 20 // read at most this much from the end of a log file
	maxAuthLogLines = 400_000
	maxTrackedIPs   = 5000
)

// hostFilesReadable is false when the agent runs in a container that only mounts /proc: the files it
// would find under /etc are then its own, not the host's.
func hostFilesReadable() bool {
	return strings.TrimSpace(os.Getenv("NODOS_HOST_PROC")) == "" || strings.TrimSpace(os.Getenv("NODOS_HOST_ROOT")) != ""
}

func inContainerMode() bool {
	return strings.TrimSpace(os.Getenv("NODOS_HOST_PROC")) != "" || strings.TrimSpace(os.Getenv("NODOS_HOST_ROOT")) != ""
}

// SampleHostSecurity reads the security-relevant state of the host. It changes nothing.
func SampleHostSecurity(ctx context.Context) *protocol.HostSecurity {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	now := time.Now()
	h := &protocol.HostSecurity{
		CheckedAt:       now.UTC(),
		SSHRootLogin:    secUnknown,
		SSHPasswordAuth: secUnknown,
		Firewall:        secUnknown,
		Fail2ban:        secUnknown,
		AutoUpdates:     secUnknown,
	}
	names := processNames()
	if len(names) > 0 {
		h.Fail2ban = secInactive
		for _, tool := range []string{"fail2ban-server", "crowdsec", "sshguard"} {
			// The kernel cuts process names to 15 characters.
			if names[tool[:min(len(tool), 15)]] {
				h.Fail2ban = secActive
			}
		}
	}
	h.ListeningPorts = sampleListeningPorts()

	sampleFirewall(ctx, h)
	if hostFilesReadable() {
		sampleSSHSettings(ctx, h)
		h.AutoUpdates = autoUpdatesState()
		sampleAccounts(h)
	} else {
		h.Notes = append(h.Notes, "The agent runs in a container without the host's /etc mounted, so SSH settings, accounts and automatic updates cannot be checked. Mount /etc and /var/log read-only and set NODOS_HOST_ROOT=/host.")
	}
	sampleSSHLogins(ctx, h, now)
	return h
}

// ---------- SSH settings ----------

func sampleSSHSettings(ctx context.Context, h *protocol.HostSecurity) {
	settings := map[string]string{}
	if !inContainerMode() {
		if path := findSSHD(); path != "" {
			if out, err := exec.CommandContext(ctx, path, "-T").Output(); err == nil {
				readSSHDSettings(bytes.NewReader(out), settings, nil)
			}
		}
	}
	if len(settings) == 0 {
		f, err := os.Open(hostPath("/etc/ssh/sshd_config"))
		if err != nil {
			h.Notes = append(h.Notes, "No SSH server configuration was found on this host.")
			return
		}
		defer f.Close()
		readSSHDSettings(f, settings, func(pattern string) {
			if !strings.HasPrefix(pattern, "/") {
				pattern = "/etc/ssh/" + pattern
			}
			files, _ := filepath.Glob(hostPath(pattern))
			for _, name := range files {
				if inc, err := os.Open(name); err == nil {
					readSSHDSettings(inc, settings, nil)
					_ = inc.Close()
				}
			}
		})
	}
	h.SSHRootLogin = strings.Replace(sshdValue(settings, "permitrootlogin", "prohibit-password"), "without-password", "prohibit-password", 1)
	h.SSHPasswordAuth = sshdValue(settings, "passwordauthentication", "yes")
	h.SSHPort, _ = strconv.Atoi(sshdValue(settings, "port", "22"))
}

func sshdValue(settings map[string]string, key, fallback string) string {
	if v := settings[key]; v != "" {
		return v
	}
	return fallback
}

func findSSHD() string {
	if p, err := exec.LookPath("sshd"); err == nil {
		return p
	}
	if _, err := os.Stat("/usr/sbin/sshd"); err == nil {
		return "/usr/sbin/sshd"
	}
	return ""
}

// readSSHDSettings collects global sshd keywords. As in sshd itself, the first value wins, and
// everything after a Match line applies to some connections only, so it is ignored.
func readSSHDSettings(r io.Reader, into map[string]string, include func(pattern string)) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, _ := strings.Cut(strings.Replace(line, "=", " ", 1), " ")
		key = strings.ToLower(key)
		fields := strings.Fields(val)
		switch {
		case key == "match":
			return
		case key == "include":
			if include != nil {
				for _, p := range fields {
					include(strings.Trim(p, `"`))
				}
			}
		case len(fields) > 0 && into[key] == "":
			into[key] = strings.ToLower(strings.Trim(fields[0], `"`))
		}
	}
}

// ---------- Firewall ----------

func sampleFirewall(ctx context.Context, h *protocol.HostSecurity) {
	if inContainerMode() {
		if raw, err := os.ReadFile(hostPath("/etc/ufw/ufw.conf")); err == nil && hostFilesReadable() &&
			regexp.MustCompile(`(?mi)^\s*ENABLED\s*=\s*yes`).Match(raw) {
			h.Firewall, h.FirewallDetail = secActive, "ufw"
			return
		}
		h.Notes = append(h.Notes, "The firewall cannot be checked from inside a container. Install the agent on the host to check it.")
		return
	}
	run := func(name string, args ...string) (string, bool) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		return string(out), err == nil
	}
	checked := false
	if out, ok := run("ufw", "status"); ok {
		checked = true
		if strings.Contains(out, "Status: active") {
			h.Firewall, h.FirewallDetail = secActive, "ufw"
			return
		}
	}
	if out, ok := run("firewall-cmd", "--state"); ok && strings.TrimSpace(out) == "running" {
		h.Firewall, h.FirewallDetail = secActive, "firewalld"
		return
	}
	if out, ok := run("nft", "list", "ruleset"); ok {
		checked = true
		if nftBlocksInput(out) {
			h.Firewall, h.FirewallDetail = secActive, "nftables"
			return
		}
	}
	if out, ok := run("iptables", "-S", "INPUT"); ok {
		checked = true
		if iptablesBlocksInput(out) {
			h.Firewall, h.FirewallDetail = secActive, "iptables"
			return
		}
	}
	if checked {
		h.Firewall = secInactive
		return
	}
	h.Notes = append(h.Notes, "No firewall tool could be read (ufw, firewalld, nftables, iptables).")
}

var reNFTDropAll = regexp.MustCompile(`^(counter( packets \d+ bytes \d+)? )?(drop|reject)\b`)

// nftBlocksInput reports whether an input chain drops by default. Rules that only drop some
// addresses, such as the ones fail2ban adds, do not count.
func nftBlocksInput(ruleset string) bool {
	input := false
	for _, line := range strings.Split(ruleset, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "chain "):
			input = false
		case strings.Contains(line, "hook input"):
			input = true
			if strings.Contains(line, "policy drop") {
				return true
			}
		case input && reNFTDropAll.MatchString(line):
			return true
		}
	}
	return false
}

func iptablesBlocksInput(rules string) bool {
	for _, line := range strings.Split(rules, "\n") {
		line = strings.TrimSpace(line)
		if line == "-P INPUT DROP" || line == "-P INPUT REJECT" ||
			strings.HasPrefix(line, "-A INPUT -j DROP") || strings.HasPrefix(line, "-A INPUT -j REJECT") {
			return true
		}
	}
	return false
}

// ---------- Automatic updates and accounts ----------

var reUnattended = regexp.MustCompile(`(?m)^\s*APT::Periodic::Unattended-Upgrade\s+"?([^";]+)"?\s*;`)

func autoUpdatesState() string {
	if files, _ := filepath.Glob(hostPath("/etc/apt/apt.conf.d/*")); len(files) > 0 {
		state := secInactive
		for _, f := range files { // Glob sorts by name, and apt lets the last value win
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, m := range reUnattended.FindAllSubmatch(raw, -1) {
				state = secActive
				if string(m[1]) == "0" {
					state = secInactive
				}
			}
		}
		return state
	}
	if _, err := os.Stat(hostPath("/etc/dnf")); err == nil {
		for _, p := range []string{"dnf-automatic.timer", "dnf-automatic-install.timer", "dnf5-automatic.timer"} {
			if _, err := os.Lstat(hostPath("/etc/systemd/system/timers.target.wants/" + p)); err == nil {
				return secActive
			}
		}
		return secInactive
	}
	return secUnknown
}

func sampleAccounts(h *protocol.HostSecurity) {
	passwd, err := os.ReadFile(hostPath("/etc/passwd"))
	if err != nil {
		return
	}
	shadow, _ := os.ReadFile(hostPath("/etc/shadow"))
	h.ExtraRootUsers, h.EmptyPasswordUsers = inspectAccounts(string(passwd), string(shadow))
	if !inContainerMode() { // home directories are not mounted into the container
		h.SSHKeys, h.SSHKeysRead = sampleSSHKeys(string(passwd))
	}
}

// inspectAccounts returns uid 0 accounts other than root, and login accounts whose password is empty.
func inspectAccounts(passwd, shadow string) (extraRoot, emptyPassword []string) {
	empty := map[string]bool{}
	for _, line := range strings.Split(shadow, "\n") {
		if f := strings.Split(line, ":"); len(f) >= 2 && f[0] != "" && f[1] == "" {
			empty[f[0]] = true
		}
	}
	for _, line := range strings.Split(passwd, "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) < 7 {
			continue
		}
		if f[2] == "0" && f[0] != "root" {
			extraRoot = append(extraRoot, f[0])
		}
		shell := filepath.Base(f[6])
		if (empty[f[0]] || f[1] == "") && shell != "nologin" && shell != "false" {
			emptyPassword = append(emptyPassword, f[0])
		}
	}
	return extraRoot, emptyPassword
}

// ---------- Listening ports ----------

func processNames() map[string]bool {
	out := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(procRoot(), "[0-9]*", "comm"))
	for _, f := range files {
		if n := readFirstLine(f); n != "" {
			out[strings.TrimSpace(n)] = true
		}
	}
	return out
}

func sampleListeningPorts() []protocol.ListeningPort {
	type sock struct {
		p     protocol.ListeningPort
		inode string
	}
	var socks []sock
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		// PID 1 lives in the host's network namespace even when the agent does not.
		f, err := os.Open(filepath.Join(procRoot(), "1", "net", name))
		if err != nil {
			if f, err = os.Open(filepath.Join(procRoot(), "net", name)); err != nil {
				continue
			}
		}
		parseProcNet(f, strings.TrimSuffix(name, "6"), func(p protocol.ListeningPort, inode string) {
			socks = append(socks, sock{p, inode})
		})
		_ = f.Close()
	}
	if len(socks) == 0 {
		return []protocol.ListeningPort{}
	}
	want := map[string]string{}
	for _, s := range socks {
		want[s.inode] = ""
	}
	resolveSocketOwners(want)

	// IPv4 and IPv6 sockets of one service become one row; a public address wins over a private one.
	merged := map[string]protocol.ListeningPort{}
	for _, s := range socks {
		s.p.Process = want[s.inode]
		key := s.p.Proto + strconv.Itoa(s.p.Port)
		if old, ok := merged[key]; !ok || (s.p.Public && !old.Public) {
			merged[key] = s.p
		}
	}
	out := make([]protocol.ListeningPort, 0, len(merged))
	for _, p := range merged {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Public != out[j].Public {
			return out[i].Public
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Proto < out[j].Proto
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// parseProcNet reads /proc/net/{tcp,udp}[6] and emits sockets that wait for traffic.
func parseProcNet(r io.Reader, proto string, emit func(p protocol.ListeningPort, inode string)) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || !strings.Contains(f[1], ":") {
			continue
		}
		if (proto == "tcp" && f[3] != "0A") || (proto == "udp" && f[3] != "07") {
			continue
		}
		addr, port, ok := decodeProcAddr(f[1])
		// High UDP ports are almost always short-lived client sockets.
		if !ok || port == 0 || (proto == "udp" && port >= 32768) {
			continue
		}
		public := !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() && !addr.IsMulticast()
		emit(protocol.ListeningPort{Proto: proto, Port: port, Address: addr.String(), Public: public}, f[9])
	}
}

// decodeProcAddr decodes "0100007F:1F90": each 32-bit group is in the byte order of the CPU, which is
// little-endian on every architecture the agent ships for.
func decodeProcAddr(s string) (netip.Addr, int, bool) {
	hexIP, hexPort, _ := strings.Cut(s, ":")
	raw, err := hex.DecodeString(hexIP)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, 0, false
	}
	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	addr, _ := netip.AddrFromSlice(raw)
	return addr.Unmap(), int(port), true
}

// resolveSocketOwners fills in the process name for each wanted socket inode.
func resolveSocketOwners(want map[string]string) {
	entries, err := os.ReadDir(procRoot())
	if err != nil {
		return
	}
	left := len(want)
	for _, e := range entries {
		if left == 0 {
			return
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(procRoot(), e.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
			if owner, ok := want[inode]; ok && owner == "" {
				want[inode] = strings.TrimSpace(readFirstLine(filepath.Join(dir, "comm")))
				left--
			}
		}
	}
}

// ---------- SSH logins ----------

func sampleSSHLogins(ctx context.Context, h *protocol.HostSecurity, now time.Time) {
	since := now.Add(-24 * time.Hour)
	c := newLoginCounter(since)
	if !inContainerMode() && lookPath("journalctl") {
		cmd := exec.CommandContext(ctx, "journalctl", "-t", "sshd", "-t", "sshd-session", "--since", "-24h", "-o", "short-unix", "-q", "--no-pager")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		if out, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
			c.read(out, now)
			_, _ = io.Copy(io.Discard, out)
			if cmd.Wait() == nil && c.lines > 0 {
				c.fill(h)
				return
			}
		}
	}
	if hostFilesReadable() {
		c = newLoginCounter(since)
		found := false
		for _, p := range []string{"/var/log/auth.log.1", "/var/log/auth.log", "/var/log/secure"} {
			f, err := os.Open(hostPath(p))
			if err != nil {
				continue
			}
			if st, err := f.Stat(); err == nil && !st.IsDir() {
				if st.ModTime().After(since) {
					if st.Size() > maxAuthLogBytes {
						_, _ = f.Seek(-maxAuthLogBytes, io.SeekEnd)
					}
					c.read(f, now)
				}
				found = found || !strings.HasSuffix(p, ".1")
			}
			_ = f.Close()
		}
		if found {
			c.fill(h)
			return
		}
	}
	h.Notes = append(h.Notes, "SSH login history could not be read (no journal and no auth.log).")
}

var (
	reSSHLine     = regexp.MustCompile(`^(.+?) \S+ sshd(?:-session)?\[\d+\]: (.*)$`)
	reSSHAccepted = regexp.MustCompile(`^Accepted \S+ for (\S+) from (\S+) port \d+`)
	// The user name is chosen by the attacker and may itself contain "from 1.2.3.4 port 22",
	// so the greedy match takes the last address, which sshd wrote.
	reSSHFailed  = regexp.MustCompile(`^Failed \S+ for (.*) from (\S+) port \d+`)
	reSSHInvalid = regexp.MustCompile(`^Invalid user .* from (\S+) port \d+`)
)

type loginCounter struct {
	since    time.Time
	lines    int
	failed   int
	failedBy map[string]*protocol.SSHSource
	accepted map[string]*protocol.SSHSource
}

func newLoginCounter(since time.Time) *loginCounter {
	return &loginCounter{since: since, failedBy: map[string]*protocol.SSHSource{}, accepted: map[string]*protocol.SSHSource{}}
}

func (c *loginCounter) read(r io.Reader, now time.Time) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() && c.lines < maxAuthLogLines {
		m := reSSHLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		at, ok := parseLogTime(m[1], now)
		if !ok || at.Before(c.since) {
			continue
		}
		c.lines++
		c.message(at.UTC(), m[2])
	}
}

func (c *loginCounter) message(at time.Time, msg string) {
	if m := reSSHAccepted.FindStringSubmatch(msg); m != nil {
		bump(c.accepted, m[1]+"|"+m[2], m[2], m[1], at)
		return
	}
	ip := ""
	if m := reSSHInvalid.FindStringSubmatch(msg); m != nil {
		ip = m[1]
	} else if m := reSSHFailed.FindStringSubmatch(msg); m != nil && !strings.HasPrefix(m[1], "invalid user ") {
		ip = m[2] // attempts for unknown users were already counted by their "Invalid user" line
	}
	if ip != "" {
		c.failed++
		bump(c.failedBy, ip, ip, "", at)
	}
}

func bump(m map[string]*protocol.SSHSource, key, ip, user string, at time.Time) {
	s := m[key]
	if s == nil {
		if len(m) >= maxTrackedIPs || len(ip) > 64 || len(user) > 64 {
			return
		}
		s = &protocol.SSHSource{IP: ip, User: user}
		m[key] = s
	}
	s.Count++
	if at.After(s.LastAt) {
		s.LastAt = at
	}
}

func (c *loginCounter) fill(h *protocol.HostSecurity) {
	h.SSHLogRead = true
	h.FailedLogins = c.failed
	h.FailedSources = topSources(c.failedBy, 10, func(a, b protocol.SSHSource) bool { return a.Count > b.Count })
	h.AcceptedLogins = topSources(c.accepted, 50, func(a, b protocol.SSHSource) bool { return a.LastAt.After(b.LastAt) })
}

func topSources(m map[string]*protocol.SSHSource, n int, before func(a, b protocol.SSHSource) bool) []protocol.SSHSource {
	out := make([]protocol.SSHSource, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if before(out[i], out[j]) != before(out[j], out[i]) {
			return before(out[i], out[j])
		}
		return out[i].IP+out[i].User < out[j].IP+out[j].User
	})
	return out[:min(len(out), n)]
}

// parseLogTime understands journalctl's short-unix, RFC 3339 (new rsyslog), and "Dec 25 10:00:00".
func parseLogTime(s string, now time.Time) (time.Time, bool) {
	if secs, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Unix(int64(secs), 0), true
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	t, err := time.ParseInLocation("Jan _2 15:04:05", s, now.Location())
	if err != nil {
		return time.Time{}, false
	}
	t = t.AddDate(now.Year(), 0, 0)
	if t.After(now.Add(24 * time.Hour)) {
		t = t.AddDate(-1, 0, 0) // a December line read in January
	}
	return t, true
}
