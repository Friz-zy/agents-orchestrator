package application_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/logstore"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestBuildTailBoundsAndBoundary(t *testing.T) {
	entries := []domain.LogEntry{
		{Data: "line-1\n"},
		{Data: strings.Repeat("x", 100) + "\n"},
	}
	tail := application.BuildHistoryTail(entries, 40)
	if len(tail) > 40 {
		t.Fatalf("tail exceeds limit: %d", len(tail))
	}
	if strings.Contains(tail, "line-1") {
		t.Fatal("tail kept content beyond the bound")
	}
	if len(tail) == 0 || strings.Contains(tail, "line-1") {
		t.Fatalf("unexpected tail %q", tail)
	}
}

func TestContinuationSelectionOrderAndPersist(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	root := t.TempDir()
	logs := logstore.New(root)
	ids := idgen.NewGenerator()
	clock := idgen.NewClock()

	cont := application.NewContinuation(store, ids, clock,
		application.NewReadLogs(logs), application.NewListArtifacts(store))

	// No sessions yet -> actionable failure.
	if _, err := cont.Build(ctx, application.BuildContinuationInput{
		RequestText: "next", TailLimit: domain.DefaultHistoryTailBytes,
	}); err == nil || !strings.Contains(err.Error(), "no terminal session") {
		t.Fatalf("expected no-source error, got %v", err)
	}

	// Seed a terminal source session with redacted logs.
	src := domain.Session{ID: "sess_src", TaskID: "task_x", ProjectID: "proj_x",
		RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusSucceeded,
		CreatedBy: "local", CreatedAt: clock.Now(), UpdatedAt: clock.Now(), Version: 1}
	err = store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: "proj_x", Name: "p", CreatedBy: "op", CreatedAt: clock.Now(), UpdatedAt: clock.Now(), Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateTask(ctx, domain.Task{ID: "task_x", ProjectID: "proj_x", Title: "t", Status: domain.TaskStatusTriage, CreatedAt: clock.Now(), UpdatedAt: clock.Now(), Version: 1}); err != nil {
			return err
		}
		return tx.CreateSession(ctx, src)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"alpha output\n", "beta output\n"} {
		if err := logs.Append(ctx, src.ID, "stdout", []byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}

	built, err := cont.Build(ctx, application.BuildContinuationInput{
		ProjectID: "proj_x", RequestText: "keep going", TailLimit: domain.DefaultHistoryTailBytes,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if built.SourceSessionID != src.ID {
		t.Fatalf("source = %s", built.SourceSessionID)
	}
	if !strings.Contains(built.Prompt, "alpha output") || !strings.Contains(built.Prompt, "keep going") {
		t.Fatalf("prompt missing context or request:\n%s", built.Prompt)
	}

	// Persist links the target; the record is insert-only at the DB level.
	target := domain.Session{ID: "sess_tgt", TaskID: "task_x", ProjectID: "proj_x",
		RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusQueued,
		CreatedBy: "local", CreatedAt: clock.Now(), UpdatedAt: clock.Now(), Version: 1,
		PredecessorID: &src.ID}
	err = store.Atomic(ctx, func(tx ports.Tx) error { return tx.CreateSession(ctx, target) })
	if err != nil {
		t.Fatal(err)
	}
	if err := cont.Persist(ctx, built, target.ID); err != nil {
		t.Fatalf("persist: %v", err)
	}

	// Second persist for the same target violates the unique constraint.
	if err := cont.Persist(ctx, built, target.ID); err == nil {
		t.Fatal("duplicate bundle for target unexpectedly accepted")
	}

	// Direct UPDATE/DELETE must be rejected by triggers.
	if _, err := store.DB().ExecContext(ctx, `UPDATE history_bundles SET log_tail='tampered'`); err == nil {
		t.Fatal("update on history_bundles unexpectedly succeeded")
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM history_bundles`); err == nil {
		t.Fatal("delete on history_bundles unexpectedly succeeded")
	}
}
