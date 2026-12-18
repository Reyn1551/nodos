package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/security"
)

// DepAudit is the result of one dependency audit tool run.
type DepAudit struct {
	Ecosystem string `json:"ecosystem"`
	Tool      string `json:"tool"`
	Status    string `json:"status"` // ok | vulns | skipped | error
	Critical  int    `json:"critical"`
	High      int    `json:"high"`
	Moderate  int    `json:"moderate"`
	Low       int    `json:"low"`
	Total     int    `json:"total"`
	Detail    string `json:"detail"`
}

// ProjectInspection describes the deploy checkout and its dependency health.
type ProjectInspection struct {
	Git         bool       `json:"git"`
	Branch      string     `json:"branch"`
	Head        string     `json:"head"`
	DirtyFiles  int        `json:"dirty_files"`
	DirtySample []string   `json:"dirty_sample"`
	Deps        []DepAudit `json:"deps"`
}

// InspectProject looks at the folder of a compose file: git state and known-vulnerable dependencies.
// Audit tools only run when they are already installed; nothing is downloaded.
func InspectProject(ctx context.Context, composeTarget string) (ProjectInspection, error) {
	var res ProjectInspection
	clean, err := security.ValidateComposePath(composeTarget)
	if err != nil {
		return res, err
	}
	if _, err := os.Stat(clean); err != nil {
		return res, fmt.Errorf("compose file not found on this VPS: %s", clean)
	}
	dir := filepath.Dir(clean)
	logs := &limitedBuffer{max: 1024}
	g := gitRunner{ctx, dir, logs}
	if top, err := g.quiet("rev-parse", "--show-toplevel"); err == nil && top != "" {
		g.dir = top
		res.Git = true
		res.Head, _ = g.quiet("rev-parse", "HEAD")
		if b, _ := g.quiet("rev-parse", "--abbrev-ref", "HEAD"); b != "HEAD" {
			res.Branch = b
		}
		if dirty, _ := g.quiet("status", "--porcelain", "--untracked-files=no"); dirty != "" {
			lines := strings.Split(dirty, "\n")
			res.DirtyFiles = len(lines)
			for _, l := range firstN(lines, 5) {
				if len(l) > 3 {
					l = strings.TrimSpace(l[2:])
				}
				res.DirtySample = append(res.DirtySample, l)
			}
		}
	}
	res.Deps = auditDependencies(ctx, dir)
	return res, nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func auditDependencies(ctx context.Context, dir string) []DepAudit {
	out := []DepAudit{}
	if fileExists(filepath.Join(dir, "package-lock.json")) {
		out = append(out, auditNPM(ctx, dir))
	} else if fileExists(filepath.Join(dir, "package.json")) {
		out = append(out, DepAudit{Ecosystem: "npm", Tool: "npm audit", Status: "skipped", Detail: "package.json without package-lock.json (npm audit needs a lockfile)"})
	}
	if fileExists(filepath.Join(dir, "go.mod")) {
		out = append(out, auditGo(ctx, dir))
	}
	for _, req := range []string{"requirements.txt", "requirements.lock"} {
		if fileExists(filepath.Join(dir, req)) {
			out = append(out, auditPip(ctx, dir, req))
			break
		}
	}
	return out
}

func runAuditTool(ctx context.Context, dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &limitedBuffer{max: 2048}
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("timed out")
	}
	return stdout.Bytes(), err
}

func auditNPM(ctx context.Context, dir string) DepAudit {
	d := DepAudit{Ecosystem: "npm", Tool: "npm audit"}
	if _, err := exec.LookPath("npm"); err != nil {
		d.Status, d.Detail = "skipped", "npm is not installed on the VPS"
		return d
	}
	// npm audit exits 1 when it finds vulnerabilities, so only the JSON decides.
	raw, _ := runAuditTool(ctx, dir, 90*time.Second, "npm", "audit", "--json", "--omit=dev")
	var parsed struct {
		Metadata struct {
			Vulnerabilities struct {
				Critical int `json:"critical"`
				High     int `json:"high"`
				Moderate int `json:"moderate"`
				Low      int `json:"low"`
				Total    int `json:"total"`
			} `json:"vulnerabilities"`
		} `json:"metadata"`
		Error *struct {
			Summary string `json:"summary"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		d.Status, d.Detail = "error", "could not read npm audit output"
		return d
	}
	if parsed.Error != nil {
		d.Status, d.Detail = "error", truncateText(parsed.Error.Summary, 200)
		return d
	}
	v := parsed.Metadata.Vulnerabilities
	d.Critical, d.High, d.Moderate, d.Low = v.Critical, v.High, v.Moderate, v.Low
	d.Total = v.Total
	if d.Total == 0 {
		d.Total = v.Critical + v.High + v.Moderate + v.Low
	}
	d.Status = "ok"
	if d.Total > 0 {
		d.Status = "vulns"
	}
	return d
}

func auditGo(ctx context.Context, dir string) DepAudit {
	d := DepAudit{Ecosystem: "go", Tool: "govulncheck"}
	if _, err := exec.LookPath("govulncheck"); err != nil {
		d.Status, d.Detail = "skipped", "govulncheck is not installed on the VPS"
		return d
	}
	raw, err := runAuditTool(ctx, dir, 150*time.Second, "govulncheck", "-format", "json", "./...")
	if err != nil && len(raw) == 0 {
		d.Status, d.Detail = "error", "govulncheck failed: "+err.Error()
		return d
	}
	// The JSON stream holds one object per message; a "finding" whose trace reaches a function is reachable.
	seen := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var msg struct {
			Finding *struct {
				OSV   string `json:"osv"`
				Trace []struct {
					Function string `json:"function"`
				} `json:"trace"`
			} `json:"finding"`
		}
		if err := dec.Decode(&msg); err != nil {
			break
		}
		if msg.Finding == nil || len(msg.Finding.Trace) == 0 || msg.Finding.Trace[0].Function == "" {
			continue
		}
		seen[msg.Finding.OSV] = true
	}
	// govulncheck has no severity in its output: reachable vulnerabilities count as high.
	d.High = len(seen)
	d.Total = d.High
	d.Status = "ok"
	if d.Total > 0 {
		d.Status = "vulns"
	}
	return d
}

func auditPip(ctx context.Context, dir, reqFile string) DepAudit {
	d := DepAudit{Ecosystem: "python", Tool: "pip-audit"}
	if _, err := exec.LookPath("pip-audit"); err != nil {
		d.Status, d.Detail = "skipped", "pip-audit is not installed on the VPS"
		return d
	}
	raw, _ := runAuditTool(ctx, dir, 150*time.Second, "pip-audit", "-r", reqFile, "-f", "json", "--progress-spinner", "off")
	var parsed struct {
		Dependencies []struct {
			Vulns []struct {
				ID string `json:"id"`
			} `json:"vulns"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		d.Status, d.Detail = "error", "could not read pip-audit output"
		return d
	}
	for _, dep := range parsed.Dependencies {
		d.Total += len(dep.Vulns)
	}
	// pip-audit reports no severity: count them as moderate so they warn without failing the audit.
	d.Moderate = d.Total
	d.Status = "ok"
	if d.Total > 0 {
		d.Status = "vulns"
	}
	return d
}

func truncateText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
