package tmux

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func requireTmux(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is required for integration tests; CI preflight installs it")
	}
}

func TestRunnerCapturesExitAndPersistsReconciliationIdentity(t *testing.T) {
	requireTmux(t)
	runner := New()
	var runtime domain.SessionRuntime
	var logs strings.Builder
	result, err := runner.Run(context.Background(), ports.RunRequest{
		SessionID: domain.ID("tmux_runner_" + strconv.FormatInt(time.Now().UnixNano(), 10)),
		Argv:      []string{"/bin/echo", "tmux-output"},
		Dir:       t.TempDir(),
		Timeout:   5 * time.Second,
		OnStarted: func(got domain.SessionRuntime) error { runtime = got; return nil },
		OnLog:     func(_ string, data []byte) error { _, _ = logs.Write(data); return nil },
	})
	if err != nil || result.ExitCode != 0 || runtime.RunnerSession == "" || runtime.ProcessIdentity == "" {
		t.Fatalf("tmux result=%+v runtime=%+v err=%v", result, runtime, err)
	}
	if !strings.Contains(logs.String(), "tmux-output") {
		t.Fatalf("tmux output was not collected: %q", logs.String())
	}
	if runner.IsRunning(runtime) {
		t.Fatal("completed tmux pane must not reconcile as running")
	}
}

func TestRunnerCancelKeepsUsableSessionIdentityUntilStopped(t *testing.T) {
	requireTmux(t)
	runner := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan domain.SessionRuntime, 1)
	done := make(chan struct {
		result ports.RunResult
		err    error
	}, 1)
	go func() {
		result, err := runner.Run(ctx, ports.RunRequest{
			SessionID: domain.ID("tmux_cancel_" + strconv.FormatInt(time.Now().UnixNano(), 10)),
			Argv:      []string{"/bin/sh", "-c", "while :; do sleep 1; done"},
			Dir:       t.TempDir(),
			Timeout:   5 * time.Second,
			OnStarted: func(runtime domain.SessionRuntime) error { started <- runtime; return nil },
		})
		done <- struct {
			result ports.RunResult
			err    error
		}{result, err}
	}()
	runtime := <-started
	dead, _, exists := runner.state(runtime.RunnerSession)
	if runtime.RunnerSession == "" || dead || !exists || !runner.IsRunning(runtime) || !runner.sessionExists(runtime.RunnerSession) {
		t.Fatalf("tmux runtime is not attachable/reconcilable: %+v", runtime)
	}
	cancel()
	finished := <-done
	if finished.err != nil || !finished.result.Canceled || runner.IsRunning(runtime) {
		t.Fatalf("cancel result=%+v err=%v running=%t", finished.result, finished.err, runner.IsRunning(runtime))
	}
}

func TestRunnerTimeoutStopsSession(t *testing.T) {
	requireTmux(t)
	runner := New()
	var runtime domain.SessionRuntime
	result, err := runner.Run(context.Background(), ports.RunRequest{
		SessionID: domain.ID("tmux_timeout_" + strconv.FormatInt(time.Now().UnixNano(), 10)),
		Argv:      []string{"/bin/sh", "-c", "sleep 30"},
		Dir:       t.TempDir(),
		Timeout:   150 * time.Millisecond,
		OnStarted: func(got domain.SessionRuntime) error { runtime = got; return nil },
	})
	if err != nil || !result.TimedOut || runtime.RunnerSession == "" || runner.IsRunning(runtime) {
		t.Fatalf("timeout result=%+v runtime=%+v err=%v", result, runtime, err)
	}
}

func TestRunnerAttachReportsTerminalAttachFailure(t *testing.T) {
	requireTmux(t)
	runner := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan domain.SessionRuntime, 1)
	done := make(chan struct{}, 1)
	go func() {
		_, _ = runner.Run(ctx, ports.RunRequest{
			SessionID: domain.ID("tmux_attach_" + strconv.FormatInt(time.Now().UnixNano(), 10)),
			Argv:      []string{"/bin/sh", "-c", "sleep 30"},
			Dir:       t.TempDir(),
			Timeout:   5 * time.Second,
			OnStarted: func(runtime domain.SessionRuntime) error { started <- runtime; return nil },
		})
		done <- struct{}{}
	}()
	runtime := <-started
	attachCtx, stopAttach := context.WithCancel(context.Background())
	stopAttach()
	err := runner.Attach(attachCtx, runtime)
	if err == nil {
		t.Fatal("canceled terminal attach succeeded")
	}
	cancel()
	<-done
}
