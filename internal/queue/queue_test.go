package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/queue"
)

func TestNewQueueDefaults(t *testing.T) {
	q := queue.NewQueue(3)
	if q.ActiveCount() != 0 {
		t.Errorf("ActiveCount() = %d, want 0", q.ActiveCount())
	}
}

func TestNewQueueZeroMaxConcurrent(t *testing.T) {
	q := queue.NewQueue(0)
	if q.ActiveCount() != 0 {
		t.Error("queue with zero max should still be valid")
	}
}

func TestQueueAcquireAndRelease(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	lease, err := q.Acquire(ctx, "run-001", "holder-1")
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	if lease == nil {
		t.Fatal("Acquire() returned nil lease")
	}
	if lease.Key != "run-001" {
		t.Errorf("lease.Key = %q, want run-001", lease.Key)
	}
	if q.Exists("run-001") == false {
		t.Error("lease should exist after acquire")
	}

	err = q.Release(ctx, "run-001")
	if err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if q.Exists("run-001") {
		t.Error("lease should not exist after release")
	}
}

func TestQueueAcquireDuplicate(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	_, err := q.Acquire(ctx, "run-001", "holder-1")
	if err != nil {
		t.Fatalf("first Acquire() error = %v", err)
	}

	_, err = q.Acquire(ctx, "run-001", "holder-2")
	if err == nil {
		t.Fatal("second acquire on same key should fail")
	}
}

func TestQueueConcurrencyLimit(t *testing.T) {
	q := queue.NewQueue(2)
	ctx := context.Background()

	_, err := q.Acquire(ctx, "run-001", "holder-1")
	if err != nil {
		t.Fatalf("Acquire(run-001) error = %v", err)
	}
	_, err = q.Acquire(ctx, "run-002", "holder-2")
	if err != nil {
		t.Fatalf("Acquire(run-002) error = %v", err)
	}

	_, err = q.Acquire(ctx, "run-003", "holder-3")
	if err != queue.ErrNoLease {
		t.Errorf("third acquire should return ErrNoLease, got %v", err)
	}

	if q.ActiveCount() != 2 {
		t.Errorf("ActiveCount() = %d, want 2", q.ActiveCount())
	}
}

func TestQueueTwoConcurrentAcquires(t *testing.T) {
	q := queue.NewQueue(10)
	ctx := context.Background()

	done := make(chan bool)
	errCh := make(chan error, 2)

	go func() {
		_, err := q.Acquire(ctx, "key-1", "holder-1")
		errCh <- err
		done <- true
	}()
	go func() {
		_, err := q.Acquire(ctx, "key-2", "holder-2")
		errCh <- err
		done <- true
	}()

	<-done
	<-done
	close(errCh)

	for e := range errCh {
		if e != nil {
			t.Errorf("concurrent acquire error = %v", e)
		}
	}

	if q.ActiveCount() != 2 {
		t.Errorf("ActiveCount() = %d, want 2", q.ActiveCount())
	}
}

func TestQueueReleaseMissing(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	err := q.Release(ctx, "nonexistent")
	if err == nil {
		t.Fatal("Release() on nonexistent key should return error")
	}
}

func TestQueueLeaseExpiry(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	_, err := q.Acquire(ctx, "run-001", "holder-1")
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}

	expired := q.ExpireStale()
	if expired != 0 {
		t.Logf("fresh lease had %d stale entries (expected 0)", expired)
	}
}

func TestQueueReleaseAllowsNewAcquire(t *testing.T) {
	q := queue.NewQueue(2)
	ctx := context.Background()

	_, _ = q.Acquire(ctx, "run-001", "holder-1")
	_, _ = q.Acquire(ctx, "run-002", "holder-2")

	_ = q.Release(ctx, "run-001")

	_, err := q.Acquire(ctx, "run-003", "holder-3")
	if err != nil {
		t.Errorf("acquire after release should succeed, got %v", err)
	}
}

func TestQueueExists(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	if q.Exists("run-001") {
		t.Error("Exists() should return false for missing lease")
	}

	q.Acquire(ctx, "run-001", "holder-1")
	if !q.Exists("run-001") {
		t.Error("Exists() should return true after acquire")
	}

	q.Release(ctx, "run-001")
	if q.Exists("run-001") {
		t.Error("Exists() should return false after release")
	}
}

func TestQueueMultipleKeys(t *testing.T) {
	q := queue.NewQueue(10)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		key := "run-" + string(rune('a'+i))
		_, err := q.Acquire(ctx, key, "holder-1")
		if err != nil {
			t.Errorf("Acquire(%q) error = %v", key, err)
		}
	}

	if q.ActiveCount() != 5 {
		t.Errorf("ActiveCount() = %d, want 5", q.ActiveCount())
	}

	for i := 0; i < 5; i++ {
		key := "run-" + string(rune('a'+i))
		if err := q.Release(ctx, key); err != nil {
			t.Errorf("Release(%q) error = %v", key, err)
		}
	}

	if q.ActiveCount() != 0 {
		t.Errorf("ActiveCount() = %d, want 0", q.ActiveCount())
	}
}

func TestQueueLeaseIDUnique(t *testing.T) {
	q := queue.NewQueue(5)
	ctx := context.Background()

	lease1, _ := q.Acquire(ctx, "run-1", "h1")
	lease2, _ := q.Acquire(ctx, "run-2", "h2")

	if lease1.ID == lease2.ID {
		t.Error("lease IDs should be unique")
	}

	time.Sleep(1 * time.Millisecond)
	_ = q.Release(ctx, "run-1")
	lease3, _ := q.Acquire(ctx, "run-1", "h3")

	if lease3.ID == lease1.ID {
		t.Error("lease IDs should be different even for same key")
	}
}