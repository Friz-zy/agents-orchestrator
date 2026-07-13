// Package execution contains the standalone local execution use case. It is
// intentionally small: transports create requests, while this package owns
// the session lifecycle, redacted log persistence and runner coordination.
package execution

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/lifecycle"
	"github.com/rzv/agents-orchestrator/internal/logs"
	runnerv2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
	"github.com/rzv/agents-orchestrator/internal/storage"
	transition "github.com/rzv/agents-orchestrator/internal/transition/v2"
)

// RunLocal starts one shell session and waits for its terminal outcome. The
// CLI deliberately uses a wait-based local mode until a durable service
// process owns detached runners; returning early would orphan log collection.
func RunLocal(ctx context.Context, store storage.Store, sessionID string, command []string, workdir, resultPath string) error {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return fmt.Errorf("runner command is required")
	}

	session, err := store.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if session.Status != domain.SessionStatusQueued {
		return fmt.Errorf("session %s must be queued, got %s", session.ID, session.Status)
	}
	if session.ProjectID == nil || *session.ProjectID == "" {
		return fmt.Errorf("session %s has no project", session.ID)
	}

	trans := transition.NewTransitionService(store)
	if err := trans.TransitionSession(ctx, session.ID, "cli", domain.SessionStatusStarting); err != nil {
		return err
	}

	task, err := store.GetTask(ctx, session.TaskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if task.Status == domain.TaskStatusReady {
		if err := trans.TransitionTask(ctx, task.ID, "cli", domain.TaskStatusRunning); err != nil {
			return err
		}
	}

	writer := logs.NewStreamWriter(store, session.ID, logs.NewRedactor(nil), false)
	defer writer.Close()
	runner := runnerv2.NewShellRunner()
	manager := lifecycle.NewSessionManager(store, trans, time.Hour)
	manager.SetRunner(runner)

	logSink := func(stream, line string) error {
		streamType := domain.StreamTypeStdout
		if stream == "e" {
			streamType = domain.StreamTypeStderr
		}
		return writer.Write(context.Background(), streamType, line)
	}

	if _, err := runner.Start(ctx, &runnerv2.StartRequest{
		SessionID: session.ID,
		ProjectID: *session.ProjectID,
		Command:   command,
		Workdir:   workdir,
		ResultPath: resultPath,
		LogSink:   logSink,
	}); err != nil {
		_ = manager.MarkFailed(context.Background(), session.ID, "runner start failed")
		return fmt.Errorf("start runner: %w", err)
	}
	if err := manager.MarkRunning(ctx, session.ID, "shell"); err != nil {
		_ = runner.Cancel(context.Background(), session.ID, "SIGTERM")
		return err
	}

	for {
		status, err := runner.Status(ctx, session.ID)
		if err != nil {
			return fmt.Errorf("read runner status: %w", err)
		}
		switch status.Phase {
		case "running", "starting":
			select {
			case <-ctx.Done():
				_ = runner.Cancel(context.Background(), session.ID, "SIGTERM")
			case <-time.After(25 * time.Millisecond):
			}
		case "completed", "failed", "canceled":
			exitCode := exitCode(status)
			err := manager.MarkCompleted(context.Background(), session.ID, exitCode)
			cleanupErr := runner.Cleanup(context.Background(), session.ID)
			if err != nil {
				return err
			}
			return cleanupErr
		default:
			return fmt.Errorf("unknown runner phase %q", status.Phase)
		}
	}
}

func exitCode(status *runnerv2.SessionStatus) int {
	if status == nil || status.Phase == "completed" {
		return 0
	}
	if strings.HasPrefix(status.Detail, "exit_code=") {
		if code, err := strconv.Atoi(strings.TrimPrefix(status.Detail, "exit_code=")); err == nil {
			return code
		}
	}
	return 1
}
