package collector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/security"
)

var (
	reCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	reBranch = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)
)

// DeployResult reports which commit ran before and after a deploy.
type DeployResult struct {
	PreviousCommit string `json:"previous_commit"`
	DeployedCommit string `json:"deployed_commit"`
	Git            bool   `json:"git"`
}

type gitRunner struct {
	ctx context.Context
	dir string
	log *limitedBuffer
}

// run executes git with a non-interactive environment and logs the command and its output.
func (g gitRunner) run(args ...string) (string, error) {
	full := append([]string{"-c", "safe.directory=" + g.dir}, args...)
	cmd := exec.CommandContext(g.ctx, "git", full...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	fmt.Fprintf(g.log, "$ git %s\n%s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out)), err
}

func (g gitRunner) quiet(args ...string) (string, error) {
	full := append([]string{"-c", "safe.directory=" + g.dir}, args...)
	cmd := exec.CommandContext(g.ctx, "git", full...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func validBranchName(b string) bool {
	return reBranch.MatchString(b) && !strings.HasPrefix(b, "-") && !strings.Contains(b, "..") &&
		!strings.HasSuffix(b, ".lock") && !strings.HasSuffix(b, "/") && !strings.HasPrefix(b, "/")
}

// RunDeploy updates the git checkout next to the compose file (to a commit, a branch, or the upstream)
// and runs `docker compose up -d --build`. It refuses to touch a checkout with local edits.
func RunDeploy(ctx context.Context, composeTarget string, args map[string]string) (DeployResult, string, error) {
	var res DeployResult
	logs := &limitedBuffer{max: 256 * 1024}
	clean, err := security.ValidateComposePath(composeTarget)
	if err != nil {
		return res, "", err
	}
	commit := strings.ToLower(strings.TrimSpace(args["commit_sha"]))
	branch := strings.TrimSpace(args["branch"])
	if commit != "" && !reCommit.MatchString(commit) {
		return res, "", errors.New("invalid commit_sha")
	}
	if branch != "" && !validBranchName(branch) {
		return res, "", errors.New("invalid branch name")
	}
	if _, err := os.Stat(clean); err != nil {
		return res, "", fmt.Errorf("compose file not found on this VPS: %s", clean)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeoutFromArgs(args, 15*time.Minute))
	defer cancel()
	dir := filepath.Dir(clean)

	gitDir := ""
	if out, err := (gitRunner{cmdCtx, dir, logs}).quiet("rev-parse", "--show-toplevel"); err == nil && out != "" {
		gitDir = out
	}
	res.Git = gitDir != ""
	if !res.Git && commit != "" {
		return res, logs.String(), errors.New("the compose folder is not a git checkout, so a specific commit cannot be deployed")
	}

	if res.Git {
		g := gitRunner{cmdCtx, gitDir, logs}
		res.PreviousCommit, _ = g.quiet("rev-parse", "HEAD")
		if dirty, _ := g.quiet("status", "--porcelain", "--untracked-files=no"); dirty != "" {
			lines := strings.Split(dirty, "\n")
			return res, logs.String(), fmt.Errorf("%d file(s) were edited directly on the server (%s); commit them in your repository or run `git stash` in %s, then deploy again", len(lines), strings.Join(firstN(lines, 5), ", "), gitDir)
		}
		hasOrigin := false
		if remotes, _ := g.quiet("remote"); strings.Contains("\n"+remotes+"\n", "\norigin\n") {
			hasOrigin = true
			if _, err := g.run("fetch", "--prune", "--tags", "origin"); err != nil {
				return res, logs.String(), errors.New("git fetch failed: check that this VPS can reach the repository (deploy key or token)")
			}
		}
		switch {
		case commit != "":
			if _, err := g.quiet("cat-file", "-e", commit+"^{commit}"); err != nil {
				return res, logs.String(), fmt.Errorf("commit %s does not exist in the repository on this VPS", commit)
			}
			if _, err := g.run("checkout", "--detach", commit); err != nil {
				return res, logs.String(), errors.New("git checkout failed")
			}
		case branch != "":
			if cur, _ := g.quiet("rev-parse", "--abbrev-ref", "HEAD"); cur != branch {
				if _, err := g.run("checkout", branch); err != nil {
					return res, logs.String(), fmt.Errorf("git checkout %s failed", branch)
				}
			}
			if hasOrigin {
				if _, err := g.run("merge", "--ff-only", "origin/"+branch); err != nil {
					return res, logs.String(), fmt.Errorf("branch %s on the server has diverged from origin/%s; fast-forward is not possible", branch, branch)
				}
			}
		default:
			if hasOrigin {
				if _, err := g.run("pull", "--ff-only"); err != nil {
					return res, logs.String(), errors.New("git pull --ff-only failed (detached HEAD after a rollback? deploy a branch explicitly)")
				}
			}
		}
		res.DeployedCommit, _ = g.quiet("rev-parse", "HEAD")
	} else {
		fmt.Fprintf(logs, "[agent] %s is not a git checkout; deploying the files as they are\n", dir)
	}

	fmt.Fprintf(logs, "$ docker compose -f %s up -d --build\n", clean)
	dc := exec.CommandContext(cmdCtx, "docker", "compose", "-f", clean, "up", "-d", "--build")
	dc.Dir = dir
	dc.Stdout, dc.Stderr = logs, logs
	if err := dc.Run(); err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			err = errors.New("docker compose timed out")
		}
		// Put the code back where it was so the checkout matches the containers that are still running.
		if res.Git && res.PreviousCommit != "" && res.PreviousCommit != res.DeployedCommit {
			g := gitRunner{ctx, gitDir, logs}
			if _, rerr := g.run("checkout", "--detach", res.PreviousCommit); rerr == nil {
				fmt.Fprintf(logs, "[agent] docker compose failed; checkout restored to %s\n", res.PreviousCommit)
				res.DeployedCommit = res.PreviousCommit
			}
		}
		return res, logs.String(), fmt.Errorf("docker compose up failed: %w", err)
	}
	return res, logs.String(), nil
}

func firstN(s []string, n int) []string {
	out := make([]string, 0, n)
	for _, v := range s {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		out = append(out, v)
		if len(out) == n {
			break
		}
	}
	return out
}
