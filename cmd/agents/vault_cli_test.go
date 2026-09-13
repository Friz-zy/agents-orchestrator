package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	configv1 "github.com/rzv/agents-orchestrator/internal/config/v1"
)

// TestCLIVaultCommandsEndToEnd covers PRD P1-1 through the real binary:
// put/list/rotate via stdin, no plaintext in any CLI output, 0600 vault file
// permissions, audited management events, and session redaction of a secret
// provisioned through the CLI.
func TestCLIVaultCommandsEndToEnd(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-vault-test")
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
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run := func(args ...string) string { return runStdin("", args...) }
	runErr := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Stdin = strings.NewReader(stdin)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	const (
		v1 = "vault-cli-secret-one"
		v2 = "vault-cli-secret-two-rotated"
	)

	run("init", "--data-dir", data)
	rewriteTestConfig(t, filepath.Join(data, "config.yaml"), func(cfg *configv1.Config) { cfg.Runner.Type = "shell" })
	projectID := outputID(t, run("project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", repo), `project id:\s+(\S+)`)

	putOut := runStdin(v1+"\n", "vault", "put", "--data-dir", data, "--project", projectID, "--id", "api-key")
	if strings.Contains(putOut, v1) {
		t.Fatalf("put output leaks plaintext: %q", putOut)
	}
	listOut := run("vault", "list", "--data-dir", data, "--project", projectID)
	if !strings.Contains(listOut, "id=api-key") || strings.Contains(listOut, v1) {
		t.Fatalf("list output wrong: %q", listOut)
	}

	// Vault file must stay 0600.
	entries, err := os.ReadDir(filepath.Join(data, "state"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("vault file %s has perms %o, want 600", e.Name(), perm)
		}
	}

	// Rotation requires an existing reference.
	if rotErr := runErr(v2, "vault", "rotate", "--data-dir", data, "--project", projectID, "--id", "nope"); !strings.Contains(rotErr, "unknown secret reference") || strings.Contains(rotErr, v2) {
		t.Fatalf("rotate unknown ref output: %q", rotErr)
	}
	rotOut := runStdin(v2, "vault", "rotate", "--data-dir", data, "--project", projectID, "--id", "api-key")
	if strings.Contains(rotOut, v1) || strings.Contains(rotOut, v2) {
		t.Fatalf("rotate output leaks plaintext: %q", rotOut)
	}

	// Audit trail records management actions without plaintext.
	audit := run("audit", "read", "--data-dir", data, "--project", projectID)
	for _, want := range []string{"action=secret.stored", "action=secret.rotated"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit missing %q:\n%s", want, audit)
		}
	}
	if strings.Contains(audit, v1) || strings.Contains(audit, v2) {
		t.Fatal("audit trail leaks secret plaintext")
	}

	// A session started with the rotated secret resolves the NEW value and the
	// stored logs stay redacted.
	taskID := outputID(t, run("task", "create", "--data-dir", data, "--project", projectID, "--title", "t"), `task id:\s+(\S+)`)
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "ready")
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "running")
	sessionID := outputID(t, run("session", "start", "--data-dir", data, "--task", taskID,
		"--secret", "TOKEN="+projectID+":api-key",
		"--", "/bin/sh", "-c", "printf '%s\\n' \"$TOKEN\""), `session id:\s+(\S+)`)
	logs := run("session", "logs", "--data-dir", data, "--id", sessionID)
	if strings.Contains(logs, v1) || strings.Contains(logs, v2) || !strings.Contains(logs, "[REDACTED]") {
		t.Fatalf("unsafe session logs after CLI-managed rotation: %q", logs)
	}
}
