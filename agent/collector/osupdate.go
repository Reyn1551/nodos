package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

const (
	osUpdateUnit = "nodos-os-update"
	osUpdateLog  = "/var/log/nodos-os-update.log"
	osUpdateMark = "[nodos] "
)

// The scripts are fixed text. The only input is the scope, which picks one of them.
const (
	osUpdateHead = `exec >` + osUpdateLog + ` 2>&1
echo "[nodos] scope=%s started=$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)"
trap 'echo "[nodos] exit=$? finished=$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)"' EXIT
set -e
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
`
	aptRefresh = `apt-get -q -o DPkg::Lock::Timeout=300 update
`
	// Changed configuration files keep the version on this server, as unattended-upgrades does.
	aptInstall = `apt() { apt-get -q -y -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"; }
`
	aptSecurity = aptRefresh + aptInstall + `packages=$(command apt list --upgradable 2>/dev/null | sed -n 's#^\([a-z0-9][a-z0-9.+-]*\)/[^ ]*-security.*#\1#p' | sort -u)
if [ -z "$packages" ]; then echo "[nodos] No security update is waiting."; exit 0; fi
apt install --only-upgrade $packages
`
	aptAll = aptRefresh + aptInstall + `apt upgrade --with-new-pkgs
`
	dnfRefresh  = "dnf -q makecache --refresh\n"
	dnfSecurity = "dnf -y upgrade --refresh --security\n"
	dnfAll      = "dnf -y upgrade --refresh\n"
)

func osUpdateScript(manager, scope string) (string, error) {
	if !protocol.ValidUpdateScope(scope) {
		return "", fmt.Errorf("unknown update scope %q", scope)
	}
	bodies := map[string]string{
		"apt" + protocol.UpdateScopeRefresh: aptRefresh, "apt" + protocol.UpdateScopeSecurity: aptSecurity, "apt" + protocol.UpdateScopeAll: aptAll,
		"dnf" + protocol.UpdateScopeRefresh: dnfRefresh, "dnf" + protocol.UpdateScopeSecurity: dnfSecurity, "dnf" + protocol.UpdateScopeAll: dnfAll,
	}
	body, ok := bodies[manager+scope]
	if !ok {
		return "", errors.New("no supported package manager (apt or dnf) found")
	}
	return fmt.Sprintf(osUpdateHead, scope) + body, nil
}

// StartOSUpdate starts a package update in its own systemd unit. It must not be a child of the agent:
// the agent's memory limit would kill it, and a restart of the agent would stop it halfway.
func StartOSUpdate(ctx context.Context, scope string) error {
	if inContainerMode() {
		return errors.New("the agent runs in a container here, so it cannot install updates; run them on the server itself")
	}
	if os.Geteuid() != 0 {
		return errors.New("the agent needs to run as root to install updates")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil || !lookPath("systemd-run") {
		return errors.New("installing updates from Nodos needs systemd on the server")
	}
	manager := ""
	switch {
	case lookPath("apt-get"):
		manager = "apt"
	case lookPath("dnf"):
		manager = "dnf"
	}
	script, err := osUpdateScript(manager, scope)
	if err != nil {
		return err
	}
	if osUpdateRunning(ctx) {
		return errors.New("an update is already running on this server")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemd-run", "--unit="+osUpdateUnit, "--collect", "--quiet",
		"--description=Package update started from Nodos", "--property=Nice=10", "--property=IOSchedulingClass=idle",
		"--property=UMask=0077", "/bin/sh", "-c", escapeUnitArg(script)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not start the update: %s", nonEmpty(strings.TrimSpace(string(out)), err.Error()))
	}
	return nil
}

// escapeUnitArg stops systemd from expanding $ in the script before the shell sees it.
func escapeUnitArg(s string) string { return strings.ReplaceAll(s, "$", "$$") }

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func osUpdateRunning(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(cctx, "systemctl", "is-active", osUpdateUnit).Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating", "deactivating", "reloading":
		return true
	}
	return false
}

// OSUpdateStatus reports the running update, or the last one that was started from Nodos.
func OSUpdateStatus(ctx context.Context) protocol.OSUpdateJob {
	running := osUpdateRunning(ctx)
	head, tail := readHeadAndTail(osUpdateLog, 512, 24*1024)
	return parseOSUpdateLog(head, tail, running)
}

func parseOSUpdateLog(head, tail string, running bool) protocol.OSUpdateJob {
	job := protocol.OSUpdateJob{State: "idle", Log: strings.TrimSpace(tail)}
	first, _, _ := strings.Cut(head, "\n")
	for _, f := range strings.Fields(strings.TrimPrefix(first, osUpdateMark)) {
		if v, ok := strings.CutPrefix(f, "scope="); ok {
			job.Scope = v
		}
		if v, ok := strings.CutPrefix(f, "started="); ok {
			job.StartedAt = parseUTC(v)
		}
	}
	if running {
		job.State = "running"
		return job
	}
	if job.StartedAt == nil {
		return job
	}
	job.State = "interrupted"
	if i := strings.LastIndex(tail, osUpdateMark+"exit="); i >= 0 {
		for _, f := range strings.Fields(strings.TrimPrefix(tail[i:], osUpdateMark)) {
			if v, ok := strings.CutPrefix(f, "exit="); ok {
				job.ExitCode, _ = strconv.Atoi(v)
			}
			if v, ok := strings.CutPrefix(f, "finished="); ok {
				job.FinishedAt = parseUTC(v)
			}
		}
		job.State = "done"
		if job.ExitCode != 0 {
			job.State = "failed"
		}
	}
	return job
}

func parseUTC(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

func readHeadAndTail(path string, headBytes, tailBytes int64) (head, tail string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	h, _ := io.ReadAll(io.LimitReader(f, headBytes))
	if st, err := f.Stat(); err == nil && st.Size() > tailBytes {
		_, _ = f.Seek(-tailBytes, io.SeekEnd)
	} else {
		_, _ = f.Seek(0, io.SeekStart)
	}
	t, _ := io.ReadAll(io.LimitReader(f, tailBytes))
	return string(h), strings.ToValidUTF8(string(t), "")
}

// OSUpdateLogTime is when an update from Nodos last wrote output, or zero when there was none.
func OSUpdateLogTime() time.Time {
	st, err := os.Stat(osUpdateLog)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}
