package application_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestStartSessionCurrentWorktreeMode covers ADR-011 current-worktree
// execution: the resource directory itself is validated (never provisioned),
// no cleanup ever touches it, the snapshot durably records the mode, and the
// audit trail names the mode.
func TestStartSessionCurrentWorktreeMode(t *testing.T) {
	start, store, runner, worktrees, _, taskID, _ := newFakeStart(t, nil, "")

	resourceDir := t.TempDir()
	// The fixture registered a temp resource URI; point validation at a real
	// directory by overriding the fake's responses.
	worktrees.path = resourceDir

	if _, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID:        taskID,
		Actor:         "op",
		Argv:          []string{"/bin/echo", "hi"},
		ExecutionMode: string(domain.ExecutionModeCurrent),
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	if worktrees.provisioned != 0 {
		t.Fatalf("current mode provisioned %d worktrees", worktrees.provisioned)
	}
	if worktrees.cleanedUp != 0 {
		t.Fatalf("current mode cleaned up %d worktrees", worktrees.cleanedUp)
	}
	if len(worktrees.validated) != 1 {
		t.Fatalf("validated dirs = %v, want exactly the resource dir once", worktrees.validated)
	}
	snapshot, err := store.GetSnapshot(context.Background(), runner.request.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ExecutionMode != domain.ExecutionModeCurrent {
		t.Fatalf("snapshot mode = %q", snapshot.ExecutionMode)
	}
	events, err := application.NewReadAudit(store).Execute(context.Background(), application.ReadAuditInput{ProjectID: projectIDOf(t, store, taskID)})
	if err != nil {
		t.Fatal(err)
	}
	var sawStarting bool
	for _, e := range events {
		if e.Action == "session.starting" && strings.Contains(e.Detail, "current worktree execution") {
			sawStarting = true
		}
	}
	if !sawStarting {
		t.Fatal("audit does not record current worktree execution mode")
	}
	// The runner must execute inside the validated resource directory itself.
	if runner.request.Dir == "" || runner.request.Dir != worktrees.validated[0] {
		t.Fatalf("runner dir %q does not match validated dir %q", runner.request.Dir, worktrees.validated[0])
	}
}

// TestStartSessionCurrentWorktreeValidationFailsClosed proves that an invalid
// execution directory fails the launch before spawn and records failure.
func TestStartSessionCurrentWorktreeValidationFailsClosed(t *testing.T) {
	start, _, _, worktrees, _, taskID, _ := newFakeStart(t, nil, "")
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	worktrees.validateErr = &os.PathError{Op: "openat", Path: missing, Err: os.ErrNotExist}

	_, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID:        taskID,
		Actor:         "op",
		Argv:          []string{"/bin/echo", "hi"},
		ExecutionMode: string(domain.ExecutionModeCurrent),
	})
	if err == nil || !strings.Contains(err.Error(), "validate execution dir") {
		t.Fatalf("expected validation failure, got %v", err)
	}
	if worktrees.provisioned != 0 {
		t.Fatal("failed validation must not provision")
	}
}

// TestStartSessionUnknownModeRejected pins input validation.
func TestStartSessionUnknownModeRejected(t *testing.T) {
	start, _, _, _, _, taskID, _ := newFakeStart(t, nil, "")
	_, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID:        taskID,
		Actor:         "op",
		Argv:          []string{"/bin/echo"},
		ExecutionMode: "yolo",
	})
	if err == nil || !strings.Contains(err.Error(), "unknown execution mode") {
		t.Fatalf("unknown mode accepted: %v", err)
	}
}

func TestStartSessionRejectsUnsafeProvisionedWorktreePath(t *testing.T) {
	start, _, runner, worktrees, _, taskID, _ := newFakeStart(t, nil, "")
	worktrees.path = "../escaped"
	_, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID: taskID, Actor: "op", Argv: []string{"/bin/echo", "hi"},
		ExecutionMode: string(domain.ExecutionModeIsolated),
	})
	if err == nil || !strings.Contains(err.Error(), "effective worktree path is unsafe") {
		t.Fatalf("unsafe provisioned path accepted: %v", err)
	}
	if runner.request.SessionID != "" {
		t.Fatal("runner spawned with unsafe worktree path")
	}
}

// TestSnapshotRoundTripLegacyRowsDefaultToIsolated proves migration v5
// semantics through the store: rows without an explicit mode read back as
// isolated_worktree.
func TestSnapshotRoundTripLegacyRowsDefaultToIsolated(t *testing.T) {
	h := newHarness(t)
	now := h.clock.Now().Add(time.Minute)
	ctx := context.Background()
	err := h.store.Atomic(ctx, func(tx ports.Tx) error {
		// Insert order follows foreign keys: project -> task -> session -> snapshot.
		if err := tx.CreateProject(ctx, domain.Project{ID: "proj_x", Name: "p", CreatedBy: "op", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateTask(ctx, domain.Task{ID: "task_x", ProjectID: "proj_x", Title: "t", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		mkSession := func(id domain.ID) domain.Session {
			return domain.Session{ID: id, TaskID: "task_x", ProjectID: "proj_x", RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusQueued, CreatedBy: "op", CreatedAt: now, UpdatedAt: now, Version: 1}
		}
		for _, sid := range []domain.ID{"sess_x", "sess_y"} {
			if err := tx.CreateSession(ctx, mkSession(sid)); err != nil {
				return err
			}
		}
		if err := tx.CreateSnapshot(ctx, domain.ExecutionSnapshot{ID: "snap_x", SessionID: "sess_x", RunnerType: domain.RunnerTypeShell, ResourceRef: "/tmp/x", BaseRef: "HEAD", Branch: "b", Policy: "p", CreatedAt: now}); err != nil {
			return err
		}
		if err := tx.CreateSnapshot(ctx, domain.ExecutionSnapshot{ID: "snap_y", SessionID: "sess_y", RunnerType: domain.RunnerTypeShell, ResourceRef: "/tmp/y", BaseRef: "HEAD", Branch: "b", Policy: "p", ExecutionMode: domain.ExecutionModeCurrent, ToolMetadata: map[string]string{domain.ToolMetadataTool: "coder/agentapi", domain.ToolMetadataVersion: "v0.0.0-test", domain.ToolMetadataPort: "45678"}, CreatedAt: now}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	gotX, err := h.store.GetSnapshot(ctx, "sess_x")
	if err != nil {
		t.Fatal(err)
	}
	if gotX.ExecutionMode != domain.ExecutionModeIsolated {
		t.Fatalf("legacy row mode = %q, want isolated_worktree", gotX.ExecutionMode)
	}
	gotY, err := h.store.GetSnapshot(ctx, "sess_y")
	if err != nil {
		t.Fatal(err)
	}
	if gotY.ExecutionMode != domain.ExecutionModeCurrent {
		t.Fatalf("explicit row mode = %q", gotY.ExecutionMode)
	}
	if gotY.ToolMetadata[domain.ToolMetadataTool] != "coder/agentapi" || gotY.ToolMetadata[domain.ToolMetadataPort] != "45678" {
		t.Fatalf("tool metadata round trip failed: %+v", gotY.ToolMetadata)
	}
}

func projectIDOf(t *testing.T, store ports.Store, taskID domain.ID) domain.ID {
	t.Helper()
	task, err := store.GetTask(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	return task.ProjectID
}
