package v2_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

type testRunner struct {
	runnerType   v2.RunnerType
	caps         v2.RunnerCapabilities
	startErr     error
	startV2Err   error
	statusErr    error
	logsErr      error
	cancelErr    error
	attachErr    error
	cleanupErr   error
}

func (r *testRunner) Type() v2.RunnerType          { return r.runnerType }
func (r *testRunner) Capabilities() v2.RunnerCapabilities { return r.caps }
func (r *testRunner) Start(ctx context.Context, req *v2.StartRequest) (*v2.Session, error) {
	if r.startErr != nil {
		return nil, r.startErr
	}
	return &v2.Session{
		ID:         "test-session",
		RunnerType: r.runnerType,
		StartedAt:  time.Now(),
	}, nil
}
func (r *testRunner) StartV2(ctx context.Context, req *v2.StartRequestV2) (*v2.Session, error) {
	if r.startV2Err != nil {
		return nil, r.startV2Err
	}
	return v2.StartWithV2(ctx, r, req)
}
func (r *testRunner) Status(ctx context.Context, sessionID string) (*v2.SessionStatus, error) {
	if r.statusErr != nil {
		return nil, r.statusErr
	}
	return &v2.SessionStatus{Phase: "running", Activity: "test"}, nil
}
func (r *testRunner) Reconcile(ctx context.Context, sessionID string) (*v2.ReconcileResult, error) {
	return &v2.ReconcileResult{Found: false, Status: v2.ReconcileStatusUnknown, Phase: v2.ReconcileStatusUnknown, Activity: "test"}, nil
}
func (r *testRunner) Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error) {
	if r.logsErr != nil {
		return nil, r.logsErr
	}
	return nil, errors.New("not implemented")
}
func (r *testRunner) Cancel(ctx context.Context, sessionID string, signal string) error {
	return r.cancelErr
}
func (r *testRunner) Attach(ctx context.Context, sessionID string) (v2.TTYConn, error) {
	return nil, r.attachErr
}
func (r *testRunner) Cleanup(ctx context.Context, sessionID string) error {
	return r.cleanupErr
}

func TestRunnerTypeConstants(t *testing.T) {
	tests := []struct {
		rt       v2.RunnerType
		expected string
	}{
		{v2.RunnerTypeShell, "shell"},
		{v2.RunnerTypeTmux, "tmux"},
		{v2.RunnerTypeDocker, "docker"},
		{v2.RunnerTypeScion, "scion"},
		{v2.RunnerTypeKubernetes, "kubernetes"},
	}

	for _, tt := range tests {
		t.Run(string(tt.rt), func(t *testing.T) {
			if string(tt.rt) != tt.expected {
				t.Errorf("RunnerType = %q, want %q", tt.rt, tt.expected)
			}
		})
	}
}

func TestRunnerCapabilitiesDefaults(t *testing.T) {
	caps := v2.RunnerCapabilities{}
	if caps.SupportsTTY {
		t.Error("SupportsTTY default should be false")
	}
	if caps.SupportsWorktree {
		t.Error("SupportsWorktree default should be false")
	}
	if caps.MaxConcurrent != 0 {
		t.Errorf("MaxConcurrent default = %d, want 0", caps.MaxConcurrent)
	}
}

func TestStartRequestDefaults(t *testing.T) {
	req := v2.StartRequest{}
	if req.SessionID != "" {
		t.Error("SessionID default should be empty")
	}
	if req.Command != nil {
		t.Error("Command default should be nil")
	}
	if req.Env != nil {
		t.Error("Env default should be nil")
	}
}

func TestSessionDefaults(t *testing.T) {
	sess := v2.Session{}
	if sess.ID != "" {
		t.Error("ID default should be empty")
	}
	if sess.PID != 0 {
		t.Error("PID default should be 0")
	}
	if sess.ContainerID != "" {
		t.Error("ContainerID default should be empty")
	}
}

func TestErrTTYNotSupported(t *testing.T) {
	if v2.ErrTTYNotSupported == nil {
		t.Fatal("ErrTTYNotSupported should not be nil")
	}
	if v2.ErrTTYNotSupported.Error() == "" {
		t.Error("ErrTTYNotSupported should have an error message")
	}
	err := v2.ErrTTYNotSupported
	if !errors.Is(err, v2.ErrTTYNotSupported) {
		t.Error("errors.Is should work for ErrTTYNotSupported")
	}
}

func TestRunnerInterfaceStart(t *testing.T) {
	runner := &testRunner{
		runnerType: v2.RunnerTypeShell,
		caps:       v2.RunnerCapabilities{},
	}

	req := &v2.StartRequest{
		SessionID: "sess-001",
		Command:   []string{"echo", "hello"},
	}

	sess, err := runner.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if sess == nil {
		t.Fatal("Start() returned nil session")
	}
	if sess.ID != "test-session" {
		t.Errorf("ID = %q, want test-session", sess.ID)
	}
	if sess.RunnerType != v2.RunnerTypeShell {
		t.Errorf("RunnerType = %q, want shell", sess.RunnerType)
	}
}

func TestRunnerInterfaceStartError(t *testing.T) {
	expectedErr := errors.New("start failed")
	runner := &testRunner{startErr: expectedErr}

	_, err := runner.Start(context.Background(), &v2.StartRequest{Command: []string{"echo"}})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, expectedErr) {
		t.Errorf("error = %v, want %v", err, expectedErr)
	}
}

func TestRunnerInterfaceStatus(t *testing.T) {
	runner := &testRunner{runnerType: v2.RunnerTypeShell}
	status, err := runner.Status(context.Background(), "sess-001")
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Phase != "running" {
		t.Errorf("Phase = %q, want running", status.Phase)
	}
}

func TestRunnerInterfaceStatusError(t *testing.T) {
	runner := &testRunner{statusErr: errors.New("session gone")}
	_, err := runner.Status(context.Background(), "sess-001")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunnerInterfaceCancel(t *testing.T) {
	runner := &testRunner{}
	err := runner.Cancel(context.Background(), "sess-001", "SIGTERM")
	if err != nil {
		t.Errorf("Cancel() error = %v", err)
	}
}

func TestRunnerInterfaceCancelError(t *testing.T) {
	runner := &testRunner{cancelErr: errors.New("cannot cancel")}
	err := runner.Cancel(context.Background(), "sess-001", "SIGTERM")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunnerInterfaceAttachNotSupported(t *testing.T) {
	runner := &testRunner{attachErr: v2.ErrTTYNotSupported}
	_, err := runner.Attach(context.Background(), "sess-001")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, v2.ErrTTYNotSupported) {
		t.Errorf("error = %v, want ErrTTYNotSupported", err)
	}
}

func TestRunnerInterfaceCleanup(t *testing.T) {
	runner := &testRunner{}
	err := runner.Cleanup(context.Background(), "sess-001")
	if err != nil {
		t.Errorf("Cleanup() error = %v", err)
	}
}

func TestRunnerInterfaceCleanupError(t *testing.T) {
	runner := &testRunner{cleanupErr: errors.New("cannot cleanup")}
	err := runner.Cleanup(context.Background(), "sess-001")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestStartRequestV2Conversion(t *testing.T) {
	runner := &testRunner{runnerType: v2.RunnerTypeShell}
	req := &v2.StartRequestV2{
		SessionID:   "v2-sess",
		ProjectID:   "proj-1",
		Command:     []string{"echo", "hello"},
		Env:         map[string]string{"KEY": "val"},
		ResultPath:  "/tmp/result.json",
		LogPath:     "/tmp/log.txt",
		Workdir:     "/tmp/work",
		WorktreeRef: "refs/heads/main",
	}

	sess, err := runner.StartV2(context.Background(), req)
	if err != nil {
		t.Fatalf("StartV2() error = %v", err)
	}
	if sess == nil {
		t.Fatal("StartV2() returned nil session")
	}
	if sess.ID != "test-session" {
		t.Errorf("ID = %q, want test-session", sess.ID)
	}
}

func TestStartRequestV2Error(t *testing.T) {
	expectedErr := errors.New("start v2 failed")
	runner := &testRunner{startV2Err: expectedErr}
	_, err := runner.StartV2(context.Background(), &v2.StartRequestV2{Command: []string{"echo"}})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, expectedErr) {
		t.Errorf("error = %v, want %v", err, expectedErr)
	}
}

func TestStartRequestV2Defaults(t *testing.T) {
	req := v2.StartRequestV2{}
	if req.SessionID != "" {
		t.Error("SessionID default should be empty")
	}
	if req.Command != nil {
		t.Error("Command default should be nil")
	}
	if req.Env != nil {
		t.Error("Env default should be nil")
	}
	if req.ResultPath != "" {
		t.Error("ResultPath default should be empty")
	}
	if req.Workdir != "" {
		t.Error("Workdir default should be empty")
	}
}

type mockHarness struct {
	collectors []v2.ResultCollector
	prepareFn  func(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error)
}

func (m *mockHarness) Prepare(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error) {
	return m.prepareFn(ctx, req)
}

func (m *mockHarness) ResultCollectors() []v2.ResultCollector {
	return m.collectors
}

func TestHarnessInterface(t *testing.T) {
	expectedInvocation := &v2.HarnessInvocation{
		Command:      []string{"ai-cli", "run", "--prompt", "test"},
		Env:          map[string]string{"LANG": "en_US.UTF-8"},
		Workdir:      "/tmp/worktree",
		ResultPath:   "/tmp/result.json",
		LogPath:      "/tmp/log.txt",
		ConfigRefs:   []string{"cfg-1"},
		ConfigHashes: []string{"abc123"},
	}

	harness := &mockHarness{
		prepareFn: func(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error) {
			return expectedInvocation, nil
		},
	}

	req := &v2.HarnessPrepareRequest{
		TaskID:       "task-1",
		SessionID:    "sess-1",
		ProjectID:    "proj-1",
		WorktreePath: "/tmp/worktree",
		Prompt:       "test",
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if inv == nil {
		t.Fatal("Prepare() returned nil invocation")
	}
	if len(inv.Command) != 4 {
		t.Errorf("Command length = %d, want 4", len(inv.Command))
	}
	if inv.Workdir != "/tmp/worktree" {
		t.Errorf("Workdir = %q, want /tmp/worktree", inv.Workdir)
	}
	if len(inv.ConfigRefs) != 1 || inv.ConfigRefs[0] != "cfg-1" {
		t.Errorf("ConfigRefs = %v, want [cfg-1]", inv.ConfigRefs)
	}
}

type mockCollector struct {
	collectFn func(ctx context.Context, session *v2.Session, invocation *v2.HarnessInvocation) (*v2.SessionResultData, error)
}

func (m *mockCollector) Collect(ctx context.Context, session *v2.Session, invocation *v2.HarnessInvocation) (*v2.SessionResultData, error) {
	return m.collectFn(ctx, session, invocation)
}

func TestResultCollectorInterface(t *testing.T) {
	exitCode := 0
	expectedData := &v2.SessionResultData{
		Status:     "success",
		Summary:    "completed successfully",
		ExitCode:   &exitCode,
		ResultType: "exit_code",
		RawData:    `{"done": true}`,
	}

	collector := &mockCollector{
		collectFn: func(ctx context.Context, session *v2.Session, invocation *v2.HarnessInvocation) (*v2.SessionResultData, error) {
			return expectedData, nil
		},
	}

	sess := &v2.Session{ID: "sess-1", RunnerType: v2.RunnerTypeShell}
	inv := &v2.HarnessInvocation{Command: []string{"echo"}}

	data, err := collector.Collect(context.Background(), sess, inv)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if data == nil {
		t.Fatal("Collect() returned nil data")
	}
	if data.Status != "success" {
		t.Errorf("Status = %q, want success", data.Status)
	}
	if data.Summary != "completed successfully" {
		t.Errorf("Summary = %q, want completed successfully", data.Summary)
	}
	if data.ExitCode == nil || *data.ExitCode != 0 {
		t.Errorf("ExitCode = %v, want 0", data.ExitCode)
	}
}

func TestHarnessResultCollectorsIntegration(t *testing.T) {
	var called bool
	collector := &mockCollector{
		collectFn: func(ctx context.Context, session *v2.Session, invocation *v2.HarnessInvocation) (*v2.SessionResultData, error) {
			called = true
			return &v2.SessionResultData{Status: "success"}, nil
		},
	}

	harness := &mockHarness{
		collectors: []v2.ResultCollector{collector},
		prepareFn: func(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error) {
			return &v2.HarnessInvocation{Command: []string{"test"}}, nil
		},
	}

	collectors := harness.ResultCollectors()
	if len(collectors) != 1 {
		t.Fatalf("ResultCollectors() returned %d collectors, want 1", len(collectors))
	}

	inv, _ := harness.Prepare(context.Background(), &v2.HarnessPrepareRequest{
		TaskID: "t1", SessionID: "s1",
	})
	_, err := collectors[0].Collect(context.Background(), &v2.Session{ID: "s1"}, inv)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if !called {
		t.Error("collector was not called")
	}
}

func TestShellRunnerStartV2(t *testing.T) {
	runner := v2.NewShellRunner()
	session, err := runner.StartV2(context.Background(), &v2.StartRequestV2{
		SessionID: "v2-shell-test",
		Command:   []string{"echo", "hello-v2"},
	})
	if err != nil {
		t.Fatalf("StartV2() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "v2-shell-test", "SIGKILL")
	defer runner.Cleanup(context.Background(), "v2-shell-test")

	if session == nil {
		t.Fatal("StartV2() returned nil session")
	}
	if session.ID != "v2-shell-test" {
		t.Errorf("ID = %q, want v2-shell-test", session.ID)
	}
	if session.RunnerType != v2.RunnerTypeShell {
		t.Errorf("RunnerType = %q, want shell", session.RunnerType)
	}
}

func TestShellRunnerStartV2WithResultPath(t *testing.T) {
	tmpDir := t.TempDir()
	resultPath := tmpDir + "/result.txt"

	runner := v2.NewShellRunner()
	session, err := runner.StartV2(context.Background(), &v2.StartRequestV2{
		SessionID:  "v2-result-test",
		Command:    []string{"echo", "result-test"},
		ResultPath: resultPath,
	})
	if err != nil {
		t.Fatalf("StartV2() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "v2-result-test", "SIGKILL")
	defer runner.Cleanup(context.Background(), "v2-result-test")

	if session == nil {
		t.Fatal("StartV2() returned nil session")
	}

	time.Sleep(500 * time.Millisecond)

	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("Read result file: %v", err)
	}
	content := string(data)
	if content == "" {
		t.Error("result file should not be empty")
	}
	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("result file is not valid JSON: %v\ncontent: %s", err, content)
	}
	if v, ok := result["schema_version"]; !ok || v != float64(1) {
		t.Errorf("schema_version = %v, want 1", v)
	}
	if v, ok := result["session_id"]; !ok || v != "v2-result-test" {
		t.Errorf("session_id = %v, want v2-result-test", v)
	}
	if v, ok := result["status"]; !ok || v != "success" {
		t.Errorf("status = %v, want success", v)
	}
}

func TestShellRunnerStartV2WithWorkdir(t *testing.T) {
	tmpDir := t.TempDir()

	runner := v2.NewShellRunner()
	session, err := runner.StartV2(context.Background(), &v2.StartRequestV2{
		SessionID: "v2-workdir-test",
		Command:   []string{"sh", "-c", "pwd"},
		Workdir:   tmpDir,
	})
	if err != nil {
		t.Fatalf("StartV2() error = %v", err)
	}
	defer runner.Cancel(context.Background(), "v2-workdir-test", "SIGKILL")
	defer runner.Cleanup(context.Background(), "v2-workdir-test")

	if session == nil {
		t.Fatal("StartV2() returned nil session")
	}
}

func TestTmuxRunnerStartV2(t *testing.T) {
	if !tmuxAvailable() {
		t.Skip("tmux not available")
	}

	runner := v2.NewTmuxRunner()
	session, err := runner.StartV2(context.Background(), &v2.StartRequestV2{
		SessionID: "v2-tmux-test",
		Command:   []string{"echo", "hello-v2"},
	})
	if err != nil {
		t.Fatalf("StartV2() error = %v", err)
	}
	defer runner.Cleanup(context.Background(), "v2-tmux-test")

	if session == nil {
		t.Fatal("StartV2() returned nil session")
	}
	if session.RunnerType != v2.RunnerTypeTmux {
		t.Errorf("RunnerType = %q, want tmux", session.RunnerType)
	}
}

func TestStartWithV2Helper(t *testing.T) {
	runner := &testRunner{runnerType: v2.RunnerTypeShell}
	req := &v2.StartRequestV2{
		SessionID: "helper-test",
		Command:   []string{"echo"},
	}

	sess, err := v2.StartWithV2(context.Background(), runner, req)
	if err != nil {
		t.Fatalf("StartWithV2() error = %v", err)
	}
	if sess == nil {
		t.Fatal("StartWithV2() returned nil")
	}
	if sess.ID != "test-session" {
		t.Errorf("ID = %q, want test-session", sess.ID)
	}
}

func TestSessionResultStruct(t *testing.T) {
	exitCode := 1
	sr := v2.SessionResult{
		ID:            "sr-1",
		SessionID:     "sess-1",
		ProjectID:     "proj-1",
		CollectorType: "exit_code",
		Status:        "failed",
		Summary:       "command failed",
		ResultData:    `{"error": "not found"}`,
		ExitCode:      &exitCode,
	}

	if sr.ID != "sr-1" {
		t.Errorf("ID = %q, want sr-1", sr.ID)
	}
	if sr.CollectorType != "exit_code" {
		t.Errorf("CollectorType = %q, want exit_code", sr.CollectorType)
	}
	if sr.ExitCode == nil || *sr.ExitCode != 1 {
		t.Errorf("ExitCode = %v, want 1", sr.ExitCode)
	}
}

func TestSessionResultDataStruct(t *testing.T) {
	exitCode := 0
	srd := v2.SessionResultData{
		Status:     "success",
		Summary:    "done",
		ExitCode:   &exitCode,
		ResultType: "structured",
		RawData:    `{"ok": true}`,
	}

	if srd.Status != "success" {
		t.Errorf("Status = %q, want success", srd.Status)
	}
	if srd.ResultType != "structured" {
		t.Errorf("ResultType = %q, want structured", srd.ResultType)
	}
}

func TestHarnessInvocationDefaults(t *testing.T) {
	inv := v2.HarnessInvocation{}
	if inv.Command != nil {
		t.Error("Command default should be nil")
	}
	if inv.Env != nil {
		t.Error("Env default should be nil")
	}
	if inv.Workdir != "" {
		t.Error("Workdir default should be empty")
	}
}