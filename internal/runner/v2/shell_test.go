package v2_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

func TestShellRunnerType(t *testing.T) {
	runner := v2.NewShellRunner()
	if runner.Type() != v2.RunnerTypeShell {
		t.Errorf("Type() = %q, want %q", runner.Type(), v2.RunnerTypeShell)
	}
}

func TestShellRunnerCapabilities(t *testing.T) {
	runner := v2.NewShellRunner()
	caps := runner.Capabilities()

	if !caps.SupportsResultFile {
		t.Error("shell runner should support result file")
	}
	if !caps.SupportsSecretsEnv {
		t.Error("shell runner should support secrets env")
	}
	if caps.SupportsTTY {
		t.Error("shell runner should NOT support TTY")
	}
	if caps.SupportsWorktree {
		t.Error("shell runner should NOT support worktree by default")
	}
}

func TestShellRunnerStartWithNilRequest(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error for nil request, got nil")
	}
}

func TestShellRunnerStartWithEmptyCommand(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test",
	})
	if err == nil {
		t.Fatal("expected error for empty command, got nil")
	}
}

func TestShellRunnerStartSimpleCommand(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-shell",
		Command:   []string{"echo", "hello"},
		LogPath:   "/tmp/test.log",
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-shell")

	if session == nil {
		t.Fatal("Start() returned nil session")
	}
	if session.ID == "" {
		t.Error("session ID should not be empty")
	}
	if session.RunnerType != v2.RunnerTypeShell {
		t.Errorf("RunnerType = %q, want shell", session.RunnerType)
	}
}

func TestShellRunnerStartCommandNotFound(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-fail",
		Command:   []string{"this-command-does-not-exist-abc123xyz"},
	})
	if err == nil {
		t.Fatal("expected error for command not found, got nil")
	}
}

func TestShellRunnerStatusEmptyID(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Status(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty session ID, got nil")
	}
}

func TestShellRunnerStatusNotFound(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Status(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for missing session, got nil")
	}
}

func TestShellRunnerStatusAfterStart(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-status",
		Command:   []string{"sleep", "1"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-status", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-status")

	status, err := runner.Status(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status == nil {
		t.Fatal("Status() returned nil status")
	}

	validPhases := map[string]bool{"pending": true, "running": true, "completed": true, "failed": true}
	if !validPhases[status.Phase] {
		t.Errorf("unexpected phase: %q", status.Phase)
	}
}

func TestShellRunnerCancel(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-cancel",
		Command:   []string{"sleep", "10"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-cancel")

	err = runner.Cancel(context.Background(), "test-cancel", "SIGKILL")
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	time.Sleep(100 * time.Millisecond)

	status, err := runner.Status(context.Background(), "test-cancel")
	if err != nil {
		t.Fatalf("Status() after cancel error = %v", err)
	}

	if status.Phase == "running" {
		if status.Activity == "process_started" {
			t.Log("process may still be running briefly after cancel")
		}
	}
}

func TestShellRunnerCancelEmptyID(t *testing.T) {
	runner := v2.NewShellRunner()
	err := runner.Cancel(context.Background(), "", "SIGTERM")
	if err == nil {
		t.Fatal("expected error for empty session ID, got nil")
	}
}

func TestShellRunnerCancelNotFound(t *testing.T) {
	runner := v2.NewShellRunner()
	err := runner.Cancel(context.Background(), "nonexistent", "SIGTERM")
	if err == nil {
		t.Fatal("expected error for missing session, got nil")
	}
}

func TestShellRunnerAttachNotSupported(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Attach(context.Background(), "any")
	if err == nil {
		t.Fatal("expected ErrTTYNotSupported, got nil")
	}
	if !errors.Is(err, v2.ErrTTYNotSupported) {
		t.Errorf("error = %v, want ErrTTYNotSupported", err)
	}
}

func TestShellRunnerCleanup(t *testing.T) {
	runner := v2.NewShellRunner()
	_, _ = runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-cleanup",
		Command:   []string{"echo", "test"},
	})
	defer runner.Cancel(context.Background(), "test-cleanup", "SIGKILL")

	err := runner.Cleanup(context.Background(), "test-cleanup")
	if err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	_, err = runner.Status(context.Background(), "test-cleanup")
	if err == nil {
		t.Error("Status should fail after cleanup")
	}
}

func TestShellRunnerCleanupEmptyID(t *testing.T) {
	runner := v2.NewShellRunner()
	err := runner.Cleanup(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty session ID, got nil")
	}
}

func TestShellRunnerStartWithEnv(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-env",
		Command:   []string{"sh", "-c", "echo $MY_VAR"},
		Env:       map[string]string{"MY_VAR": "hello-test"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-env", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-env")

	if session.PID <= 0 {
		t.Error("PID should be > 0 for a running shell session")
	}
}

func TestShellRunnerDoubleCleanup(t *testing.T) {
	runner := v2.NewShellRunner()
	_, _ = runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-dcl",
		Command:   []string{"echo", "test"},
	})
	defer runner.Cancel(context.Background(), "test-dcl", "SIGKILL")

	_ = runner.Cleanup(context.Background(), "test-dcl")
	err := runner.Cleanup(context.Background(), "test-dcl")
	if err == nil {
		t.Log("double cleanup should not panic")
	}
}

func TestShellRunnerAutoGenerateSessionID(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		Command: []string{"echo", "test"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), session.ID, "SIGKILL")
	defer runner.Cleanup(context.Background(), session.ID)

	if session.ID == "" {
		t.Error("session ID should be auto-generated")
	}
}

func TestShellRunnerStartShortCommand(t *testing.T) {
	if _, err := exec.LookPath("true"); err != nil {
		t.Skip("'true' command not found")
	}

	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-short",
		Command:   []string{"true"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-short")

	time.Sleep(500 * time.Millisecond)

	status, err := runner.Status(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status == nil {
		t.Fatal("Status() returned nil")
	}

	validPhases := map[string]bool{"completed": true, "failed": true, "running": true}
	if !validPhases[status.Phase] {
		t.Errorf("Phase after short command = %q", status.Phase)
	}
}

func TestShellRunnerLogs(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-logs",
		Command:   []string{"echo", "log-test"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-logs", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-logs")

	reader, err := runner.Logs(context.Background(), "test-logs", false)
	if err != nil {
		t.Logf("Logs() returned error (expected in stub): %v", err)
	}
	if reader != nil {
		reader.Close()
	}
}

func TestShellRunnerLogsEmptyID(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Logs(context.Background(), "", false)
	if err == nil {
		t.Fatal("expected error for empty session ID, got nil")
	}
}

func TestShellRunnerLogsNotFound(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Logs(context.Background(), "nonexistent", false)
	if err == nil {
		t.Fatal("expected error for missing session, got nil")
	}
}

func TestShellRunnerInjectsAgentsResultPathEnv(t *testing.T) {
	resultDir := t.TempDir()
	resultPath := filepath.Join(resultDir, "result.json")
	envFile := filepath.Join(t.TempDir(), "env.out")

	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-env-result-path",
		Command:   []string{"sh", "-c", "printenv AGENTS_RESULT_PATH > '" + envFile + "'"},
		ResultPath: resultPath,
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-env-result-path")

	time.Sleep(500 * time.Millisecond)

	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("failed to read env file: %v", err)
	}
	got := strings.TrimSpace(string(data))
	if got != resultPath {
		t.Errorf("AGENTS_RESULT_PATH = %q, want %q", got, resultPath)
	}
}

func TestShellRunnerInjectsAgentsResultPathDefault(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), "env.out")

	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-env-result-default",
		Command:   []string{"sh", "-c", "printenv AGENTS_RESULT_PATH > '" + envFile + "'"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-env-result-default")

	time.Sleep(500 * time.Millisecond)

	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("failed to read env file: %v", err)
	}
	got := strings.TrimSpace(string(data))
	if got == "" {
		t.Fatal("AGENTS_RESULT_PATH was not injected when ResultPath was unset")
	}
	if !filepath.IsAbs(got) {
		t.Errorf("AGENTS_RESULT_PATH should be an absolute runner-owned path, got %q", got)
	}
	// It should live under the session tmp dir (state dir), outside the worktree.
	tmpDir := filepath.Dir(session.LogPath)
	if !strings.HasPrefix(got, tmpDir) {
		t.Errorf("AGENTS_RESULT_PATH = %q, expected under %q", got, tmpDir)
	}
}

func TestShellRunnerResultFileJSON(t *testing.T) {
	resultDir := t.TempDir()
	resultPath := filepath.Join(resultDir, "result.json")

	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-result",
		Command:   []string{"echo", "hello"},
		ResultPath: resultPath,
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-result", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-result")

	time.Sleep(500 * time.Millisecond)

	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("failed to read result file: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("result file is not valid JSON: %v\ncontent: %s", err, string(data))
	}

	if v, ok := result["schema_version"]; !ok || v != float64(1) {
		t.Errorf("schema_version = %v, want 1", v)
	}
	if v, ok := result["session_id"]; !ok || v != "test-result" {
		t.Errorf("session_id = %v, want test-result", v)
	}
	if v, ok := result["status"]; !ok {
		t.Error("missing status field")
	} else {
		validStatuses := map[string]bool{"success": true, "failure": true, "canceled": true, "timed_out": true}
		if !validStatuses[v.(string)] {
			t.Errorf("status = %q, want a valid status", v)
		}
	}
	if _, ok := result["outputs"]; !ok {
		t.Error("missing outputs field")
	}
	if _, ok := result["artifacts"]; !ok {
		t.Error("missing artifacts field")
	}
}

func TestShellRunnerStreamLogFormat(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-stream",
		Command:   []string{"sh", "-c", "echo hello_stdout; echo hello_stderr >&2"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-stream")

	time.Sleep(500 * time.Millisecond)

	reader, err := runner.Logs(context.Background(), session.ID, false)
	if err != nil {
		t.Fatalf("Logs() error = %v", err)
	}
	defer reader.Close()

	buf := make([]byte, 4096)
	n, _ := reader.Read(buf)
	content := string(buf[:n])

	lines := strings.Split(strings.TrimSpace(content), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 4)
		if len(parts) < 4 {
			t.Errorf("stream record does not have expected format: %q", line)
			continue
		}
		streamType := parts[0]
		if streamType != "o" && streamType != "e" {
			t.Errorf("expected stream type 'o' or 'e', got %q", streamType)
		}
	}

	hasStdout := strings.Contains(content, "|hello_stdout")
	hasStderr := strings.Contains(content, "|hello_stderr")
	if !hasStdout {
		t.Error("expected stdout content in stream log")
	}
	if !hasStderr {
		t.Error("expected stderr content in stream log")
	}
}

func TestShellRunnerHeartbeatFile(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-hb",
		Command:   []string{"sleep", "10"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-hb", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-hb")

	time.Sleep(6 * time.Second)

	status, _ := runner.Status(context.Background(), "test-hb")
	if status == nil || status.Phase != "running" {
		t.Fatalf("session should still be running, got phase: %v", status)
	}
}

func TestShellRunnerCancelProcessGroup(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-pgrp",
		Command:   []string{"sh", "-c", "sleep 30 & sleep 30"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-pgrp")

	time.Sleep(200 * time.Millisecond)

	err = runner.Cancel(context.Background(), "test-pgrp", "SIGTERM")
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	time.Sleep(200 * time.Millisecond)

	status, err := runner.Status(context.Background(), "test-pgrp")
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Phase == "running" {
		t.Error("expected session to not be running after cancel")
	}
}

func TestShellRunnerCanceledStatus(t *testing.T) {
	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-canceled-status",
		Command:   []string{"sleep", "30"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-canceled-status")

	time.Sleep(100 * time.Millisecond)

	err = runner.Cancel(context.Background(), "test-canceled-status", "SIGKILL")
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	time.Sleep(200 * time.Millisecond)

	status, err := runner.Status(context.Background(), "test-canceled-status")
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Phase != "canceled" {
		t.Errorf("expected phase=canceled, got %q", status.Phase)
	}
}

func TestShellRunnerStdoutStderrStreamTags(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-stream-tags",
		Command:   []string{"sh", "-c", "echo stdout_line; echo stderr_line >&2"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-stream-tags", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-stream-tags")

	time.Sleep(500 * time.Millisecond)

	reader, err := runner.Logs(context.Background(), session.ID, false)
	if err != nil {
		t.Fatalf("Logs() error = %v", err)
	}
	defer reader.Close()

	buf := make([]byte, 8192)
	n, _ := reader.Read(buf)
	content := string(buf[:n])

	lines := strings.Split(strings.TrimSpace(content), "\n")
	var hasStdoutTag, hasStderrTag bool
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 4)
		if len(parts) < 4 {
			t.Errorf("line does not have stream|seq|ts|content format: %q", line)
			continue
		}
		streamType := parts[0]
		seqStr := parts[1]
		tsStr := parts[2]
		payload := parts[3]

		if streamType != "o" && streamType != "e" {
			t.Errorf("expected stream type 'o' or 'e', got %q", streamType)
		}
		if _, err := strconv.ParseUint(seqStr, 10, 64); err != nil {
			t.Errorf("sequence number %q is not a valid uint: %v", seqStr, err)
		}
		if _, err := time.Parse(time.RFC3339Nano, tsStr); err != nil {
			t.Errorf("timestamp %q is not valid RFC3339Nano: %v", tsStr, err)
		}

		if streamType == "o" && strings.Contains(payload, "stdout_line") {
			hasStdoutTag = true
		}
		if streamType == "e" && strings.Contains(payload, "stderr_line") {
			hasStderrTag = true
		}
	}

	if !hasStdoutTag {
		t.Error("expected at least one line with 'o' stream tag containing stdout_line")
	}
	if !hasStderrTag {
		t.Error("expected at least one line with 'e' stream tag containing stderr_line")
	}
}

func TestShellRunnerResultFileADR004Compliant(t *testing.T) {
	resultDir := t.TempDir()
	resultPath := filepath.Join(resultDir, "result.json")

	runner := v2.NewShellRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-adr004",
		StepID:    "step-42",
		Command:   []string{"echo", "adr004_test"},
		ResultPath: resultPath,
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-adr004", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-adr004")

	time.Sleep(1 * time.Second)

	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("failed to read result file: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("result file is not valid JSON: %v\ncontent: %s", err, string(data))
	}

	if v, ok := result["schema_version"]; !ok {
		t.Error("missing schema_version field")
	} else if v != float64(1) {
		t.Errorf("schema_version = %v, want 1", v)
	}

	if v, ok := result["session_id"]; !ok {
		t.Error("missing session_id field")
	} else if v != "test-adr004" {
		t.Errorf("session_id = %v, want test-adr004", v)
	}

	if v, ok := result["task_id"]; !ok {
		t.Error("missing task_id field")
	} else if v != "step-42" {
		t.Errorf("task_id = %v, want step-42", v)
	}

	if v, ok := result["status"]; !ok {
		t.Error("missing status field")
	} else if v != "success" {
		t.Errorf("status = %v, want success", v)
	}

	if _, ok := result["summary"]; !ok {
		t.Error("missing summary field")
	}

	if _, ok := result["outputs"]; !ok {
		t.Error("missing outputs field")
	}

	if _, ok := result["artifacts"]; !ok {
		t.Error("missing artifacts field")
	}
}

func TestShellRunnerCancelProcessGroupTermination(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-pgrp-kill",
		Command:   []string{"sh", "-c", "sleep 100 & sleep 100"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-pgrp-kill")

	pid := session.PID
	if pid <= 0 {
		t.Fatalf("expected positive PID, got %d", pid)
	}

	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("process %d should be running before cancel: %v", pid, err)
	}

	time.Sleep(200 * time.Millisecond)

	err = runner.Cancel(context.Background(), "test-pgrp-kill", "SIGKILL")
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	time.Sleep(500 * time.Millisecond)

	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("process %d is still running after cancel", pid)
	}
}

func TestShellRunnerHeartbeatFileCreation(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-hbfile",
		Command:   []string{"sleep", "30"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-hbfile", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-hbfile")

	time.Sleep(6 * time.Second)

	tmpDir := filepath.Dir(session.LogPath)
	heartbeatPath := filepath.Join(tmpDir, "state", "heartbeat.json")

	data, err := os.ReadFile(heartbeatPath)
	if err != nil {
		t.Fatalf("failed to read heartbeat file %s: %v", heartbeatPath, err)
	}

	var hb map[string]interface{}
	if err := json.Unmarshal(data, &hb); err != nil {
		t.Fatalf("heartbeat file is not valid JSON: %v\ncontent: %s", err, string(data))
	}

	if _, ok := hb["timestamp"]; !ok {
		t.Error("heartbeat missing 'timestamp' field")
	}
	if v, ok := hb["pid"]; !ok {
		t.Error("heartbeat missing 'pid' field")
	} else {
		pid, pidOk := v.(float64)
		if !pidOk {
			t.Errorf("heartbeat 'pid' is not a number: %v", v)
		} else if int(pid) != session.PID {
			t.Errorf("heartbeat pid = %v, want %d", v, session.PID)
		}
	}
	if _, ok := hb["phase"]; !ok {
		t.Error("heartbeat missing 'phase' field")
	}
	if _, ok := hb["activity"]; !ok {
		t.Error("heartbeat missing 'activity' field")
	}
}