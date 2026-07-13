package v2_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

type mockDockerRunner struct {
	v2.Runner
	started    bool
	cancelled  bool
	cleanup    bool
	sessionID  string
}

func (m *mockDockerRunner) Type() v2.RunnerType {
	return v2.RunnerTypeDocker
}

func (m *mockDockerRunner) Capabilities() v2.RunnerCapabilities {
	return v2.RunnerCapabilities{
		SupportsTTY:         true,
		SupportsWorktree:    true,
		SupportsPortForward: false,
		SupportsReplay:      false,
		SupportsSecretsEnv:  true,
		SupportsResultFile:  true,
		SupportsToolInstall: true,
		MaxConcurrent:       4,
	}
}

func (m *mockDockerRunner) Start(ctx context.Context, req *v2.StartRequest) (*v2.Session, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	if req.Image == "" {
		return nil, errors.New("image is required")
	}
	m.started = true
	m.sessionID = req.SessionID
	sid := req.SessionID
	if sid == "" {
		sid = "docker-sess-1"
	}
	return &v2.Session{
		ID:          sid,
		RunnerType:  v2.RunnerTypeDocker,
		PID:         100,
		ContainerID: "abc123",
		StartedAt:   time.Now(),
	}, nil
}

func (m *mockDockerRunner) StartV2(ctx context.Context, req *v2.StartRequestV2) (*v2.Session, error) {
	return v2.StartWithV2(ctx, m, req)
}

func (m *mockDockerRunner) Status(ctx context.Context, sessionID string) (*v2.SessionStatus, error) {
	if sessionID == "" {
		return nil, errors.New("session ID is required")
	}
	if m.cancelled {
		return &v2.SessionStatus{Phase: "cleanup", Activity: "completed", Detail: "container stopped"}, nil
	}
	return &v2.SessionStatus{Phase: "running", Activity: "executing", Detail: "container running"}, nil
}

func (m *mockDockerRunner) Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error) {
	if sessionID == "" {
		return nil, errors.New("session ID is required")
	}
	return io.NopCloser(strings.NewReader("docker log output")), nil
}

func (m *mockDockerRunner) Cancel(ctx context.Context, sessionID string, signal string) error {
	if sessionID == "" {
		return errors.New("session ID is required")
	}
	m.cancelled = true
	return nil
}

var _ v2.TTYConn = (*mockTTYConn)(nil)

type mockTTYConn struct{}

func (m *mockTTYConn) Read(p []byte) (n int, err error)  { return 0, io.EOF }
func (m *mockTTYConn) Write(p []byte) (n int, err error) { return len(p), nil }
func (m *mockTTYConn) Resize(cols, rows uint16) error    { return nil }
func (m *mockTTYConn) Close() error                      { return nil }

func (m *mockDockerRunner) Attach(ctx context.Context, sessionID string) (v2.TTYConn, error) {
	if sessionID == "" {
		return nil, errors.New("session ID is required")
	}
	return &mockTTYConn{}, nil
}

func (m *mockDockerRunner) Cleanup(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return errors.New("session ID is required")
	}
	m.cleanup = true
	return nil
}

func TestDockerRunnerType(t *testing.T) {
	r := &mockDockerRunner{}
	if r.Type() != v2.RunnerTypeDocker {
		t.Errorf("Type() = %q, want %q", r.Type(), v2.RunnerTypeDocker)
	}
}

func TestDockerRunnerCapabilities(t *testing.T) {
	r := &mockDockerRunner{}
	caps := r.Capabilities()
	if !caps.SupportsTTY {
		t.Error("Docker should support TTY")
	}
	if !caps.SupportsWorktree {
		t.Error("Docker should support worktree")
	}
	if caps.SupportsPortForward {
		t.Error("Docker should not support port forward in mock")
	}
	if caps.MaxConcurrent != 4 {
		t.Errorf("MaxConcurrent = %d, want 4", caps.MaxConcurrent)
	}
}

func TestDockerRunnerStartNilRequest(t *testing.T) {
	r := &mockDockerRunner{}
	_, err := r.Start(context.Background(), nil)
	if err == nil {
		t.Error("Start() with nil request should error")
	}
}

func TestDockerRunnerStartEmptyImage(t *testing.T) {
	r := &mockDockerRunner{}
	_, err := r.Start(context.Background(), &v2.StartRequest{})
	if err == nil {
		t.Error("Start() with empty image should error")
	}
}

func TestDockerRunnerStartSuccess(t *testing.T) {
	r := &mockDockerRunner{}
	sess, err := r.Start(context.Background(), &v2.StartRequest{
		SessionID: "test-docker-1",
		Image:     "ubuntu:22.04",
		Command:   []string{"echo", "hello"},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if sess == nil {
		t.Fatal("Start() returned nil session")
	}
	if sess.RunnerType != v2.RunnerTypeDocker {
		t.Errorf("RunnerType = %q, want %q", sess.RunnerType, v2.RunnerTypeDocker)
	}
	if sess.ContainerID != "abc123" {
		t.Errorf("ContainerID = %q, want %q", sess.ContainerID, "abc123")
	}
}

func TestDockerRunnerStatusEmptySession(t *testing.T) {
	r := &mockDockerRunner{}
	_, err := r.Status(context.Background(), "")
	if err == nil {
		t.Error("Status() with empty session ID should error")
	}
}

func TestDockerRunnerStatusAfterCancel(t *testing.T) {
	r := &mockDockerRunner{}
	ctx := context.Background()
	_, err := r.Start(ctx, &v2.StartRequest{SessionID: "docker-status-1", Image: "alpine"})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := r.Cancel(ctx, "docker-status-1", "SIGTERM"); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	status, err := r.Status(ctx, "docker-status-1")
	if err != nil {
		t.Fatalf("Status() after cancel error = %v", err)
	}
	if status.Phase != "cleanup" {
		t.Errorf("Status after cancel Phase = %q, want %q", status.Phase, "cleanup")
	}
}

func TestDockerRunnerDoubleCancel(t *testing.T) {
	r := &mockDockerRunner{}
	ctx := context.Background()
	if err := r.Cancel(ctx, "docker-double", "SIGTERM"); err != nil {
		t.Fatalf("first Cancel() error = %v", err)
	}
	if err := r.Cancel(ctx, "docker-double", "SIGKILL"); err != nil {
		t.Fatalf("second Cancel() error = %v", err)
	}
}

func TestDockerRunnerAttach(t *testing.T) {
	r := &mockDockerRunner{}
	conn, err := r.Attach(context.Background(), "docker-attach-1")
	if err != nil {
		t.Fatalf("Attach() error = %v", err)
	}
	if conn == nil {
		t.Error("Attach() returned nil conn")
	}
}

func TestDockerRunnerAttachEmptySession(t *testing.T) {
	r := &mockDockerRunner{}
	_, err := r.Attach(context.Background(), "")
	if err == nil {
		t.Error("Attach() with empty session ID should error")
	}
}

func TestDockerRunnerCleanup(t *testing.T) {
	r := &mockDockerRunner{}
	ctx := context.Background()
	if err := r.Cleanup(ctx, "docker-clean-1"); err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}
	if !r.cleanup {
		t.Error("Cleanup() was not called")
	}
}

func TestDockerRunnerCleanupEmptySession(t *testing.T) {
	r := &mockDockerRunner{}
	err := r.Cleanup(context.Background(), "")
	if err == nil {
		t.Error("Cleanup() with empty session ID should error")
	}
}

func TestDockerRunnerLogs(t *testing.T) {
	r := &mockDockerRunner{}
	reader, err := r.Logs(context.Background(), "docker-logs-1", false)
	if err != nil {
		t.Fatalf("Logs() error = %v", err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if !strings.Contains(string(data), "docker log output") {
		t.Errorf("Logs output = %q, want substring %q", string(data), "docker log output")
	}
}

func TestDockerRunnerStartWithMountsAndLimits(t *testing.T) {
	r := &mockDockerRunner{}
	req := &v2.StartRequest{
		SessionID:   "docker-mount-1",
		Image:       "python:3.11",
		Command:     []string{"python", "script.py"},
		WorktreeRef: "/tmp/worktree/task-1",
		Timeout:     30 * time.Second,
		CPULimit:    "1.0",
		MemoryLimit: "512M",
		Env:         map[string]string{"KEY": "VALUE"},
	}
	sess, err := r.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("Start() with mounts and limits error = %v", err)
	}
	if sess == nil {
		t.Fatal("Start() returned nil session")
	}
}

func TestDockerRunnerAutoGeneratedSessionID(t *testing.T) {
	r := &mockDockerRunner{}
	sess, err := r.Start(context.Background(), &v2.StartRequest{Image: "alpine"})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if sess.ID == "" {
		t.Error("expected generated session ID")
	}
}
