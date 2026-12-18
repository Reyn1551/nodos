package collector

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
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
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	switch {
	case lookPath("apt"):
		st.Manager = "apt"
		cmd := exec.CommandContext(cctx, "apt", "list", "--upgradable")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		if err != nil && len(out) == 0 {
			st.Error = "apt list failed: " + err.Error()
			return st
		}
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			line := sc.Text()
			if !strings.Contains(line, "[upgradable from") {
				continue
			}
			st.PendingTotal++
			if strings.Contains(line, "-security") {
				st.PendingSecurity++
			}
		}
	case lookPath("dnf"):
		st.Manager = "dnf"
		// Exit code 100 means updates are available.
		out, err := exec.CommandContext(cctx, "dnf", "-q", "-C", "check-update").Output()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 100 {
				st.Error = "dnf check-update failed: " + err.Error()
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
			for _, line := range strings.Split(string(sec), "\n") {
				if strings.TrimSpace(line) != "" {
					st.PendingSecurity++
				}
			}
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

func lookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
