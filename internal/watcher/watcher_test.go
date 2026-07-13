package watcher

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config"
)

func TestHandleEventIgnoresNonYAML(t *testing.T) {
	deps := newTestDeps()
	path := writeTask(t, "TASK-001.txt", "TASK-001", "coder")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpCreate}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, nil)
}

func TestHandleEventIgnoresRemoveRename(t *testing.T) {
	for _, op := range []Op{OpRemove, OpRename} {
		t.Run(op.String(), func(t *testing.T) {
			deps := newTestDeps()
			path := writeTask(t, "TASK-001.yaml", "TASK-001", "coder")

			if err := HandleEvent(context.Background(), Event{Path: path, Op: op}, testConfig(), deps); err != nil {
				t.Fatalf("HandleEvent() error = %v", err)
			}

			deps.wantCalls(t, nil)
		})
	}
}

func TestHandleEventSkipsManualRole(t *testing.T) {
	deps := newTestDeps()
	path := writeTask(t, "TASK-001.yaml", "TASK-001", "human-review")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpCreate}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, nil)
}

func TestHandleEventSkipsLiveLock(t *testing.T) {
	deps := newTestDeps()
	deps.liveLocks["TASK-001"] = true
	path := writeTask(t, "TASK-001.yaml", "TASK-001", "coder")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpWrite}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, []string{"lock:TASK-001"})
}

func TestHandleEventSkipsUnchangedRole(t *testing.T) {
	deps := newTestDeps()
	deps.state["TASK-001"] = "coder"
	path := writeTask(t, "TASK-001.yaml", "TASK-001", "coder")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpWrite}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, []string{"lock:TASK-001", "get:TASK-001"})
}

func TestHandleEventDispatchesChangedRole(t *testing.T) {
	deps := newTestDeps()
	deps.state["TASK-001"] = "architect"
	path := writeTask(t, "TASK-001.yaml", "TASK-001", "coder")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpWrite}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, []string{"lock:TASK-001", "get:TASK-001", "set:TASK-001:coder", "dispatch:" + path})
	if deps.state["TASK-001"] != "coder" {
		t.Fatalf("state role = %q, want coder", deps.state["TASK-001"])
	}
}

func TestHandleEventEnsuresWorktreeBeforeInboxDispatch(t *testing.T) {
	deps := newTestDeps()
	path := writeTask(t, "TASK-001.yml", "TASK-001", "inbox")

	if err := HandleEvent(context.Background(), Event{Path: path, Op: OpCreate}, testConfig(), deps); err != nil {
		t.Fatalf("HandleEvent() error = %v", err)
	}

	deps.wantCalls(t, []string{"lock:TASK-001", "get:TASK-001", "worktree:" + path, "set:TASK-001:inbox", "dispatch:" + path})
}

func testConfig() *config.Config {
	return &config.Config{Pipeline: config.PipelineConfig{ManualRoles: []string{"human-review", "blocked", "archived"}}}
}

func writeTask(t *testing.T, name, id, role string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	content := "id: " + id + "\ncurrent_role: " + role + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write task: %v", err)
	}
	return path
}

type testDeps struct {
	liveLocks map[string]bool
	state     map[string]string
	calls     []string
}

func newTestDeps() *testDeps {
	return &testDeps{liveLocks: map[string]bool{}, state: map[string]string{}}
}

func (d *testDeps) Dispatch(_ context.Context, taskFile string) error {
	d.calls = append(d.calls, "dispatch:"+taskFile)
	return nil
}

func (d *testDeps) HasLiveLock(taskID string) (bool, error) {
	d.calls = append(d.calls, "lock:"+taskID)
	return d.liveLocks[taskID], nil
}

func (d *testDeps) EnsureInboxWorktree(taskFile string) error {
	d.calls = append(d.calls, "worktree:"+taskFile)
	return nil
}

func (d *testDeps) Get(taskID string) (string, bool, error) {
	d.calls = append(d.calls, "get:"+taskID)
	role, ok := d.state[taskID]
	return role, ok, nil
}

func (d *testDeps) Set(taskID, role string) error {
	d.calls = append(d.calls, "set:"+taskID+":"+role)
	d.state[taskID] = role
	return nil
}

func (d *testDeps) wantCalls(t *testing.T, want []string) {
	t.Helper()
	if !reflect.DeepEqual(d.calls, want) {
		t.Fatalf("calls = %#v, want %#v", d.calls, want)
	}
}
