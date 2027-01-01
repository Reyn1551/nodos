package collector

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

// hostPath maps an absolute path into the host root when the agent runs in a container (NODOS_HOST_ROOT).
func hostPath(p string) string {
	if root := strings.TrimSpace(os.Getenv("NODOS_HOST_ROOT")); root != "" {
		return strings.TrimRight(root, "/") + p
	}
	return p
}

// SampleOSUpdates counts pending package updates without changing anything on the host.
// It reads cached package metadata only (apt list / dnf check-update -C), so it never refreshes indexes.
func SampleOSUpdates(ctx context.Context) *protocol.UpdateStatus {
	st := &protocol.UpdateStatus{CheckedAt: time.Now().UTC()}
	if _, err := os.Stat(hostPath("/var/run/reboot-required")); err == nil {
		st.RebootRequired = true
	}
	if t := packageListTime(); !t.IsZero() {
		st.ListUpdatedAt = &t
	}
	cctx, cancel := context.WithTimeout(ctx, updatesTimeout)
	defer cancel()
	failed := func(what string, err error) {
		if cctx.Err() == context.DeadlineExceeded {
			st.Error = fmt.Sprintf("%s did not finish within %.0f seconds", what, updatesTimeout.Seconds())
			return
		}
		st.Error = what + " failed: " + err.Error()
	}

	switch {
	case lookPath("apt"):
		st.Manager = "apt"
		cmd := exec.CommandContext(cctx, "apt", "list", "--upgradable")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		// A killed apt can leave half a list behind, which would look like few updates.
		if err != nil && (len(out) == 0 || cctx.Err() != nil) {
			failed("apt list", err)
			return st
		}
		total, security := parseAptUpgradable(out)
		st.PendingTotal, st.PendingSecurity, st.SecurityPackages = total, len(security), capList(security, maxListedPackages)
	case lookPath("dnf"):
		st.Manager = "dnf"
		// Exit code 100 means updates are available.
		out, err := exec.CommandContext(cctx, "dnf", "-q", "-C", "check-update").Output()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 100 {
				failed("dnf check-update", err)
				return st
			}
		}
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && strings.Contains(f[0], ".") {
				st.PendingTotal++
			}
		}
		if sec, err := exec.CommandContext(cctx, "dnf", "-q", "-C", "updateinfo", "list", "--security").Output(); err == nil {
			security := parseDnfSecurity(sec)
			st.PendingSecurity, st.SecurityPackages = len(security), capList(security, maxListedPackages)
		}
		if lookPath("needs-restarting") && exec.CommandContext(cctx, "needs-restarting", "-r").Run() != nil {
			st.RebootRequired = true
		}
	default:
		st.Manager = "unknown"
		st.Error = "no supported package manager (apt or dnf) found"
	}
	return st
}

const (
	updatesTimeout    = 60 * time.Second
	maxListedPackages = 300
)

// parseAptUpgradable reads `apt list --upgradable`: the number of updates, and the names of the packages
// with a security fix ("openssl/noble-updates,noble-security 3.0.13 amd64 [upgradable from: 3.0.11]").
func parseAptUpgradable(out []byte) (total int, security []string) {
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, "[upgradable from") {
			continue
		}
		total++
		name, rest, _ := strings.Cut(line, "/")
		pockets, _, _ := strings.Cut(rest, " ")
		if strings.Contains(pockets, "-security") && !seen[name] {
			seen[name] = true
			security = append(security, name)
		}
	}
	sort.Strings(security)
	return total, security
}

var reRPMVersion = regexp.MustCompile(`-\d.*$`)

// parseDnfSecurity reads `dnf updateinfo list --security`. One package can appear in several advisories.
func parseDnfSecurity(out []byte) []string {
	seen := map[string]bool{}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		// dnf4 prints "ADVISORY type package", dnf5 adds the date behind it.
		for _, field := range f[2:] {
			if name := reRPMVersion.ReplaceAllString(field, ""); name != field && name != "" && strings.Contains(field, ".") {
				if !seen[name] {
					seen[name] = true
					names = append(names, name)
				}
				break
			}
		}
	}
	sort.Strings(names)
	return names
}

func capList(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// packageListTime tells when the package lists were last refreshed. Counting against an old list
// misses every fix that came out since.
func packageListTime() time.Time {
	var newest time.Time
	for _, p := range []string{"/var/lib/apt/periodic/update-success-stamp", "/var/lib/apt/lists/partial", "/var/cache/libdnf5", "/var/cache/dnf"} {
		if st, err := os.Stat(hostPath(p)); err == nil && st.ModTime().After(newest) {
			newest = st.ModTime().UTC()
		}
	}
	return newest
}

func lookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
