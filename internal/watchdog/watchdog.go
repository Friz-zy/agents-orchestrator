package watchdog

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rzv/agents-orchestrator/internal/manifest"
	"github.com/rzv/agents-orchestrator/internal/runner"
)

const defaultMaxRetries = 3

type Config struct {
	MaxRetries int
}

type Dependencies struct {
	Locks    LockStore
	Tasks    TaskStore
	Liveness LivenessChecker
}

type LockStore interface {
	List() ([]runner.Lock, error)
	Remove(runner.Lock) error
}

type LivenessChecker interface {
	IsAlive(lock runner.Lock) bool
}

type TaskStore interface {
	Read(runner.Lock) (*manifest.Task, error)
	Write(runner.Lock, *manifest.Task) error
	Touch(runner.Lock) error
	MoveToBlocked(runner.Lock, *manifest.Task) error
}

func Tick(ctx context.Context, cfg Config, deps Dependencies) error {
	if deps.Locks == nil {
		return errors.New("lock store is required")
	}
	if deps.Tasks == nil {
		return errors.New("task store is required")
	}
	if deps.Liveness == nil {
		return errors.New("liveness checker is required")
	}

	locks, err := deps.Locks.List()
	if err != nil {
		return err
	}

	maxRetries := cfg.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultMaxRetries
	}

	var errs []error
	for _, lock := range locks {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}

		if deps.Liveness.IsAlive(lock) {
			continue
		}

		task, err := deps.Tasks.Read(lock)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if removeErr := deps.Locks.Remove(lock); removeErr != nil {
					errs = append(errs, fmt.Errorf("remove stale lock for %s: %w", lock.TaskID, removeErr))
				}
				continue
			}
			errs = append(errs, fmt.Errorf("read task %s: %w", lock.TaskID, err))
			continue
		}

		if task.RetryCount < maxRetries {
			task.RetryCount++
			task.AssignedRole = ""
			if err := deps.Tasks.Write(lock, task); err != nil {
				errs = append(errs, fmt.Errorf("write retry task %s: %w", lock.TaskID, err))
				continue
			}
			if err := deps.Locks.Remove(lock); err != nil {
				errs = append(errs, fmt.Errorf("remove retry lock for %s: %w", lock.TaskID, err))
				continue
			}
			if err := deps.Tasks.Touch(lock); err != nil {
				errs = append(errs, fmt.Errorf("touch retry task %s: %w", lock.TaskID, err))
			}
			continue
		}

		role := lock.Role
		if role == "" {
			role = task.CurrentRole
		}
		task.AssignedRole = ""
		task.BlockedReason = fmt.Sprintf("agent died after %d retries", maxRetries)
		task.BlockedAt = role
		task.ReturnTo = role
		if err := deps.Tasks.MoveToBlocked(lock, task); err != nil {
			errs = append(errs, fmt.Errorf("move task %s to blocked: %w", lock.TaskID, err))
			continue
		}
		if err := deps.Locks.Remove(lock); err != nil {
			errs = append(errs, fmt.Errorf("remove blocked lock for %s: %w", lock.TaskID, err))
		}
	}

	return errors.Join(errs...)
}
