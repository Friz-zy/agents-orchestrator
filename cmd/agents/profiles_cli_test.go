package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

// TestCLIRunPerProfileRunners covers ADR-014 through the real binary with a
// real tmux available on the host:
//  1. the node default runner stays shell, yet an interactive tmux profile
//     launches asynchronously and prints attach instructions;
//  2. without --profile and with exactly one interactive profile present,
//     agents run auto-selects it (ROADMAP Fast Run step 7);
//  3. an explicit shell profile still runs synchronously in the same config;
//  4. the async session is cancellable from a second CLI invocation.
func TestCLIRunPerProfileRunners(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-profiles-test")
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

	runIn := func(dir string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TERM=xterm")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	runOK := func(dir string, args ...string) string {
		t.Helper()
		out, err := runIn(dir, args...)
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return out
	}

	runOK(repo, "init", "--data-dir", data)
	projectID := outputID(t, runOK(repo, "project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)

	configPath := filepath.Join(data, "config.yaml")
	rewriteTestConfig(t, configPath, func(cfg *v1.Config) {
		cfg.Run.DefaultProfile = ""
		cfg.Run.Profiles = map[string]v1.RunProfile{
			"sh-current": {Runner: "shell", Command: []string{"/bin/echo"}, Mode: "current_worktree"},
			"tmux-watch": {Runner: "tmux", Command: []string{"/bin/sh", "-c", "sleep 60"}, Interactive: true, Mode: "current_worktree"},
		}
		cfg.Runner.Type = "shell"
	})

	// Explicit shell profile while the node default is also shell: synchronous.
	out := runOK(repo, "run", "--data-dir", data, "--profile", "sh-current", "sync-arg")
	if !strings.Contains(out, "status:   succeeded") || !strings.Contains(out, "profile=sh-current") {
		t.Fatalf("shell profile output:\n%s", out)
	}

	// Auto-selection: no default_profile and exactly one interactive profile.
	outFile := filepath.Join(t.TempDir(), "tmux-run-out")
	f, err := os.Create(outFile)
	if err != nil {
		t.Fatal(err)
	}
	auto := exec.Command(bin, "run", "--data-dir", data, "watch things")
	auto.Dir = repo
	auto.Stdout = f
	auto.Stderr = f
	if err := auto.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = auto.Process.Kill(); _, _ = auto.Process.Wait() })

	var sessionID string
	var content string
	buf := make([]byte, 8192)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && sessionID == "" {
		n, _ := f.ReadAt(buf, 0)
		content = string(buf[:n])
		if m := regexp.MustCompile(`session id:\s+(\S+)`).FindStringSubmatch(content); m != nil {
			sessionID = m[1]
		}
		time.Sleep(150 * time.Millisecond)
	}
	if sessionID == "" {
		t.Fatalf("interactive auto-select did not report a session; output:\n%s", content)
	}
	if !strings.Contains(content, "profile=tmux-watch") || !strings.Contains(content, "Attach with:") {
		t.Fatalf("auto-selected run output wrong:\n%s", content)
	}

	getOut := runOK(repo, "session", "get", "--data-dir", data, "--id", sessionID)
	if !strings.Contains(getOut, "runner:   tmux") {
		t.Fatalf("session runner type wrong:\n%s", getOut)
	}

	cancelOut := runOK(repo, "session", "cancel", "--data-dir", data, "--id", sessionID)
	if !strings.Contains(strings.ToLower(cancelOut), "canceled") {
		t.Fatalf("cancel output:\n%s", cancelOut)
	}
	done := make(chan error, 1)
	go func() { done <- auto.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("async run did not exit after cancellation")
	}

	_ = projectID
}
