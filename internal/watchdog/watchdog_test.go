package watchdog

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/manifest"
	"github.com/rzv/agents-orchestrator/internal/runner"
)

func TestTickSkipsAliveAgents(t *testing.T) {
	store := newFakeTaskStore()
	locks := []runner.Lock{{TaskID: "TASK-001", Role: "coder", PID: 123}}
	lockStore := &fakeLockStore{locks: locks}

	err := Tick(context.Background(), Config{MaxRetries: 3}, Dependencies{
		Locks:    lockStore,
		Tasks:    store,
		Liveness: fakeLivenessChecker{alive: map[string]bool{"TASK-001": true}},
	})
	if err != nil {
		t.Fatalf("Tick returned error: %v", err)
	}

	if len(store.operations) != 0 {
		t.Fatalf("expected no task operations, got %v", store.operations)
	}
	if len(lockStore.removed) != 0 {
		t.Fatalf("expected no removed locks, got %v", lockStore.removed)
	}
}

func TestTickRemovesLockWhenTaskFileMissing(t *testing.T) {
	store := newFakeTaskStore()
	store.readErr[taskKey("coder", "TASK-001")] = os.ErrNotExist
	lockStore := &fakeLockStore{locks: []runner.Lock{{TaskID: "TASK-001", Role: "coder"}}}

	err := Tick(context.Background(), Config{MaxRetries: 3}, Dependencies{
		Locks:    lockStore,
		Tasks:    store,
		Liveness: fakeLivenessChecker{},
	})
	if err != nil {
		t.Fatalf("Tick returned error: %v", err)
	}

	assertOperations(t, lockStore.operations, []string{"remove:TASK-001"})
	assertOperations(t, store.operations, []string{"read:coder/TASK-001"})
}

func TestTickRetriesDeadAgentBelowMaxRetries(t *testing.T) {
	store := newFakeTaskStore()
	store.tasks[taskKey("coder", "TASK-001")] = &manifest.Task{
		ID:           "TASK-001",
		CurrentRole:  "coder",
		AssignedRole: "coder",
		RetryCount:   1,
	}
	lockStore := &fakeLockStore{locks: []runner.Lock{{TaskID: "TASK-001", Role: "coder"}}}

	err := Tick(context.Background(), Config{MaxRetries: 3}, Dependencies{
		Locks:    lockStore,
		Tasks:    store,
		Liveness: fakeLivenessChecker{},
	})
	if err != nil {
		t.Fatalf("Tick returned error: %v", err)
	}

	task := store.tasks[taskKey("coder", "TASK-001")]
	if task.RetryCount != 2 {
		t.Fatalf("expected retry count 2, got %d", task.RetryCount)
	}
	if task.AssignedRole != "" {
		t.Fatalf("expected assigned role cleared, got %q", task.AssignedRole)
	}
	assertOperations(t, store.operations, []string{"read:coder/TASK-001", "write:coder/TASK-001", "touch:coder/TASK-001"})
	assertOperations(t, lockStore.operations, []string{"remove:TASK-001"})
	assertOperations(t, append(store.operations[:2:2], append(lockStore.operations, store.operations[2:]...)...), []string{"read:coder/TASK-001", "write:coder/TASK-001", "remove:TASK-001", "touch:coder/TASK-001"})
}

func TestTickMovesToBlockedAtMaxRetries(t *testing.T) {
	store := newFakeTaskStore()
	store.tasks[taskKey("qa", "TASK-002")] = &manifest.Task{
		ID:           "TASK-002",
		CurrentRole:  "qa",
		AssignedRole: "qa",
		RetryCount:   3,
	}
	lockStore := &fakeLockStore{locks: []runner.Lock{{TaskID: "TASK-002", Role: "qa"}}}

	err := Tick(context.Background(), Config{MaxRetries: 3}, Dependencies{
		Locks:    lockStore,
		Tasks:    store,
		Liveness: fakeLivenessChecker{},
	})
	if err != nil {
		t.Fatalf("Tick returned error: %v", err)
	}

	task := store.blocked["TASK-002"]
	if task == nil {
		t.Fatal("expected task moved to blocked")
	}
	if task.BlockedReason == "" {
		t.Fatal("expected blocked reason set")
	}
	if task.BlockedAt != "qa" {
		t.Fatalf("expected blocked_at qa, got %q", task.BlockedAt)
	}
	if task.ReturnTo != "qa" {
		t.Fatalf("expected return_to qa, got %q", task.ReturnTo)
	}
	assertOperations(t, store.operations, []string{"read:qa/TASK-002", "move-blocked:qa/TASK-002"})
	assertOperations(t, lockStore.operations, []string{"remove:TASK-002"})
}

func TestTickContinuesAfterMalformedAndMissingTask(t *testing.T) {
	store := newFakeTaskStore()
	store.readErr[taskKey("coder", "TASK-BAD")] = errors.New("parse task: invalid yaml")
	store.readErr[taskKey("coder", "TASK-MISSING")] = os.ErrNotExist
	store.tasks[taskKey("qa", "TASK-NEXT")] = &manifest.Task{ID: "TASK-NEXT", CurrentRole: "qa"}
	lockStore := &fakeLockStore{locks: []runner.Lock{
		{TaskID: "TASK-BAD", Role: "coder"},
		{TaskID: "TASK-MISSING", Role: "coder"},
		{TaskID: "TASK-NEXT", Role: "qa"},
	}}

	err := Tick(context.Background(), Config{MaxRetries: 3}, Dependencies{
		Locks:    lockStore,
		Tasks:    store,
		Liveness: fakeLivenessChecker{},
	})
	if err == nil {
		t.Fatal("expected malformed task error")
	}

	if got := store.tasks[taskKey("qa", "TASK-NEXT")].RetryCount; got != 1 {
		t.Fatalf("expected next lock processed with retry count 1, got %d", got)
	}
	assertOperations(t, store.operations, []string{
		"read:coder/TASK-BAD",
		"read:coder/TASK-MISSING",
		"read:qa/TASK-NEXT",
		"write:qa/TASK-NEXT",
		"touch:qa/TASK-NEXT",
	})
	assertOperations(t, lockStore.operations, []string{"remove:TASK-MISSING", "remove:TASK-NEXT"})
}

type fakeLockStore struct {
	locks      []runner.Lock
	removed    []runner.Lock
	operations []string
}

func (s *fakeLockStore) List() ([]runner.Lock, error) {
	return append([]runner.Lock(nil), s.locks...), nil
}

func (s *fakeLockStore) Remove(lock runner.Lock) error {
	s.removed = append(s.removed, lock)
	s.operations = append(s.operations, "remove:"+lock.TaskID)
	return nil
}

type fakeTaskStore struct {
	tasks      map[string]*manifest.Task
	blocked    map[string]*manifest.Task
	readErr    map[string]error
	operations []string
}

func newFakeTaskStore() *fakeTaskStore {
	return &fakeTaskStore{
		tasks:   map[string]*manifest.Task{},
		blocked: map[string]*manifest.Task{},
		readErr: map[string]error{},
	}
}

func (s *fakeTaskStore) Read(lock runner.Lock) (*manifest.Task, error) {
	key := taskKey(lock.Role, lock.TaskID)
	s.operations = append(s.operations, "read:"+key)
	if err := s.readErr[key]; err != nil {
		return nil, err
	}
	task := s.tasks[key]
	if task == nil {
		return nil, os.ErrNotExist
	}
	copy := *task
	return &copy, nil
}

func (s *fakeTaskStore) Write(lock runner.Lock, task *manifest.Task) error {
	key := taskKey(lock.Role, lock.TaskID)
	s.operations = append(s.operations, "write:"+key)
	copy := *task
	s.tasks[key] = &copy
	return nil
}

func (s *fakeTaskStore) Touch(lock runner.Lock) error {
	s.operations = append(s.operations, "touch:"+taskKey(lock.Role, lock.TaskID))
	return nil
}

func (s *fakeTaskStore) MoveToBlocked(lock runner.Lock, task *manifest.Task) error {
	key := taskKey(lock.Role, lock.TaskID)
	s.operations = append(s.operations, "move-blocked:"+key)
	delete(s.tasks, key)
	copy := *task
	s.blocked[lock.TaskID] = &copy
	return nil
}

type fakeLivenessChecker struct {
	alive map[string]bool
}

func (c fakeLivenessChecker) IsAlive(lock runner.Lock) bool {
	return c.alive[lock.TaskID]
}

func taskKey(role, taskID string) string {
	return role + "/" + taskID
}

func assertOperations(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("operations mismatch\ngot:  %v\nwant: %v", got, want)
	}
}
