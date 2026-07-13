package watcher

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/manifest"
)

type Op uint8

const (
	OpCreate Op = iota + 1
	OpWrite
	OpRemove
	OpRename
	OpChmod
)

func (op Op) String() string {
	switch op {
	case OpCreate:
		return "create"
	case OpWrite:
		return "write"
	case OpRemove:
		return "remove"
	case OpRename:
		return "rename"
	case OpChmod:
		return "chmod"
	default:
		return "unknown"
	}
}

type Event struct {
	Path string
	Op   Op
}

type Dispatcher interface {
	Dispatch(ctx context.Context, taskFile string) error
}

type LockChecker interface {
	HasLiveLock(taskID string) (bool, error)
}

type WorktreeInitializer interface {
	EnsureInboxWorktree(taskFile string) error
}

type StateStore interface {
	Get(taskID string) (role string, ok bool, err error)
	Set(taskID, role string) error
}

type Dependencies interface {
	Dispatcher
	LockChecker
	WorktreeInitializer
	StateStore
}

func HandleEvent(ctx context.Context, event Event, cfg *config.Config, deps Dependencies) error {
	if !isYAML(event.Path) || !isDispatchOp(event.Op) {
		return nil
	}
	if cfg == nil {
		return errors.New("config is required")
	}
	if deps == nil {
		return errors.New("dependencies are required")
	}

	task, err := manifest.Read(event.Path)
	if err != nil {
		return err
	}
	if isManualRole(task.CurrentRole, cfg.Pipeline.ManualRoles) {
		return nil
	}

	live, err := deps.HasLiveLock(task.ID)
	if err != nil {
		return err
	}
	if live {
		return nil
	}

	lastRole, ok, err := deps.Get(task.ID)
	if err != nil {
		return err
	}
	if ok && lastRole == task.CurrentRole {
		return nil
	}

	if task.CurrentRole == "inbox" {
		if err := deps.EnsureInboxWorktree(event.Path); err != nil {
			return err
		}
	}
	if err := deps.Set(task.ID, task.CurrentRole); err != nil {
		return err
	}
	return deps.Dispatch(ctx, event.Path)
}

func isDispatchOp(op Op) bool {
	return op == OpCreate || op == OpWrite
}

func isYAML(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		return true
	default:
		return false
	}
}

func isManualRole(role string, manualRoles []string) bool {
	for _, manualRole := range manualRoles {
		if role == manualRole {
			return true
		}
	}
	return false
}
