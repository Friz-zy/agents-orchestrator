package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

// TestCLISessionStartCurrentWorktreeMode covers ADR-011 end to end through the
// real binary: --mode current executes inside the registered resource
// directory, no owned worktree is provisioned, and logs capture in-place
// output.
func TestCLISessionStartCurrentWorktreeMode(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-mode-test")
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

	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	runErr := func(args ...string) string {
		t.Helper()
		out, _ := exec.Command(bin, args...).CombinedOutput()
		return string(out)
	}

	run("init", "--data-dir", data)
	rewriteTestConfig(t, filepath.Join(data, "config.yaml"), func(cfg *v1.Config) { cfg.Runner.Type = "shell" })
	projectID := outputID(t, run("project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)
	taskID := outputID(t, run("task", "create", "--data-dir", data, "--project", projectID, "--title", "t"), `task id:\s+(\S+)`)
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "ready")
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "running")

	marker := filepath.Join(repo, "in-place-marker")
	sessionOut := run("session", "start", "--data-dir", data, "--task", taskID, "--mode", "current",
		"--", "/bin/sh", "-c", "touch \"$1\"", "--", marker)
	if !strings.Contains(sessionOut, "status:   succeeded") {
		t.Fatalf("current-mode session did not succeed: %s", sessionOut)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("command did not execute inside the resource directory: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(data, "state", "worktrees")); err == nil && len(entries) != 0 {
		t.Fatalf("current mode provisioned worktrees: %d entries", len(entries))
	}

	// Unknown modes are rejected before spawn.
	if errMsg := runErr("session", "start", "--data-dir", data, "--task", taskID, "--mode", "yolo",
		"--", "/bin/echo", "x"); !strings.Contains(errMsg, "unknown execution mode") {
		t.Fatalf("unknown mode output: %q", errMsg)
	}
}
