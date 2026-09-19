package integration

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

// TestSmokePrimaryFlowEndToEnd executes the documented README primary flow
// against the built release binary in a hermetic environment (plan 005 §9:
// "the documentation's primary flow is executed in CI against the released
// binary"): init -> config validate -> project register -> task create ->
// transitions -> session start (echo) -> session logs -> audit read ->
// serve health/readiness with an explicit --data-dir.
func TestSmokePrimaryFlowEndToEnd(t *testing.T) {
	repoRoot := findRepoRoot(t)
	bin := filepath.Join(t.TempDir(), "agents-smoke")
	build := exec.Command("go", "build", "-o", bin, "./cmd/agents")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build binary: %v: %s", err, out)
	}

	home := t.TempDir()
	data := filepath.Join(t.TempDir(), "data")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "ORCHESTRATOR_DATA_DIR=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}

	repo := disposableRepo(t)

	run("init", "--data-dir", data)
	// The primary flow intentionally uses the host shell runner so it remains
	// hermetic on CI nodes without a container engine; generated defaults still
	// select Docker for fresh agent runs.
	rawConfig, err := os.ReadFile(filepath.Join(data, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := v1.DecodeYAMLStrict(rawConfig)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runner.Type = "shell"
	rawConfig, err = v1.MarshalYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "config.yaml"), rawConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	run("config", "validate", "--data-dir", data)

	projectID := extractID(t, run("project", "register", "--data-dir", data,
		"--name", "smoke", "--resource-type", "git_repo", "--resource-uri", repo),
		`project id:\s+(\S+)`)
	taskID := extractID(t, run("task", "create", "--data-dir", data,
		"--project", projectID, "--title", "smoke task"), `task id:\s+(\S+)`)
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "ready")
	run("task", "transition", "--data-dir", data, "--id", taskID, "--status", "running")

	sessionOut := run("session", "start", "--data-dir", data, "--task", taskID,
		"--", "/bin/echo", "smoke-primary-flow")
	sessionID := extractID(t, sessionOut, `session id:\s+(\S+)`)
	if !strings.Contains(sessionOut, "status:   succeeded") {
		t.Fatalf("session did not succeed: %s", sessionOut)
	}

	logs := run("session", "logs", "--data-dir", data, "--id", sessionID)
	if !strings.Contains(logs, "stream=stdout smoke-primary-flow") {
		t.Fatalf("session logs missing command output: %q", logs)
	}

	audit := run("audit", "read", "--data-dir", data, "--project", projectID)
	for _, want := range []string{"action=project.registered", "action=task.created", "action=session.completed"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit trail missing %q in:\n%s", want, audit)
		}
	}

	addr := freeLocalAddr(t)
	server := exec.Command(bin, "serve", "--addr", addr, "--data-dir", data)
	server.Env = append(os.Environ(), "HOME="+home, "ORCHESTRATOR_DATA_DIR=")
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _, _ = server.Process.Wait() })
	waitForReady(t, "http://"+addr)
}

// findRepoRoot returns the module root so the test can build ./cmd/agents
// regardless of the working directory go test was invoked from.
func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above test directory")
		}
		dir = parent
	}
}

func extractID(t *testing.T, out, pattern string) string {
	t.Helper()
	match := regexp.MustCompile(pattern).FindStringSubmatch(out)
	if len(match) != 2 {
		t.Fatalf("could not parse %q from %q", pattern, out)
	}
	return match[1]
}

func freeLocalAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// waitForReady polls health and readiness until both report ready.
func waitForReady(t *testing.T, base string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		healthErr := probeOK(client, base+"/api/v1/health", `"status":"ok"`)
		readyErr := probeOK(client, base+"/api/v1/readiness", `"status":"ready"`)
		if healthErr == nil && readyErr == nil {
			return
		}
		lastErr = firstNonNil(healthErr, readyErr)
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("service not ready: %v", lastErr)
}

func probeOK(client *http.Client, url, wantSubstr string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), wantSubstr) {
		return &probeError{url: url, status: resp.StatusCode, body: string(body)}
	}
	return nil
}

type probeError struct {
	url    string
	status int
	body   string
}

func (e *probeError) Error() string {
	return e.url + ": status=" + strconv.Itoa(e.status) + " body=" + e.body
}

func firstNonNil(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
