package v2_test

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

func tmuxAvailable() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

func TestTmuxRunnerType(t *testing.T) {
	runner := v2.NewTmuxRunner()
	if runner.Type() != v2.RunnerTypeTmux {
		t.Errorf("Type() = %q, want %q", runner.Type(), v2.RunnerTypeTmux)
	}
}

func TestTmuxRunnerCapabilities(t *testing.T) {
	runner := v2.NewTmuxRunner()
	caps := runner.Capabilities()

	if !caps.SupportsTTY {
		t.Error("tmux runner should support TTY")
	}
	if !caps.SupportsReplay {
		t.Error("tmux runner should support replay")
	}
	if !caps.SupportsLogs {
		t.Error("tmux runner should support logs")
	}
	if !caps.SupportsCancel {
		t.Error("tmux runner should support cancel")
	}
	if !caps.SupportsAttach {
		t.Error("tmux runner should support attach")
	}
}

func TestTmuxRunnerStartNilRequest(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error for nil request")
	}
}

func TestTmuxRunnerStartEmptyCommand(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test",
	})
	if err == nil {
		t.Fatal("expected error for empty command")
	}
}

func TestTmuxRunnerStart(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-tmux",
		Command:   []string{"echo", "hello from tmux"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-tmux")

	if session == nil {
		t.Fatal("Start() returned nil session")
	}
	if session.ID == "" {
		t.Error("session ID should not be empty")
	}
	if session.RunnerType != v2.RunnerTypeTmux {
		t.Errorf("RunnerType = %q, want tmux", session.RunnerType)
	}
	if session.LogPath == "" {
		t.Error("session LogPath should not be empty")
	}
}

func TestTmuxRunnerStatusEmptyID(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Status(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty session ID")
	}
}

func TestTmuxRunnerStatusNotFound(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Status(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for missing session")
	}
}

func TestTmuxRunnerStatus(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-status",
		Command:   []string{"sleep", "5"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-status", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-status")

	status, err := runner.Status(context.Background(), "test-status")
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status == nil {
		t.Fatal("Status() returned nil")
	}
	if status.Phase == "" {
		t.Error("Phase should not be empty")
	}
}

func TestTmuxRunnerCancelEmptyID(t *testing.T) {
	runner := v2.NewTmuxRunner()
	err := runner.Cancel(context.Background(), "", "SIGTERM")
	if err == nil {
		t.Fatal("expected error for empty session ID")
	}
}

func TestTmuxRunnerCancelNotFound(t *testing.T) {
	runner := v2.NewTmuxRunner()
	err := runner.Cancel(context.Background(), "nonexistent", "SIGTERM")
	if err == nil {
		t.Fatal("expected error for missing session")
	}
}

func TestTmuxRunnerCancel(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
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
}

func TestTmuxRunnerCancelSIGTERM(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-cancel-term",
		Command:   []string{"sleep", "10"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-cancel-term")

	err = runner.Cancel(context.Background(), "test-cancel-term", "SIGTERM")
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
}

func TestTmuxRunnerAttach(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-attach",
		Command:   []string{"sleep", "10"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-attach", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-attach")

	conn, err := runner.Attach(context.Background(), "test-attach")
	if err != nil {
		t.Fatalf("Attach() error = %v", err)
	}
	if conn == nil {
		t.Fatal("Attach() returned nil conn")
	}
	conn.Close()
}

func TestTmuxRunnerAttachNotFound(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Attach(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for missing session")
	}
}

func TestTmuxRunnerAttachEmptyID(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Attach(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty session ID")
	}
}

func TestTmuxRunnerCleanup(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-cleanup",
		Command:   []string{"echo", "cleanup-test"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	logPath := session.LogPath

	err = runner.Cancel(context.Background(), "test-cleanup", "SIGKILL")
	if err != nil {
		t.Logf("Cancel() error (non-critical): %v", err)
	}

	err = runner.Cleanup(context.Background(), "test-cleanup")
	if err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	_, err = runner.Status(context.Background(), "test-cleanup")
	if err == nil {
		t.Error("Status should fail after cleanup")
	}

	if logPath != "" {
		if _, err := os.Stat(logPath); err == nil {
			t.Error("log file should be cleaned up after Cleanup")
		}
	}
}

func TestTmuxRunnerCleanupEmptyID(t *testing.T) {
	runner := v2.NewTmuxRunner()
	err := runner.Cleanup(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty session ID")
	}
}

func TestTmuxRunnerLogs(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-logs",
		Command:   []string{"sleep", "5"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-logs", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-logs")

	time.Sleep(200 * time.Millisecond)

	reader, err := runner.Logs(context.Background(), session.ID, false)
	if err != nil {
		t.Fatalf("Logs() error = %v", err)
	}
	defer reader.Close()

	if reader == nil {
		t.Fatal("Logs() returned nil reader")
	}
}

func TestTmuxRunnerLogsEmptyID(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Logs(context.Background(), "", false)
	if err == nil {
		t.Fatal("expected error for empty session ID")
	}
}

func TestTmuxRunnerLogsNotFound(t *testing.T) {
	runner := v2.NewTmuxRunner()
	_, err := runner.Logs(context.Background(), "nonexistent", false)
	if err == nil {
		t.Fatal("expected error for missing session")
	}
}

func TestTmuxRunnerAutoGenerateSessionID(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		Command: []string{"echo", "auto-id"},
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

func TestTmuxRunnerDoubleCancel(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-dbl",
		Command:   []string{"sleep", "10"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-dbl")

	_ = runner.Cancel(context.Background(), "test-dbl", "SIGKILL")
	err = runner.Cancel(context.Background(), "test-dbl", "SIGKILL")
	if err != nil {
		t.Logf("second cancel returned error (acceptable): %v", err)
	}
}

func TestTmuxRunnerReconcileRunning(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-reconcile",
		Command:   []string{"sleep", "30"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-reconcile", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-reconcile")

	status, err := runner.Reconcile(context.Background(), "test-reconcile")
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if status.Phase != "running" {
		t.Errorf("Phase = %q, want running", status.Phase)
	}
	if status.Activity != "active" {
		t.Errorf("Activity = %q, want active", status.Activity)
	}
}

func TestTmuxRunnerReconcileNotFound(t *testing.T) {
	runner := v2.NewTmuxRunner()
	res, err := runner.Reconcile(context.Background(), "nonexistent")
	if err != nil {
		t.Fatalf("Reconcile() unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("Reconcile() returned nil result")
	}
	if res.Found {
		t.Error("Found should be false for a session not in memory")
	}
	if res.Status != v2.ReconcileStatusFailed && res.Status != v2.ReconcileStatusUnknown {
		t.Errorf("Status = %q, want failed or unknown", res.Status)
	}
}

func TestTmuxRunnerReconcileCompleted(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	tmpDir := t.TempDir()
	resultPath := tmpDir + "/result.txt"
	if err := os.WriteFile(resultPath, []byte("exit_code=0\n"), 0600); err != nil {
		t.Fatalf("create result file: %v", err)
	}

	_, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-reconcile-done",
		Command:   []string{"sleep", "30"},
		ResultPath: resultPath,
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "test-reconcile-done")

	runner.Cancel(context.Background(), "test-reconcile-done", "SIGKILL")

	status, err := runner.Reconcile(context.Background(), "test-reconcile-done")
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if status.Phase != "completed" {
		t.Errorf("Phase = %q, want completed", status.Phase)
	}
}

func TestTmuxRunnerPipePaneLog(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-pipe",
		Command:   []string{"sh", "-c", "echo hello-pipe; sleep 5"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-pipe", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-pipe")

	if session.LogPath == "" {
		t.Fatal("session LogPath should not be empty")
	}

	time.Sleep(500 * time.Millisecond)

	if _, err := os.Stat(session.LogPath); os.IsNotExist(err) {
		t.Fatal("pipe-pane log file should exist")
	}
}

func TestTmuxRunnerStartWithLogPath(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	tmpDir := t.TempDir()
	logPath := tmpDir + "/custom.log"

	runner := v2.NewTmuxRunner()
	session, err := runner.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-logpath",
		Command:   []string{"sleep", "5"},
		LogPath:   logPath,
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "test-logpath", "SIGKILL")
	defer runner.Cleanup(context.Background(), "test-logpath")

	if session.LogPath != logPath {
		t.Errorf("LogPath = %q, want %q", session.LogPath, logPath)
	}
}