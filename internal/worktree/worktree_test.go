package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config"
)

func TestCreateCreatesTaskBranchAndWorktree(t *testing.T) {
	repo := initTempRepo(t)
	worktreeRoot := filepath.Join(repo, ".worktrees")

	path, branch, err := Create("TASK-001", "main", worktreeRoot)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if branch != "task/TASK-001" {
		t.Fatalf("branch = %q, want %q", branch, "task/TASK-001")
	}
	if path != filepath.Join(worktreeRoot, "TASK-001") {
		t.Fatalf("path = %q, want %q", path, filepath.Join(worktreeRoot, "TASK-001"))
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("worktree path is not a directory: info=%v err=%v", info, err)
	}

	out := git(t, repo, "-C", path, "branch", "--show-current")
	if strings.TrimSpace(out) != branch {
		t.Fatalf("worktree branch = %q, want %q", strings.TrimSpace(out), branch)
	}
}

func TestCreateDoesNotOverwriteExistingWorktreeOrBranch(t *testing.T) {
	repo := initTempRepo(t)
	worktreeRoot := filepath.Join(repo, ".worktrees")

	if _, _, err := Create("TASK-002", "main", worktreeRoot); err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	if _, _, err := Create("TASK-002", "main", worktreeRoot); err == nil {
		t.Fatal("second Create() error = nil, want error")
	}

	path := filepath.Join(worktreeRoot, "TASK-003")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Create("TASK-003", "main", worktreeRoot); err == nil {
		t.Fatal("Create() with existing path error = nil, want error")
	}
}

func TestCopyDepsSymlinkCopyAndMissingGlob(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior differs on windows")
	}
	src := t.TempDir()
	dest := t.TempDir()

	if err := os.Mkdir(filepath.Join(src, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "node_modules", "pkg.txt"), []byte("pkg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".env"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "app.local.yaml"), []byte("local"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := CopyDeps(src, dest, config.DepConfig{
		Symlink: []string{"node_modules", "missing-*"},
		Copy:    []string{".env", "*.local.yaml", "missing-copy-*"},
	})
	if err != nil {
		t.Fatalf("CopyDeps() error = %v", err)
	}

	linkInfo, err := os.Lstat(filepath.Join(dest, "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("node_modules mode = %v, want symlink", linkInfo.Mode())
	}

	for _, name := range []string{".env", "app.local.yaml"} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Fatalf("copied dep %s missing: %v", name, err)
		}
	}
}

func TestRemoveRejectsUnsafeInputs(t *testing.T) {
	if err := Remove("", "task/TASK-001"); err == nil {
		t.Fatal("Remove() with empty path error = nil, want error")
	}
	if err := Remove(t.TempDir(), "main"); err == nil {
		t.Fatal("Remove() with non-task branch error = nil, want error")
	}
}

func initTempRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	repo := filepath.Join(root, "repo")

	git(t, root, "init", "--bare", origin)
	git(t, root, "clone", origin, repo)
	git(t, repo, "-C", repo, "config", "user.name", "Test User")
	git(t, repo, "-C", repo, "config", "user.email", "test@example.com")
	git(t, repo, "-C", repo, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "-C", repo, "add", "README.md")
	git(t, repo, "-C", repo, "commit", "-m", "init")
	git(t, repo, "-C", repo, "push", "-u", "origin", "main")

	return repo
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}
