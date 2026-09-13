package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

// TestCLIRunEndToEnd covers plans/006 Фаза 5 through the real binary:
// discovery from the working directory, profile resolution, auto task
// creation, and current-worktree execution via the standard StartSession
// policy/snapshot/audit path.
func TestCLIRunEndToEnd(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-run-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	data := filepath.Join(t.TempDir(), "data")
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "test@example.invalid")
	git("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "README")
	git("commit", "-m", "initial")

	runIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v (dir=%s): %v: %s", args, dir, err, out)
		}
		return string(out)
	}

	runIn(repo, "init", "--data-dir", data)
	runIn(repo, "project", "register", "--data-dir", data,
		"--name", "run-e2e", "--resource-type", "git_repo", "--resource-uri", repo)

	configPath := filepath.Join(data, "config.yaml")
	rewriteTestConfig(t, configPath, func(cfg *v1.Config) {
		cfg.Run.DefaultProfile = "sh-current"
		cfg.Run.Profiles = map[string]v1.RunProfile{
			"sh-current": {
				Runner:   "shell",
				Command:  []string{"/bin/sh", "-c"},
				Mode:     "current_worktree",
				Provider: "anthropic",
				Model:    "claude-sonnet-4",
			},
		}
		cfg.Runner.Type = "shell"
	})

	out := runIn(repo, "run", "--data-dir", data, "touch marker-run")
	for _, want := range []string{"kind=discovered", "status:   succeeded",
		"provider=anthropic", "model=claude-sonnet-4"} {
		if !strings.Contains(out, want) {
			t.Fatalf("run output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "marker-run")); err != nil {
		t.Fatalf("request did not execute inside the discovered repository: %v", err)
	}
	if !strings.Contains(out, "Status:   running") && !strings.Contains(out, "status:   succeeded") {
		t.Fatalf("task/session state not surfaced:\n%s", out)
	}

	projectID := outputID(t, out, `project=(\S+)`)
	audit := runIn(repo, "audit", "read", "--data-dir", data, "--project", projectID)
	for _, want := range []string{"action=run.resolved", "action=task.created", "action=session.completed",
		"provider=anthropic", "model=claude-sonnet-4"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit missing %q:\n%s", want, audit)
		}
	}

	// Unknown profile names fail closed.
	noProfile := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = repo
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	if msg := noProfile("run", "--data-dir", data, "--profile", "ghost", "echo"); !strings.Contains(msg, "not defined") {
		t.Fatalf("unknown profile output: %q", msg)
	}
}
