package collector

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

func SampleSystemdUnits(ctx context.Context, limit int) ([]protocol.SystemdUnit, string) {
	if limit <= 0 {
		limit = 30
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "systemctl", "list-units", "--type=service", "--all", "--no-pager", "--plain", "--no-legend")
	out, err := cmd.Output()
	if err != nil {
		return nil, "unavailable"
	}

	// Failed units always come first and are never truncated (capped at 200) so the
	// control plane can alert on them even when a host runs hundreds of services.
	var failed, rest []protocol.SystemdUnit
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(sc.Text()), "● "))
		if len(fields) < 4 {
			continue
		}
		desc := ""
		if len(fields) > 4 {
			desc = strings.Join(fields[4:], " ")
		}
		u := protocol.SystemdUnit{
			Name:        fields[0],
			LoadState:   fields[1],
			ActiveState: fields[2],
			SubState:    fields[3],
			Description: desc,
		}
		if u.ActiveState == "failed" {
			if len(failed) < 200 {
				failed = append(failed, u)
			}
			continue
		}
		rest = append(rest, u)
	}
	units := make([]protocol.SystemdUnit, 0, limit+len(failed))
	units = append(units, failed...)
	for _, u := range rest {
		if len(units) >= limit && len(units) >= len(failed) {
			break
		}
		units = append(units, u)
	}
	return units, "healthy"
}

func SystemdAction(ctx context.Context, unit, op string) (string, error) {
	allowed := map[string]bool{"start": true, "stop": true, "restart": true, "reload": true}
	if !allowed[op] {
		return "", fmt.Errorf("unsupported systemd action: %s", op)
	}
	if err := security.ValidateUnitName(unit); err != nil {
		return "", err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "systemctl", op, unit).CombinedOutput()
	return string(out), err
}

func SystemdLogs(ctx context.Context, unit string, lines string) (string, error) {
	if err := security.ValidateUnitName(unit); err != nil {
		return "", err
	}
	if lines == "" {
		lines = "100"
	}
	linesN, err := security.ValidateTailLines(lines)
	if err != nil {
		return "", err
	}
	lines = fmt.Sprintf("%d", linesN)
	cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "journalctl", "-u", unit, "-n", lines, "--no-pager").CombinedOutput()
	return string(out), err
}

func SampleCronJobs(ctx context.Context) []protocol.CronJob {
	jobs := make([]protocol.CronJob, 0)

	// Prefer direct spool file read when running as root or readable by user to avoid crontab -l journald spam.
	username := ""
	if u, err := user.Current(); err == nil && u.Username != "" {
		username = u.Username
	} else if envUser := strings.TrimSpace(os.Getenv("USER")); envUser != "" {
		username = envUser
	} else if os.Geteuid() == 0 {
		username = "root"
	}

	spoolHandled := false
	if username != "" {
		for _, dir := range []string{"/var/spool/cron/crontabs", "/var/spool/cron"} {
			p := filepath.Join(dir, username)
			if raw, err := os.ReadFile(p); err == nil {
				jobs = append(jobs, parseCrontab(string(raw), username, p, false)...)
				spoolHandled = true
				break
			} else if errors.Is(err, os.ErrNotExist) && os.Geteuid() == 0 {
				if info, derr := os.Stat(dir); derr == nil && info.IsDir() {
					spoolHandled = true
					break
				}
			}
		}
	}

	if !spoolHandled {
		cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(cmdCtx, "crontab", "-l").Output(); err == nil {
			jobs = append(jobs, parseCrontab(string(out), "current-user", "crontab -l", false)...)
		}
	}

	// System crontabs name the user in the sixth field.
	if raw, err := os.ReadFile(hostPath("/etc/crontab")); err == nil {
		jobs = append(jobs, parseCrontab(string(raw), "", "/etc/crontab", true)...)
	}
	if entries, err := os.ReadDir(hostPath("/etc/cron.d")); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join("/etc/cron.d", e.Name())
			if raw, err := os.ReadFile(hostPath(p)); err == nil {
				jobs = append(jobs, parseCrontab(string(raw), "", p, true)...)
			}
		}
	}
	return jobs
}

func parseCrontab(raw, defaultUser, source string, hasUserField bool) []protocol.CronJob {
	out := make([]protocol.CronJob, 0)
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.Contains(line, "=") && !strings.HasPrefix(line, "@") && !strings.Contains(line, " ") {
			continue
		}
		fields := strings.Fields(line)
		n := 5 // schedule fields
		if strings.HasPrefix(line, "@") {
			n = 1
		}
		runAs := defaultUser
		if hasUserField && len(fields) > n {
			runAs = fields[n]
			fields = append(fields[:n:n], fields[n+1:]...)
		}
		if len(fields) <= n || (n == 5 && !strings.ContainsAny(fields[0][:1], "0123456789*")) {
			continue // not a job, for example MAILTO="a b c d e f"
		}
		out = append(out, protocol.CronJob{
			User:     runAs,
			Schedule: strings.Join(fields[:n], " "),
			Command:  strings.Join(fields[n:], " "),
			Source:   source,
		})
	}
	return out
}
