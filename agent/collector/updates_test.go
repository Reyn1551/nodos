package collector

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/reynboo/nodos/internal/protocol"
)

const aptList = `Listing...
curl/noble-updates,noble-security 8.5.0-2ubuntu10.9 amd64 [upgradable from: 8.5.0-2ubuntu10.6]
openssl/stable-security 3.5.5-1 amd64 [upgradable from: 3.5.4-1]
g++-13/noble-security 13.4 amd64 [upgradable from: 13.3]
vim-security-plugin/noble-updates 2.0 all [upgradable from: 1.0]
base-files/noble-updates 13ubuntu10.4 amd64 [upgradable from: 13ubuntu10.3]
`

func TestParseAptUpgradable(t *testing.T) {
	total, security := parseAptUpgradable([]byte(aptList))
	if want := []string{"curl", "g++-13", "openssl"}; total != 5 || !reflect.DeepEqual(security, want) {
		t.Fatalf("total=%d security=%v", total, security)
	}
}

func TestParseDnfSecurity(t *testing.T) {
	dnf4 := "FEDORA-2026-1 Important/Sec. openssl-libs-1:3.2.2-3.fc42.x86_64\nFEDORA-2026-2 Moderate/Sec. openssl-libs-1:3.2.2-4.fc42.x86_64\n"
	dnf5 := "Name           Type     Severity  Package                    Issued\nFEDORA-2026-3  security Important kernel-core-6.18.2-1.fc43.x86_64 2026-12-20 01:02:03\n"
	if got := parseDnfSecurity([]byte(dnf4)); !reflect.DeepEqual(got, []string{"openssl-libs"}) {
		t.Fatalf("dnf4: %v", got)
	}
	if got := parseDnfSecurity([]byte(dnf5)); !reflect.DeepEqual(got, []string{"kernel-core"}) {
		t.Fatalf("dnf5: %v", got)
	}
}

func TestOSUpdateScriptRejectsUnknownInput(t *testing.T) {
	if _, err := osUpdateScript("apt", "all; rm -rf /"); err == nil {
		t.Fatal("an unknown scope must be refused")
	}
	if _, err := osUpdateScript("", protocol.UpdateScopeAll); err == nil {
		t.Fatal("a server without apt or dnf must be refused")
	}
}

// The script runs with a fake apt, so this shows which packages it would install.
func TestOSUpdateScriptInstallsOnlySecurityPackages(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	run := func(scope, list string, fail bool) (calls string, job protocol.OSUpdateJob) {
		t.Helper()
		dir := t.TempDir()
		write := func(name, body string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		write("list.txt", list)
		write("apt", "#!/bin/sh\ncat list.txt\n")
		exit := ""
		if fail {
			exit = "case \"$*\" in *install*) echo 'E: no space left'; exit 100;; esac\n"
		}
		write("apt-get", "#!/bin/sh\necho \"$@\" >> calls.txt\n"+exit)
		script, err := osUpdateScript("apt", scope)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(sh, "-c", "PATH=.:$PATH\n"+strings.ReplaceAll(script, osUpdateLog, "job.log"))
		cmd.Dir = dir
		_ = cmd.Run()
		c, _ := os.ReadFile(filepath.Join(dir, "calls.txt"))
		head, tail := readHeadAndTail(filepath.Join(dir, "job.log"), 512, 24*1024)
		return string(c), parseOSUpdateLog(head, tail, false)
	}

	calls, job := run(protocol.UpdateScopeSecurity, aptList, false)
	if !strings.Contains(calls, "install --only-upgrade curl g++-13 openssl\n") || strings.Contains(calls, "base-files") || strings.Contains(calls, "vim") {
		t.Fatalf("wrong packages:\n%s", calls)
	}
	if job.State != "done" || job.Scope != "security" || job.StartedAt == nil || job.FinishedAt == nil {
		t.Fatalf("%+v", job)
	}
	if calls, job = run(protocol.UpdateScopeSecurity, "Listing...\n", false); strings.Contains(calls, "install") || job.State != "done" {
		t.Fatalf("nothing to install: %s %+v", calls, job)
	}
	if _, job = run(protocol.UpdateScopeSecurity, aptList, true); job.State != "failed" || job.ExitCode != 100 || !strings.Contains(job.Log, "no space left") {
		t.Fatalf("a failed install must be reported: %+v", job)
	}
	if calls, _ = run(protocol.UpdateScopeRefresh, aptList, false); strings.Contains(calls, "install") || strings.Contains(calls, "upgrade") {
		t.Fatalf("refresh must not install anything: %s", calls)
	}
	if calls, _ = run(protocol.UpdateScopeAll, aptList, false); !strings.Contains(calls, "upgrade --with-new-pkgs") {
		t.Fatalf("all: %s", calls)
	}
}

func TestParseOSUpdateLogStates(t *testing.T) {
	head := "[nodos] scope=all started=2027-01-01T04:00:00Z\n"
	if j := parseOSUpdateLog("", "", false); j.State != "idle" {
		t.Fatalf("no log: %+v", j)
	}
	if j := parseOSUpdateLog(head, head+"Get:1", true); j.State != "running" {
		t.Fatalf("running: %+v", j)
	}
	if j := parseOSUpdateLog(head, head+"Get:1", false); j.State != "interrupted" {
		t.Fatalf("a job cut off by a reboot must not look finished: %+v", j)
	}
}
