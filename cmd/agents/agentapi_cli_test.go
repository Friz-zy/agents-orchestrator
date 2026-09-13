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

// writeFakeAgentAPI creates a fake `agentapi` binary: it echoes its argv and a
// vault-injected secret (proving redaction), then either exits immediately
// ("quick-exit" marker inside the agent argv) or sleeps to exercise cancel.
func writeFakeAgentAPI(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "agentapi")
	script := "#!/usr/bin/env sh\n" +
		"echo \"fake-agentapi argv: $*\"\n" +
		"echo \"TOKEN=$SECRET_TOKEN\"\n" +
		"for a in \"$@\"; do\n" +
		"  [ \"$a\" = \"quick-exit\" ] && exit 0\n" +
		"done\n" +
		"sleep 60\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

const agentProfileYAML = `
run:
  default_profile: agent-quick
  profiles:
    agent-quick:
      runner: shell
      command: ["__SCRIPT__", "quick-exit"]
      mode: current_worktree
      agent_type: custom
      agentapi_path: __SCRIPT__
      agentapi_version: v0.0.0-test
    agent-slow:
      runner: shell
      command: ["__SCRIPT__", "slow-run"]
      mode: current_worktree
      agent_type: custom
      agentapi_path: __SCRIPT__
      agentapi_version: v0.0.0-test
`

// TestCLIRunAgentAPIProfile covers ADR-012 end to end with a fake agentapi
// binary (no real AI CLI): composition through StartSession, secret
// redaction of agent output, loopback port hint, and process-group
// cancellation of the composed command.
func TestCLIRunAgentAPIProfile(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-agentapi-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	data := filepath.Join(t.TempDir(), "data")
	fakeBinDir := t.TempDir()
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

	const token = "agentapi-e2e-secret-token"

	run("init", "--data-dir", data)
	projectID := outputID(t, run("project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)
	runStdin(token+"\n", "vault", "put", "--data-dir", data, "--project", projectID, "--id", "tok")

	script := writeFakeAgentAPI(t, fakeBinDir)
	yamlConfig := strings.NewReplacer("__SCRIPT__", script).Replace(agentProfileYAML)
	configPath := filepath.Join(data, "config.yaml")
	profileCfg, err := v1.DecodeYAMLStrict([]byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: shell\n  timeout: 1h\n" + yamlConfig))
	if err != nil {
		t.Fatal(err)
	}
	updatedConfig, err := v1.MarshalYAML(profileCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, updatedConfig, 0o600); err != nil {
		t.Fatal(err)
	}

	// Success path: composed argv runs in place, port hint is printed, and the
	// injected secret never survives into durable logs.
	out := runStdin("", "run", "--data-dir", data,
		"--secret", "SECRET_TOKEN="+projectID+":tok",
		"hello-from-fake-agent")
	for _, want := range []string{"kind=discovered", "status:   succeeded"} {
		if !strings.Contains(out, want) {
			t.Fatalf("run output missing %q:\n%s", want, out)
		}
	}
	if !regexp.MustCompile(`http://127\.0\.0\.1:\d+`).MatchString(out) {
		t.Fatalf("no loopback port hint in output:\n%s", out)
	}

	sessionID := outputID(t, out, `session id:\s+(\S+)`)
	logs := run("session", "logs", "--data-dir", data, "--id", sessionID)
	logFields := strings.Fields(regexp.MustCompile(`(?:\r?\n)?offset=\d+ stream=\S+ `).ReplaceAllString(logs, ""))
	wantArgv := []string{"fake-agentapi", "argv:", "--type", "custom", "--", script, "quick-exit", "hello-from-fake-agent"}
	wantIndex := 0
	for _, field := range logFields {
		if field == wantArgv[wantIndex] {
			wantIndex++
			if wantIndex == len(wantArgv) {
				break
			}
		}
	}
	if wantIndex != len(wantArgv) {
		t.Fatalf("logs missing composed argv echo:\n%s", logs)
	}
	if strings.Contains(logs, token) || !strings.Contains(logs, "[REDACTED]") {
		t.Fatalf("unsafe logs for agent output:\n%s", logs)
	}

	audit := run("audit", "read", "--data-dir", data, "--project", projectID)
	if !strings.Contains(audit, "action=run.resolved") || !strings.Contains(audit, "session.completed") {
		t.Fatalf("audit incomplete:\n%s", audit)
	}

	// Cancel path: the slow profile keeps the composed process group alive.
	// `agents run` blocks until the session finishes, so the session id is
	// taken from the audit trail (session.running event) and cancelled from a
	// second CLI invocation.
	slow := exec.Command(bin, "run", "--data-dir", data, "--profile", "agent-slow",
		"--secret", "SECRET_TOKEN="+projectID+":tok",
		"wake-me-never")
	slow.Dir = repo
	slow.Stdout = nil
	slow.Stderr = nil
	if err := slow.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slow.Process.Kill(); _, _ = slow.Process.Wait() })

	var slowSessionID string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && slowSessionID == "" {
		events := run("audit", "read", "--data-dir", data, "--project", projectID)
		for _, m := range regexp.MustCompile(`session=(sess_[0-9a-f]+)`).FindAllStringSubmatch(events, -1) {
			if m[1] != sessionID {
				slowSessionID = m[1]
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	if slowSessionID == "" {
		t.Fatal("slow run never reached a running session")
	}
	cancelOut := run("session", "cancel", "--data-dir", data, "--id", slowSessionID)
	if !strings.Contains(strings.ToLower(cancelOut), "canceled") {
		t.Fatalf("cancel output:\n%s", cancelOut)
	}
	done := make(chan error, 1)
	go func() { done <- slow.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("slow run did not exit after cancellation")
	}
	auditAfter := run("audit", "read", "--data-dir", data, "--project", projectID)
	if !strings.Contains(auditAfter, "session.canceled") {
		t.Fatalf("cancellation not recorded in audit:\n%s", auditAfter)
	}
}
