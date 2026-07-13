package tasksbranch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/manifest"
)

// Config aliases the shared tasks_branch configuration for callers that prefer
// package-local naming.
type Config = config.TasksBranchConfig

// Init creates the dedicated tasks branch worktree and an initial empty commit.
func Init(repoRoot string, cfg config.TasksBranchConfig) error {
	cfg = withDefaults(cfg)
	worktree := resolvePath(repoRoot, cfg.Worktree)

	if isGitWorktree(worktree) {
		return nil
	}
	if _, err := os.Stat(worktree); err == nil {
		return fmt.Errorf("tasks worktree exists but is not a git worktree: %s", worktree)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat tasks worktree: %w", err)
	}

	if err := runGit(repoRoot, "worktree", "add", "--detach", worktree); err != nil {
		return err
	}
	if err := runGit(worktree, "checkout", "--orphan", cfg.Branch); err != nil {
		return err
	}
	if err := runGit(worktree, "rm", "-rf", "."); err != nil {
		return err
	}
	if err := runGit(worktree, "commit", "--allow-empty", "-m", "init tasks branch"); err != nil {
		return err
	}
	if cfg.AutoPush != nil && *cfg.AutoPush {
		if err := runGit(worktree, "push", "-u", "origin", cfg.Branch); err != nil {
			return err
		}
	}
	return nil
}

// Commit copies task YAML into the tasks worktree and commits the resulting state.
func Commit(taskFile string, task *manifest.Task, cfg config.TasksBranchConfig) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	cfg = withDefaults(cfg)
	repoRoot, err := gitOutput(filepath.Dir(taskFile), "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	worktree := resolvePath(repoRoot, cfg.Worktree)
	if !isGitWorktree(worktree) {
		return fmt.Errorf("tasks worktree is not initialized: %s", worktree)
	}

	dest := filepath.Join(worktree, task.ID+".yaml")
	if err := manifest.Write(task, dest); err != nil {
		return fmt.Errorf("write tasks branch manifest: %w", err)
	}
	if cfg.AutoCommit == nil || !*cfg.AutoCommit {
		return nil
	}
	if err := runGit(worktree, "add", filepath.Base(dest)); err != nil {
		return err
	}
	status, err := gitOutput(worktree, "status", "--porcelain", "--", filepath.Base(dest))
	if err != nil {
		return err
	}
	if status == "" {
		return nil
	}
	if err := runGit(worktree, "commit", "-m", commitMessage(task, cfg.CommitMessage)); err != nil {
		return err
	}
	if cfg.AutoPush != nil && *cfg.AutoPush {
		if err := runGit(worktree, "push", "origin", cfg.Branch); err != nil {
			return err
		}
	}
	return nil
}

func withDefaults(cfg config.TasksBranchConfig) config.TasksBranchConfig {
	if cfg.Branch == "" {
		cfg.Branch = "tasks"
	}
	if cfg.Worktree == "" {
		cfg.Worktree = ".tasks"
	}
	if cfg.CommitMessage == "" {
		cfg.CommitMessage = "task({id}): {current_role} [{status}]"
	}
	return cfg
}

func commitMessage(task *manifest.Task, tmpl string) string {
	status := "completed"
	if len(task.History) > 0 && task.History[len(task.History)-1].Status != "" {
		status = task.History[len(task.History)-1].Status
	}
	msg := strings.ReplaceAll(tmpl, "{id}", task.ID)
	msg = strings.ReplaceAll(msg, "{current_role}", task.CurrentRole)
	msg = strings.ReplaceAll(msg, "{status}", status)
	return msg
}

func resolvePath(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, path)
}

func isGitWorktree(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	_, err := gitOutput(path, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

func runGit(dir string, args ...string) error {
	_, err := gitOutput(dir, args...)
	return err
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out)), nil
}
