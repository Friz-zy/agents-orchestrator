package worktree

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/config"
)

// Create creates a task branch and a git worktree rooted at worktreeRoot/taskID.
func Create(taskID, baseBranch, worktreeRoot string) (path, branch string, err error) {
	return CreateWithBranch(taskID, baseBranch, worktreeRoot, "task/"+taskID)
}

// CreateWithBranch creates a worktree with a custom branch name.
func CreateWithBranch(taskID, baseBranch, worktreeRoot, branchName string) (path, branch string, err error) {
	if taskID == "" {
		return "", "", errors.New("task id is empty")
	}
	if baseBranch == "" {
		return "", "", errors.New("base branch is empty")
	}
	if worktreeRoot == "" {
		return "", "", errors.New("worktree root is empty")
	}
	if branchName == "" {
		branchName = "task/" + taskID
	}

	path = filepath.Join(worktreeRoot, taskID)
	branch = branchName
	repoRoot := repoRootFromWorktreeRoot(worktreeRoot)

	if _, statErr := os.Stat(path); statErr == nil {
		return "", "", fmt.Errorf("worktree path already exists: %s", path)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", "", statErr
	}
	if err := branchExists(repoRoot, branch); err != nil {
		return "", "", err
	}

	if err := runGit(repoRoot, "fetch", "origin", baseBranch); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(worktreeRoot, 0o755); err != nil {
		return "", "", err
	}
	if err := runGit(repoRoot, "worktree", "add", path, "-b", branch, "origin/"+baseBranch); err != nil {
		return "", "", err
	}

	return path, branch, nil
}

// Remove removes a task worktree and deletes its task/* branch.
func Remove(worktreePath, branch string) error {
	if worktreePath == "" {
		return errors.New("worktree path is empty")
	}
	if !strings.HasPrefix(branch, "task/") || branch == "task/" {
		return fmt.Errorf("refusing to remove non-task branch: %s", branch)
	}

	repoRoot := repoRootFromWorktreePath(worktreePath)
	if err := runGit(repoRoot, "worktree", "remove", worktreePath); err != nil {
		return err
	}
	return runGit(repoRoot, "branch", "-d", branch)
}

// CopyDeps symlinks and copies dependency paths from src into dest.
func CopyDeps(src, dest string, deps config.DepConfig) error {
	if src == "" {
		return errors.New("source path is empty")
	}
	if dest == "" {
		return errors.New("destination path is empty")
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}

	for _, pattern := range deps.Symlink {
		matches, err := filepath.Glob(filepath.Join(src, pattern))
		if err != nil {
			return err
		}
		for _, match := range matches {
			abs, err := filepath.Abs(match)
			if err != nil {
				return err
			}
			link := filepath.Join(dest, filepath.Base(match))
			if err := os.RemoveAll(link); err != nil {
				return err
			}
			if err := os.Symlink(abs, link); err != nil {
				return err
			}
		}
	}

	for _, pattern := range deps.Copy {
		matches, err := filepath.Glob(filepath.Join(src, pattern))
		if err != nil {
			return err
		}
		for _, match := range matches {
			if err := copyPath(match, filepath.Join(dest, filepath.Base(match))); err != nil {
				return err
			}
		}
	}

	return nil
}

func branchExists(repoRoot, branch string) error {
	cmd := exec.Command("git", "-C", repoRoot, "rev-parse", "--verify", "refs/heads/"+branch)
	if err := cmd.Run(); err == nil {
		return fmt.Errorf("branch already exists: %s", branch)
	} else if _, ok := err.(*exec.ExitError); ok {
		return nil
	} else {
		return err
	}
}

func copyPath(src, dest string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	if info.IsDir() {
		return copyDir(src, dest, info.Mode())
	}
	return copyFile(src, dest, info.Mode())
}

func copyDir(src, dest string, mode os.FileMode) error {
	if err := os.MkdirAll(dest, mode); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := copyPath(filepath.Join(src, entry.Name()), filepath.Join(dest, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func repoRootFromWorktreeRoot(worktreeRoot string) string {
	if filepath.Base(worktreeRoot) == ".worktrees" {
		return filepath.Dir(worktreeRoot)
	}
	return "."
}

func repoRootFromWorktreePath(worktreePath string) string {
	root := filepath.Dir(worktreePath)
	if filepath.Base(root) == ".worktrees" {
		return filepath.Dir(root)
	}
	return "."
}

func runGit(repoRoot string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
