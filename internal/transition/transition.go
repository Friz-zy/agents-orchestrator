package transition

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rzv/agents-orchestrator/internal/manifest"
)

const HumanReviewRole = "human-review"

type Committer interface {
	Commit(taskFile string, task *manifest.Task) error
}

type MoveOptions struct {
	Committer Committer
}

func Next(task *manifest.Task, pipeline []string, manualRoles []string) (string, bool, error) {
	if task == nil {
		return "", false, errors.New("task is required")
	}

	current := -1
	for i, role := range pipeline {
		if role == task.CurrentRole {
			current = i
			break
		}
	}
	if current == -1 {
		return "", false, fmt.Errorf("current role %q is not in pipeline", task.CurrentRole)
	}

	skipped := make(map[string]bool, len(task.SkipRoles))
	for _, role := range task.SkipRoles {
		skipped[role] = true
	}

	for _, role := range pipeline[current+1:] {
		if skipped[role] {
			continue
		}
		if role == HumanReviewRole && !NeedsHumanReview(task) {
			continue
		}
		return role, true, nil
	}

	return "", false, nil
}

func NeedsHumanReview(task *manifest.Task) bool {
	if task == nil {
		return false
	}
	return task.RequiresHumanReview
}

func Move(src, dst string, task *manifest.Task, toRole, note string) error {
	return move(src, dst, task, toRole, note, MoveOptions{})
}

func MoveWithCommit(src, dst string, task *manifest.Task, toRole, note string, options MoveOptions) error {
	return move(src, dst, task, toRole, note, options)
}

func move(src, dst string, task *manifest.Task, toRole, note string, options MoveOptions) error {
	if src == "" || dst == "" {
		return errors.New("source and destination paths are required")
	}
	if task == nil {
		return errors.New("task is required")
	}
	if toRole == "" {
		return errors.New("destination role is required")
	}

	fromRole := task.CurrentRole
	task.CurrentRole = toRole
	manifest.AppendHistory(task, manifest.HistoryEntry{
		Role:      fromRole,
		Status:    "completed",
		Timestamp: time.Now().UTC(),
		Note:      note,
	})

	tmp, err := os.CreateTemp(filepath.Dir(src), ".transition-*.yaml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		return err
	}
	defer os.Remove(tmpName)

	if err := manifest.Write(task, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, src); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	if options.Committer != nil {
		if err := options.Committer.Commit(dst, task); err != nil {
			return fmt.Errorf("commit moved task %q: %w", dst, err)
		}
	}
	return nil
}
