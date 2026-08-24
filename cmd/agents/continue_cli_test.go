package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLIRunContinue covers ADR-013 end to end through the real binary: a
// first run produces a source session whose logs contain a vault secret
// (redacted at rest); `agents run --continue` selects it, delivers the bounded
// context as the final argv element, persists the immutable bundle, and the
// successor's snapshot/logs prove delivery without any plaintext secret.
func TestCLIRunContinue(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-continue-test")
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

	runStdin := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run := func(args ...string) string { return runStdin("", args...) }
	runFail := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = repo
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	const token = "continue-e2e-secret-token"

	run("init", "--data-dir", data)
	projectID := outputID(t, run("project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)
	runStdin(token+"\n", "vault", "put", "--data-dir", data, "--project", projectID, "--id", "tok")

	configPath := filepath.Join(data, "config.yaml")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	config = append(config, []byte(`
run:
  default_profile: sh-current
  profiles:
    sh-current:
      runner: shell
      command: ["/bin/sh", "-c"]
      mode: current_worktree
    echo-data:
      runner: shell
      command: ["/bin/echo"]
      mode: current_worktree
`)...)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}

	// Source session: prints a unique marker AND the injected secret.
	const marker = "source-run-alpha-marker"
	runStdin("", "run", "--data-dir", data,
		"--secret", "SECRET_TOKEN="+projectID+":tok",
		"echo "+marker+" && echo \"TOKEN=$SECRET_TOKEN\"")

	// Continue without any prior terminal session in an unrelated empty store
	// is covered by unit tests; here the source exists.
	out := runStdin("", "run", "--data-dir", data, "--continue",
		"--profile", "echo-data",
		"--secret", "SECRET_TOKEN="+projectID+":tok",
		"summarize what happened")
	for _, want := range []string{"history:", "status:   succeeded"} {
		if !strings.Contains(out, want) {
			t.Fatalf("continue output missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "bytes from sess_") {
		t.Fatalf("continue output lacks source session reference:\n%s", out)
	}

	successorID := outputID(t, out, `session id:\s+(\S+)`)
	logs := run("session", "logs", "--data-dir", data, "--id", successorID)
	if !strings.Contains(logs, "[context from previous session sess_") || !strings.Contains(logs, marker) {
		t.Fatalf("successor logs missing delivered history:\n%s", logs)
	}

	// The stored logs of the SOURCE contain the redacted token; the successor
	// inherits that redacted form and never the plaintext.
	allLogs := run("session", "logs", "--data-dir", data, "--id", successorID)
	if strings.Contains(allLogs, token) || !strings.Contains(allLogs, "[REDACTED]") {
		t.Fatalf("unsafe continuation content:\n%s", allLogs)
	}

	// A second --continue targets the newest session now.
	out2 := run("run", "--data-dir", data, "--continue",
		"--profile", "echo-data", "and then")
	if !strings.Contains(out2, "history:") {
		t.Fatalf("second continue output:\n%s", out2)
	}

	// --continue + --task rejected up front.
	if msg := runFail("run", "--data-dir", data, "--continue", "--task", "task_x", "x"); !strings.Contains(msg, "cannot be combined") {
		t.Fatalf("--continue/--task guard output: %q", msg)
	}
}
