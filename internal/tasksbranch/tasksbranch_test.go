package tasksbranch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/manifest"
)

func TestInitCreatesTasksWorktreeAndInitialCommit(t *testing.T) {
	repoRoot := newGitRepo(t)
	cfg := testConfig()

	if err := Init(repoRoot, cfg); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	configureLocalGitUser(t, filepath.Join(repoRoot, cfg.Worktree))

	if got := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "branch", "--show-current"); got != "tasks" {
		t.Fatalf("tasks worktree branch = %q, want tasks", got)
	}
	if got := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "log", "--format=%s", "-1"); got != "init tasks branch" {
		t.Fatalf("initial commit message = %q", got)
	}
}

func TestInitIsIdempotent(t *testing.T) {
	repoRoot := newGitRepo(t)
	cfg := testConfig()

	if err := Init(repoRoot, cfg); err != nil {
		t.Fatalf("first Init() error = %v", err)
	}
	configureLocalGitUser(t, filepath.Join(repoRoot, cfg.Worktree))
	firstHead := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "rev-parse", "HEAD")

	if err := Init(repoRoot, cfg); err != nil {
		t.Fatalf("second Init() error = %v", err)
	}
	secondHead := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "rev-parse", "HEAD")

	if secondHead != firstHead {
		t.Fatalf("Init() changed HEAD: first %s, second %s", firstHead, secondHead)
	}
}

func TestCommitCopiesYAMLAndCommitsWithoutPushWhenAutoPushFalse(t *testing.T) {
	repoRoot := newGitRepo(t)
	cfg := testConfig()
	taskFile := writeTaskFile(t, repoRoot, &manifest.Task{ID: "TASK-001", Title: "Implement feature", CurrentRole: "coder"})
	task := &manifest.Task{
		ID:          "TASK-001",
		Title:       "Implement feature",
		Type:        "feature",
		Priority:    "high",
		CreatedAt:   time.Date(2026, 5, 16, 10, 0, 0, 0, time.UTC),
		CurrentRole: "coder",
		History: []manifest.HistoryEntry{{
			Role:      "coder",
			Status:    "completed",
			Timestamp: time.Date(2026, 5, 16, 10, 5, 0, 0, time.UTC),
		}},
	}

	if err := Init(repoRoot, cfg); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	configureLocalGitUser(t, filepath.Join(repoRoot, cfg.Worktree))
	if err := Commit(taskFile, task, cfg); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	tasksWorktree := filepath.Join(repoRoot, cfg.Worktree)
	committedPath := filepath.Join(tasksWorktree, "TASK-001.yaml")
	if _, err := os.Stat(committedPath); err != nil {
		t.Fatalf("committed YAML missing: %v", err)
	}
	committed, err := manifest.Read(committedPath)
	if err != nil {
		t.Fatalf("read committed task: %v", err)
	}
	if committed.ID != task.ID || committed.CurrentRole != task.CurrentRole {
		t.Fatalf("committed task = %#v", committed)
	}
	if got := testGitOutput(t, tasksWorktree, "log", "--format=%s", "-1"); got != "task(TASK-001): coder [completed]" {
		t.Fatalf("commit message = %q", got)
	}
	if got := testGitOutput(t, tasksWorktree, "remote"); got != "" {
		t.Fatalf("unexpected remote configured/pushed: %q", got)
	}
}

func TestCommitNoChangesIsNotFatal(t *testing.T) {
	repoRoot := newGitRepo(t)
	cfg := testConfig()
	task := &manifest.Task{ID: "TASK-001", Title: "Implement feature", CurrentRole: "coder", History: []manifest.HistoryEntry{{Role: "coder", Status: "completed"}}}
	taskFile := writeTaskFile(t, repoRoot, task)

	if err := Init(repoRoot, cfg); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	configureLocalGitUser(t, filepath.Join(repoRoot, cfg.Worktree))
	if err := Commit(taskFile, task, cfg); err != nil {
		t.Fatalf("first Commit() error = %v", err)
	}
	head := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "rev-parse", "HEAD")

	if err := Commit(taskFile, task, cfg); err != nil {
		t.Fatalf("second Commit() error = %v", err)
	}
	if got := testGitOutput(t, filepath.Join(repoRoot, cfg.Worktree), "rev-parse", "HEAD"); got != head {
		t.Fatalf("no-change Commit() changed HEAD: %s != %s", got, head)
	}
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	repoRoot := t.TempDir()
	testRunGit(t, repoRoot, "init", "-b", "main")
	testRunGit(t, repoRoot, "config", "user.name", "Tasks Branch Test")
	testRunGit(t, repoRoot, "config", "user.email", "tasksbranch@example.test")
	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("test repo\n"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	testRunGit(t, repoRoot, "add", "README.md")
	testRunGit(t, repoRoot, "commit", "-m", "init repo")
	return repoRoot
}

func testConfig() config.TasksBranchConfig {
	ac := true
	ap := false
	return config.TasksBranchConfig{
		Branch:        "tasks",
		Worktree:      ".tasks",
		AutoCommit:    &ac,
		CommitMessage: "task({id}): {current_role} [{status}]",
		AutoPush:      &ap,
	}
}

func writeTaskFile(t *testing.T, repoRoot string, task *manifest.Task) string {
	t.Helper()
	dir := filepath.Join(repoRoot, ".agents", "tasks", task.CurrentRole)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir task dir: %v", err)
	}
	path := filepath.Join(dir, task.ID+".yaml")
	if err := manifest.Write(task, path); err != nil {
		t.Fatalf("write task: %v", err)
	}
	return path
}

func configureLocalGitUser(t *testing.T, worktree string) {
	t.Helper()
	testRunGit(t, worktree, "config", "user.name", "Tasks Branch Test")
	testRunGit(t, worktree, "config", "user.email", "tasksbranch@example.test")
}

func testGitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func testRunGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	_ = testGitOutput(t, dir, args...)
}
