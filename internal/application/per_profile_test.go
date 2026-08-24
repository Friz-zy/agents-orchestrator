package application_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestStartSessionPerProfileRunner covers ADR-014: a launch may select the
// tmux runner while the node default is shell. The snapshot records the
// requested type, the matching runner instance executes, and retry resolution
// follows the persisted type rather than the node default.
func TestStartSessionPerProfileRunner(t *testing.T) {
	h := newHarness(t)
	project, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:     "profiles",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "r", URI: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := h.clock.Now()
	taskID := domain.ID("task_pr")
	err = h.store.Atomic(context.Background(), func(tx ports.Tx) error {
		return tx.CreateTask(context.Background(), domain.Task{ID: taskID, ProjectID: project.Project.ID,
			Title: "t", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1})
	})
	if err != nil {
		t.Fatal(err)
	}

	shellFake := &fakeRunner{typ: domain.RunnerTypeShell}
	tmuxFake := &fakeRunner{typ: domain.RunnerTypeTmux}
	// Hold the async tmux session in its Run so the durable state under test
	// is genuinely "running" when asserted.
	block := make(chan struct{})
	tmuxFake.block = block
	t.Cleanup(func() { close(block) })
	resolver := application.MustStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: shellFake,
		domain.RunnerTypeTmux:  tmuxFake,
	})
	start := application.NewStartSession(h.store, h.ids, h.clock, resolver,
		&fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}},
		&fakeLogs{}, time.Second)

	res, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID: taskID, Actor: "op", Argv: []string{"/bin/echo", "hi"},
		RunnerType: string(domain.RunnerTypeTmux),
	})
	if err != nil {
		t.Fatalf("tmux-profile launch: %v", err)
	}
	if res.Session.Status != domain.SessionStatusRunning {
		t.Fatalf("async tmux session status = %s", res.Session.Status)
	}
	if tmuxFake.request.SessionID != res.Session.ID || len(tmuxFake.canceled) != 0 {
		t.Fatalf("tmux runner was not the executor")
	}
	snapshot, err := h.store.GetSnapshot(context.Background(), res.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.RunnerType != domain.RunnerTypeTmux {
		t.Fatalf("snapshot runner = %q", snapshot.RunnerType)
	}
	if shellFake.request.SessionID != "" {
		t.Fatal("shell runner executed despite explicit tmux selection")
	}

	// Retry resolution follows the persisted snapshot type: a queued session
	// naming tmux cannot be retried by a resolver that lacks it — fail closed
	// instead of silently substituting shell.
	queuedID := domain.ID("sess_tmuxq")
	err = h.store.Atomic(context.Background(), func(tx ports.Tx) error {
		if err := tx.CreateSession(context.Background(), domain.Session{ID: queuedID,
			TaskID: taskID, ProjectID: project.Project.ID, RunnerType: domain.RunnerTypeTmux,
			Status: domain.SessionStatusQueued, CreatedBy: "op", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		return tx.CreateSnapshot(context.Background(), domain.ExecutionSnapshot{ID: "snap_tmuxq",
			SessionID: queuedID, RunnerType: domain.RunnerTypeTmux, ResourceRef: "/tmp/pr",
			Command: []string{"/bin/echo"}, BaseRef: "HEAD", Branch: "b", Policy: "p",
			ExecutionMode: domain.ExecutionModeIsolated, CreatedAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	shellOnly := application.MustStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: shellFake,
	})
	retry := application.NewStartSession(h.store, h.ids, h.clock, shellOnly,
		&fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}},
		&fakeLogs{}, time.Second)
	if _, err := retry.StartExisting(context.Background(), queuedID, "op"); err == nil ||
		!strings.Contains(err.Error(), "retry runner unavailable") {
		t.Fatalf("expected fail-closed retry, got %v", err)
	}
}

// TestStartSessionRecordsReferenceMetadata proves provider/model profile
// references persist into the immutable snapshot tool metadata (ADR-014
// reproducibility contract, extended by Fast Run references).
func TestStartSessionRecordsReferenceMetadata(t *testing.T) {
	h := newHarness(t)
	project, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:     "refs",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "r", URI: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := h.clock.Now()
	taskID := domain.ID("task_refs")
	err = h.store.Atomic(context.Background(), func(tx ports.Tx) error {
		return tx.CreateTask(context.Background(), domain.Task{ID: taskID, ProjectID: project.Project.ID,
			Title: "t", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1})
	})
	if err != nil {
		t.Fatal(err)
	}

	fake := &fakeRunner{typ: domain.RunnerTypeShell}
	start := application.NewStartSession(h.store, h.ids, h.clock,
		application.MustStaticRunnerResolver(fake.Type(), map[domain.RunnerType]ports.Runner{fake.Type(): fake}),
		&fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}},
		&fakeLogs{}, time.Second)

	res, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID: taskID, Actor: "op", Argv: []string{"/bin/echo"},
		ToolMetadata: map[string]string{
			domain.ToolMetadataProvider: "anthropic",
			domain.ToolMetadataModel:    "claude-sonnet-4/20260210",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := h.store.GetSnapshot(context.Background(), res.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ToolMetadata[domain.ToolMetadataProvider] != "anthropic" ||
		snapshot.ToolMetadata[domain.ToolMetadataModel] != "claude-sonnet-4/20260210" {
		t.Fatalf("reference metadata not persisted: %+v", snapshot.ToolMetadata)
	}
}
