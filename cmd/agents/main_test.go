package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/vault"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

func TestCLIStartAndReadLogsFlow(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	data := filepath.Join(t.TempDir(), "data")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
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
	run("init", "--data-dir", data)
	rewriteTestConfig(t, filepath.Join(data, "config.yaml"), func(cfg *v1.Config) { cfg.Runner.Type = "shell" })
	projectOut := run("project", "register", "--data-dir", data, "--name", "p", "--resource-type", "git_repo", "--resource-uri", repo)
	projectID := outputID(t, projectOut, `project id:\s+(\S+)`)
	taskOut := run("task", "create", "--data-dir", data, "--project", projectID, "--title", "task")
	taskID := outputID(t, taskOut, `task id:\s+(\S+)`)
	sessionOut := run("session", "start", "--data-dir", data, "--task", taskID, "--", "/bin/echo", "cli-log")
	sessionID := outputID(t, sessionOut, `session id:\s+(\S+)`)
	logs := run("session", "logs", "--data-dir", data, "--id", sessionID, "--after", "-1")
	if !strings.Contains(logs, "offset=0 stream=stdout cli-log") {
		t.Fatalf("CLI log output=%q", logs)
	}
}

func TestCLIStartRedactsSecretLogsAndErrors(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-secret-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	data := filepath.Join(t.TempDir(), "data")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	runError := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err == nil {
			t.Fatalf("agents %v unexpectedly succeeded: %s", args, out)
		}
		return string(out)
	}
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
	run("init", "--data-dir", data)
	rewriteTestConfig(t, filepath.Join(data, "config.yaml"), func(cfg *v1.Config) { cfg.Runner.Type = "shell" })
	projectID := outputID(t, run("project", "register", "--data-dir", data, "--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)
	taskID := outputID(t, run("task", "create", "--data-dir", data, "--project", projectID, "--title", "task"), `task id:\s+(\S+)`)
	secret := []byte("cli-test-secret")
	v, err := vault.Open(data, filepath.Join(data, "key"))
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{ID: "token", Scope: "project:" + projectID}
	if err := v.Put(context.Background(), ref, secret); err != nil {
		t.Fatal(err)
	}
	sessionID := outputID(t, run("session", "start", "--data-dir", data, "--task", taskID, "--secret", "TOKEN="+projectID+":token", "--", "/bin/sh", "-c", "printf '%s\\n' \"$TOKEN\""), `session id:\s+(\S+)`)
	logs := run("session", "logs", "--data-dir", data, "--id", sessionID, "--after", "-1")
	if strings.Contains(logs, string(secret)) || !strings.Contains(logs, "[REDACTED]") {
		t.Fatalf("unsafe CLI log output: %q", logs)
	}
	errOutput := runError("session", "start", "--data-dir", data, "--task", taskID, "--base-ref", string(secret), "--secret", "TOKEN="+projectID+":token", "--", "/bin/echo", "safe")
	for _, variant := range domain.SecretVariants([][]byte{secret}) {
		if strings.Contains(errOutput, string(variant)) {
			t.Fatalf("unsafe CLI error output: %q", errOutput)
		}
	}
}

func TestCLIApprovalGatePreventsSpawnUntilApproved(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-approval-policy-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	data := filepath.Join(t.TempDir(), "data")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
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
	if out, err := exec.Command(bin, "init", "--data-dir", data).CombinedOutput(); err != nil {
		t.Fatalf("agents init: %v: %s", err, out)
	}
	configPath := filepath.Join(data, "config.yaml")
	rewriteTestConfig(t, configPath, func(cfg *v1.Config) {
		cfg.Runner.Type = "shell"
		cfg.Policy.ApprovalRequired = true
	})

	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	projectID := outputID(t, run("project", "register", "--data-dir", data, "--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)
	taskID := outputID(t, run("task", "create", "--data-dir", data, "--project", projectID, "--title", "task"), `task id:\s+(\S+)`)
	marker := filepath.Join(t.TempDir(), "session-executed")
	out := run("session", "start", "--data-dir", data, "--task", taskID, "--", "/bin/sh", "-c", "touch \"$1\"", "--", marker)
	sessionID := outputID(t, out, `session id:\s+(\S+)`)
	if !strings.Contains(out, "status:   waiting_approval") {
		t.Fatalf("protected session was not gated: %s", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("session command executed before approval: marker stat error=%v", err)
	}
	approvalID := outputID(t, run("approval", "list", "--data-dir", data, "--session", sessionID), `approval id:\s+(\S+)`)
	run("approval", "approve", "--data-dir", data, "--id", approvalID)
	run("session", "start", "--data-dir", data, "--id", sessionID)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("approved session did not execute: %v", err)
	}
}

func outputID(t *testing.T, out, pattern string) string {
	t.Helper()
	match := regexp.MustCompile(pattern).FindStringSubmatch(out)
	if len(match) != 2 {
		t.Fatalf("could not parse %q from %q", pattern, out)
	}
	return match[1]
}
