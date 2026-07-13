package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
	"github.com/rzv/agents-orchestrator/internal/storage/sqlite"
)

func TestMigrationIdempotency(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
}

func TestMigrationCreateThenAccess(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	tasks, err := store.ListTasks(ctx, storage.TaskFilter{Limit: 1})
	if err != nil {
		t.Fatalf("ListTasks() after migration error = %v", err)
	}
	if tasks == nil {
		t.Error("ListTasks() should return empty slice, not nil")
	}
}

func TestMigrationFreshDatabase(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	task, err := store.GetTask(ctx, "nonexistent")
	if err == nil {
		t.Error("GetTask() should error for missing task")
	}
	if task != nil {
		t.Error("GetTask() should return nil for missing task")
	}
}

func TestMultiFileMigrationAppliedInOrder(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	now := time.Now().UTC()

	if err := store.CreateProject(ctx, &domain.Project{
		ID: "test-project", Name: "test", CreatedBy: "test", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	cs := &domain.ConfigSource{
		ID: "cs-1", ProjectID: "test-project", SourceType: domain.ConfigSourceTypeFile,
		SourcePath: "/test/config.yaml", ContentHash: "abc123", CreatedAt: now,
	}
	if err := store.CreateConfigSource(ctx, cs); err != nil {
		t.Fatalf("CreateConfigSource: %v", err)
	}

	got, err := store.GetConfigSource(ctx, "cs-1")
	if err != nil {
		t.Fatalf("GetConfigSource: %v", err)
	}
	if got.SourcePath != "/test/config.yaml" {
		t.Errorf("SourcePath = %q, want %q", got.SourcePath, "/test/config.yaml")
	}

	snap := &domain.EffectiveConfigSnapshot{
		ID: "snap-1", ProjectID: "test-project", SourceIDs: "cs-1", ResolvedConfig: "{}", CreatedAt: now,
	}
	if err := store.CreateConfigSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateConfigSnapshot: %v", err)
	}

	gotSnap, err := store.GetConfigSnapshot(ctx, "snap-1")
	if err != nil {
		t.Fatalf("GetConfigSnapshot: %v", err)
	}
	if gotSnap.ResolvedConfig != "{}" {
		t.Errorf("ResolvedConfig = %q, want %q", gotSnap.ResolvedConfig, "{}")
	}

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate() should be idempotent: %v", err)
	}

	list, err := store.ListConfigSources(ctx, "test-project")
	if err != nil {
		t.Fatalf("ListConfigSources after second migration: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("ListConfigSources count = %d, want 1", len(list))
	}

	snapList, err := store.ListConfigSnapshots(ctx, "test-project")
	if err != nil {
		t.Fatalf("ListConfigSnapshots: %v", err)
	}
	if len(snapList) != 1 {
		t.Errorf("ListConfigSnapshots count = %d, want 1", len(snapList))
	}
}
