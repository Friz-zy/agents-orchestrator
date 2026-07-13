package transition

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/manifest"
)

type recordingCommitter struct {
	called bool
	path   string
	task   *manifest.Task
	err    error
}

func (c *recordingCommitter) Commit(taskFile string, task *manifest.Task) error {
	c.called = true
	c.path = taskFile
	c.task = task
	return c.err
}

func TestNextFromInbox(t *testing.T) {
	task := &manifest.Task{CurrentRole: "inbox"}
	pipeline := []string{"inbox", "architect", "coder", "done"}

	next, ok, err := Next(task, pipeline, nil)

	if err != nil {
		t.Fatalf("Next returned error: %v", err)
	}
	if !ok {
		t.Fatal("Next returned ok=false")
	}
	if next != "architect" {
		t.Fatalf("next role = %q, want architect", next)
	}
}

func TestNextSkipsRoles(t *testing.T) {
	task := &manifest.Task{CurrentRole: "architect", SkipRoles: []string{"coder"}}
	pipeline := []string{"inbox", "architect", "coder", "qa", "done"}

	next, ok, err := Next(task, pipeline, nil)

	if err != nil {
		t.Fatalf("Next returned error: %v", err)
	}
	if !ok {
		t.Fatal("Next returned ok=false")
	}
	if next != "qa" {
		t.Fatalf("next role = %q, want qa", next)
	}
}

func TestNextSkipsHumanReviewWhenNotRequired(t *testing.T) {
	task := &manifest.Task{CurrentRole: "qa", RequiresHumanReview: false}
	pipeline := []string{"inbox", "qa", "human-review", "merge", "done"}

	next, ok, err := Next(task, pipeline, nil)

	if err != nil {
		t.Fatalf("Next returned error: %v", err)
	}
	if !ok {
		t.Fatal("Next returned ok=false")
	}
	if next != "merge" {
		t.Fatalf("next role = %q, want merge", next)
	}
}

func TestNeedsHumanReview(t *testing.T) {
	if NeedsHumanReview(&manifest.Task{RequiresHumanReview: false}) {
		t.Fatal("NeedsHumanReview returned true for false flag")
	}
	if !NeedsHumanReview(&manifest.Task{RequiresHumanReview: true}) {
		t.Fatal("NeedsHumanReview returned false for true flag")
	}
}

func TestNextEndsAtDone(t *testing.T) {
	task := &manifest.Task{CurrentRole: "done"}
	pipeline := []string{"inbox", "coder", "done"}

	next, ok, err := Next(task, pipeline, nil)

	if err != nil {
		t.Fatalf("Next returned error: %v", err)
	}
	if ok {
		t.Fatalf("Next returned ok=true at done with next role %q", next)
	}
}

func TestNextErrorsWhenCurrentRoleNotInPipeline(t *testing.T) {
	task := &manifest.Task{CurrentRole: "missing"}
	pipeline := []string{"inbox", "coder", "done"}

	_, _, err := Next(task, pipeline, nil)

	if err == nil {
		t.Fatal("Next returned nil error")
	}
}

func TestMoveRenamesAndUpdatesCurrentRoleAndHistory(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "inbox")
	dstDir := filepath.Join(dir, "coder")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(srcDir, "TASK-001.yaml")
	dst := filepath.Join(dstDir, "TASK-001.yaml")
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "inbox"}
	if err := manifest.Write(task, src); err != nil {
		t.Fatal(err)
	}

	err := Move(src, dst, task, "coder", "ready for implementation")

	if err != nil {
		t.Fatalf("Move returned error: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists or unexpected stat error: %v", err)
	}
	updated, err := manifest.Read(dst)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CurrentRole != "coder" {
		t.Fatalf("current_role = %q, want coder", updated.CurrentRole)
	}
	if len(updated.History) != 1 {
		t.Fatalf("len(history) = %d, want 1", len(updated.History))
	}
	if updated.History[0].Role != "inbox" || updated.History[0].Status != "completed" || updated.History[0].Note != "ready for implementation" {
		t.Fatalf("history[0] = %#v", updated.History[0])
	}
}

func TestMoveWithCommitCallsCommitterAfterSuccessfulRename(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "inbox")
	dstDir := filepath.Join(dir, "coder")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(srcDir, "TASK-001.yaml")
	dst := filepath.Join(dstDir, "TASK-001.yaml")
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "inbox"}
	if err := manifest.Write(task, src); err != nil {
		t.Fatal(err)
	}
	committer := &recordingCommitter{}

	err := MoveWithCommit(src, dst, task, "coder", "ready", MoveOptions{Committer: committer})

	if err != nil {
		t.Fatalf("MoveWithCommit returned error: %v", err)
	}
	if !committer.called {
		t.Fatal("committer was not called")
	}
	if committer.path != dst {
		t.Fatalf("committer path = %q, want %q", committer.path, dst)
	}
	if committer.task != task {
		t.Fatal("committer received different task pointer")
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists or unexpected stat error: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("destination stat error: %v", err)
	}
}

func TestMoveWithCommitReturnsCommitErrorAfterFileMoved(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "inbox")
	dstDir := filepath.Join(dir, "coder")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(srcDir, "TASK-001.yaml")
	dst := filepath.Join(dstDir, "TASK-001.yaml")
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "inbox"}
	if err := manifest.Write(task, src); err != nil {
		t.Fatal(err)
	}
	commitErr := errors.New("commit failed")
	committer := &recordingCommitter{err: commitErr}

	err := MoveWithCommit(src, dst, task, "coder", "ready", MoveOptions{Committer: committer})

	if err == nil {
		t.Fatal("MoveWithCommit returned nil error")
	}
	if !errors.Is(err, commitErr) {
		t.Fatalf("error = %v, want wrapping commit error", err)
	}
	if !strings.Contains(err.Error(), dst) {
		t.Fatalf("error = %q, want destination path context", err.Error())
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists or unexpected stat error: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("destination stat error: %v", err)
	}
}

func TestMoveWithoutCommitterKeepsExistingBehavior(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "inbox")
	dstDir := filepath.Join(dir, "coder")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(srcDir, "TASK-001.yaml")
	dst := filepath.Join(dstDir, "TASK-001.yaml")
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "inbox"}
	if err := manifest.Write(task, src); err != nil {
		t.Fatal(err)
	}

	err := MoveWithCommit(src, dst, task, "coder", "ready", MoveOptions{})

	if err != nil {
		t.Fatalf("MoveWithCommit returned error: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists or unexpected stat error: %v", err)
	}
	updated, err := manifest.Read(dst)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CurrentRole != "coder" {
		t.Fatalf("current_role = %q, want coder", updated.CurrentRole)
	}
}
