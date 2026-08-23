package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// CreateTask creates a durable work item in the triage state (plan 005 §5
// Phase 1.2). The task and a project-scoped audit event commit atomically.
type CreateTask struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock
}

// NewCreateTask composes the use case.
func NewCreateTask(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *CreateTask {
	return &CreateTask{store: store, ids: ids, clock: clock}
}

// CreateTaskInput is the command payload.
type CreateTaskInput struct {
	ProjectID   domain.ID
	Title       string
	Description string
	CreatedBy   string
}

// Execute validates the project exists, then persists the task at triage.
func (uc *CreateTask) Execute(ctx context.Context, in CreateTaskInput) (domain.Task, error) {
	now := uc.clock.Now()
	tid, err := uc.ids.New()
	if err != nil {
		return domain.Task{}, fmt.Errorf("create task: %w", err)
	}
	auditID, err := uc.ids.New()
	if err != nil {
		return domain.Task{}, fmt.Errorf("create task: audit id: %w", err)
	}

	task := domain.Task{
		ID:          domain.ID("task_" + string(tid)),
		ProjectID:   in.ProjectID,
		Title:       strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description),
		Status:      domain.TaskStatusTriage,
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
		Version:     1,
	}
	if err := domain.ValidateTask(task); err != nil {
		return domain.Task{}, fmt.Errorf("create task: %w", err)
	}

	var created domain.Task
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		// Verify the project exists before attaching a task to it.
		if _, err := tx.GetProject(ctx, in.ProjectID); err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("create task: %w", ErrProjectNotFound)
			}
			return fmt.Errorf("create task: %w", err)
		}
		if err := tx.CreateTask(ctx, task); err != nil {
			return err
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        auditID,
			ProjectID: in.ProjectID,
			TaskID:    &task.ID,
			Actor:     in.CreatedBy,
			Action:    "task.created",
			Detail:    auditDetail("created task %q in triage", task.Title),
			CreatedAt: now,
		}); err != nil {
			return err
		}
		created = task
		return nil
	})
	if err != nil {
		return domain.Task{}, err
	}
	return created, nil
}

// TransitionTask applies a validated task state transition with compare-and-set
// and a project-scoped audit event (plan 005 §5 Phase 1.4). An invalid edge is
// rejected by the domain before any mutation; a concurrent writer that advanced
// the version first surfaces as ports.ErrVersionConflict (no lost update).
type TransitionTask struct {
	store ports.Store
	clock ports.Clock
	ids   ports.IDGenerator
}

// NewTransitionTask composes the use case.
func NewTransitionTask(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *TransitionTask {
	return &TransitionTask{store: store, clock: clock, ids: ids}
}

// TransitionTaskInput is the command payload.
type TransitionTaskInput struct {
	TaskID domain.ID
	To     domain.TaskStatus
	Actor  string
}

// Execute reads the task, validates the transition via the domain, performs a
// CAS update and appends an audit event — all in one transaction.
func (uc *TransitionTask) Execute(ctx context.Context, in TransitionTaskInput) (domain.Task, error) {
	now := uc.clock.Now()
	auditID, err := uc.ids.New()
	if err != nil {
		return domain.Task{}, fmt.Errorf("transition task: audit id: %w", err)
	}

	var updated domain.Task
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		task, err := tx.GetTask(ctx, in.TaskID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("transition task: %w", ErrTaskNotFound)
			}
			return fmt.Errorf("transition task: %w", err)
		}
		from := task.Status
		// A no-op transition (to the current status) is rejected rather than
		// recorded: it would create version/audit noise without changing state.
		if from == in.To {
			return fmt.Errorf("transition task: already in status %s", from)
		}
		// Domain transition check: rejects invalid edges (plan 005 §5 Phase 1
		// exit criterion: all invalid state transitions are rejected).
		if err := domain.TransitionTask(&task, in.To); err != nil {
			return err
		}
		// CAS update with the version we read inside this transaction.
		if err := tx.UpdateTaskStatus(ctx, in.TaskID, task.Version, in.To, now); err != nil {
			return err
		}
		task.Status = in.To
		task.Version++
		task.UpdatedAt = now
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        auditID,
			ProjectID: task.ProjectID,
			TaskID:    &task.ID,
			Actor:     in.Actor,
			Action:    "task.transitioned",
			Detail:    auditDetail("task status %s -> %s", from, in.To),
			CreatedAt: now,
		}); err != nil {
			return err
		}
		updated = task
		return nil
	})
	if err != nil {
		return domain.Task{}, err
	}
	return updated, nil
}

// GetTask returns a task by id (read-only; no audit event).
type GetTask struct {
	store ports.Store
}

// NewGetTask composes the use case.
func NewGetTask(store ports.Store) *GetTask { return &GetTask{store: store} }

// Execute loads the task.
func (uc *GetTask) Execute(ctx context.Context, id domain.ID) (domain.Task, error) {
	t, err := uc.store.GetTask(ctx, id)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return domain.Task{}, ErrTaskNotFound
		}
		return domain.Task{}, err
	}
	return t, nil
}
