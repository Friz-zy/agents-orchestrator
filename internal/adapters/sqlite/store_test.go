package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// newTestStore opens a fresh SQLite store in a temp dir and migrates it.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMigrateIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if v, err := s.SchemaVersion(ctx); err != nil || v != 10 {
		t.Fatalf("schema version = %d err=%v, want 10", v, err)
	}
	// Re-running migrate on the same store is a no-op and must not error.
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v, _ := s.SchemaVersion(ctx); v != 10 {
		t.Fatalf("schema version after re-migrate = %d, want 10", v)
	}
}

func TestCreateAndReadTask(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	pid := domain.ID("proj_a")
	task := domain.Task{ID: "task_1", ProjectID: pid, Title: "demo", Status: domain.TaskStatusTriage,
		CreatedAt: now, UpdatedAt: now, Version: 1}

	if err := s.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: pid, Name: "P", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		return tx.CreateTask(ctx, task)
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := s.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Title != task.Title || got.Status != domain.TaskStatusTriage || got.Version != 1 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

// TestCASNoLostUpdate proves that two concurrent compare-and-set updates against
// the same version do not both succeed (plan 005 §5 Phase 1 exit criterion:
// "concurrent transition tests prove no lost update").
func TestCASNoLostUpdate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	pid := domain.ID("proj_c")
	taskID := domain.ID("task_c")

	if err := s.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: pid, Name: "P", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		return tx.CreateTask(ctx, domain.Task{ID: taskID, ProjectID: pid, Title: "c", Status: domain.TaskStatusTriage,
			CreatedAt: now, UpdatedAt: now, Version: 1})
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const goroutines = 10
	var successes, conflicts int64
	var wg sync.WaitGroup
	wg.Add(goroutines)
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			<-start
			err := s.Atomic(ctx, func(tx ports.Tx) error {
				// Every goroutine uses the SAME stale fromVersion (1). Only one
				// can advance it to 2; the rest must conflict.
				return tx.UpdateTaskStatus(ctx, taskID, 1, domain.TaskStatusReady, time.Now().UTC())
			})
			switch {
			case err == nil:
				atomic.AddInt64(&successes, 1)
			case errors.Is(err, ports.ErrVersionConflict):
				atomic.AddInt64(&conflicts, 1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if successes != 1 {
		t.Fatalf("expected exactly 1 CAS success, got %d (conflicts=%d)", successes, conflicts)
	}
	if conflicts != goroutines-1 {
		t.Fatalf("expected %d conflicts, got %d", goroutines-1, conflicts)
	}

	got, _ := s.GetTask(ctx, taskID)
	if got.Version != 2 || got.Status != domain.TaskStatusReady {
		t.Fatalf("final task version=%d status=%s, want version=2 status=ready", got.Version, got.Status)
	}
}

// TestCASNotFoundDistinguishesVersionConflict verifies the CAS error distinguishes
// "row missing" (ErrNotFound) from "stale version" (ErrVersionConflict).
func TestCASNotFoundDistinguishesVersionConflict(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	err := s.Atomic(ctx, func(tx ports.Tx) error {
		return tx.UpdateTaskStatus(ctx, "missing_task", 1, domain.TaskStatusReady, time.Now().UTC())
	})
	if !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing task, got %v", err)
	}
}

// TestAuditInsertOnly verifies the database triggers reject UPDATE and DELETE on
// the audit ledger (ADR-009 §Audit Integrity, insert-only at DB level).
func TestAuditInsertOnly(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	pid := domain.ID("proj_i")

	if err := s.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: pid, Name: "P", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: "a1", ProjectID: pid, Action: "x", CreatedAt: now})
		return err
	}); err != nil {
		t.Fatalf("seed audit: %v", err)
	}

	if _, err := s.db.ExecContext(ctx, `UPDATE audit SET detail = 'tampered' WHERE id = ?`, "a1"); err == nil {
		t.Fatal("expected UPDATE on audit to be rejected by trigger, got nil")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM audit WHERE id = ?`, "a1"); err == nil {
		t.Fatal("expected DELETE on audit to be rejected by trigger, got nil")
	}
}

// TestAuditHashChainVerify verifies the chain is intact after several appends,
// and that VerifyAudit detects tampering once the trigger guard is bypassed.
func TestAuditHashChainVerify(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	pid := domain.ID("proj_h")

	for i := 0; i < 5; i++ {
		if err := s.Atomic(ctx, func(tx ports.Tx) error {
			if i == 0 {
				if err := tx.CreateProject(ctx, domain.Project{ID: pid, Name: "P", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
					return err
				}
			}
			_, err := tx.AppendAudit(ctx, domain.AuditEvent{
				ID: domain.ID(fmt.Sprintf("a%d", i)), ProjectID: pid,
				Action: fmt.Sprintf("event.%d", i), Detail: fmt.Sprintf("detail %d", i), CreatedAt: now,
			})
			return err
		}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	if err := s.VerifyAudit(ctx); err != nil {
		t.Fatalf("VerifyAudit on intact chain: %v", err)
	}

	// Tamper: bypass the insert-only trigger, corrupt a hash, then verify the
	// detector reports a broken chain. (The trigger is a separate guard; this
	// exercises the hash-verification logic, ADR-009.)
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER audit_no_update`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE audit SET hash = 'deadbeef' WHERE id = ?`, "a2"); err != nil {
		t.Fatalf("tamper hash: %v", err)
	}
	if err := s.VerifyAudit(ctx); err == nil {
		t.Fatal("expected VerifyAudit to detect tampered hash, got nil")
	}
}

// TestAtomicRollbackOnFnError proves that when the use-case function returns an
// error, the entire transaction (state + audit) is rolled back.
func TestAtomicRollbackOnFnError(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	pid := domain.ID("proj_r")

	boomer := errors.New("boom")
	err := s.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: pid, Name: "P", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: "a1", ProjectID: pid, Action: "x", CreatedAt: now}); err != nil {
			return err
		}
		return boomer
	})
	if !errors.Is(err, boomer) {
		t.Fatalf("expected boom error, got %v", err)
	}

	// Neither the project nor the audit row should exist after rollback.
	if _, err := s.GetProject(ctx, pid); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("expected project rolled back (ErrNotFound), got %v", err)
	}
	events, _ := s.ReadAudit(ctx, pid)
	if len(events) != 0 {
		t.Fatalf("expected no audit events after rollback, got %d", len(events))
	}
}
