package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Session lifecycle note (plan 005 §3.4, ADR-007): a session is a single
// execution attempt. In Phase 1 there is NO runner spawn: CreateSession records
// the intent and persists the session at status "queued" (the created->queued
// edge is valid and represents a queued intent awaiting a future runner). This
// keeps all Phase-1 sessions pre-launch while enabling the normative
// "queued -> canceled" cancel-before-launch transition and retry of a terminal
// (canceled) predecessor. Starting/running/succeeded/failed are reachable only
// by the Phase-2 runner and are not exercised here.

// CreateSession records a session intent: a queued session plus an immutable
// ExecutionSnapshot capturing the runner type and canonical resource ref. No
// runner is spawned (Phase 2). The session, snapshot and audit event commit
// atomically.
type CreateSession struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock
}

// NewCreateSession composes the use case.
func NewCreateSession(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *CreateSession {
	return &CreateSession{store: store, ids: ids, clock: clock}
}

// CreateSessionInput is the command payload.
type CreateSessionInput struct {
	TaskID     domain.ID
	RunnerType domain.RunnerType
	Actor      string
}

// CreateSessionResult is the command outcome.
type CreateSessionResult struct {
	Session  domain.Session
	Snapshot domain.ExecutionSnapshot
}

// Execute looks up the task and its project resource, then persists the session
// at "queued" with an immutable snapshot and a project-scoped audit event.
func (uc *CreateSession) Execute(ctx context.Context, in CreateSessionInput) (CreateSessionResult, error) {
	now := uc.clock.Now()
	if in.RunnerType == "" {
		in.RunnerType = domain.RunnerTypeShell
	}
	sessID, err := uc.ids.New()
	if err != nil {
		return CreateSessionResult{}, fmt.Errorf("create session: %w", err)
	}
	snapID, err := uc.ids.New()
	if err != nil {
		return CreateSessionResult{}, fmt.Errorf("create session: snapshot id: %w", err)
	}
	auditID, err := uc.ids.New()
	if err != nil {
		return CreateSessionResult{}, fmt.Errorf("create session: audit id: %w", err)
	}

	var result CreateSessionResult
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		task, err := tx.GetTask(ctx, in.TaskID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("create session: %w", ErrTaskNotFound)
			}
			return fmt.Errorf("create session: %w", err)
		}

		// Capture the canonical resource ref into the immutable snapshot. The
		// first project resource is used; Phase 2+ adds explicit selection.
		resourceRef := ""
		resources, err := tx.ListResources(ctx, task.ProjectID)
		if err != nil {
			return fmt.Errorf("create session: list resources: %w", err)
		}
		if len(resources) > 0 {
			resourceRef = resources[0].URI
		}

		session := domain.Session{
			ID:         domain.ID("sess_" + string(sessID)),
			TaskID:     task.ID,
			ProjectID:  task.ProjectID,
			RunnerType: in.RunnerType,
			Status:     domain.SessionStatusQueued,
			CreatedBy:  in.Actor,
			CreatedAt:  now,
			UpdatedAt:  now,
			Version:    1,
		}
		if err := domain.ValidateSession(session); err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		snapshot := domain.ExecutionSnapshot{
			ID:          domain.ID("snap_" + string(snapID)),
			SessionID:   session.ID,
			RunnerType:  in.RunnerType,
			ResourceRef: resourceRef,
			CreatedAt:   now,
		}

		if err := tx.CreateSession(ctx, session); err != nil {
			return err
		}
		if err := tx.CreateSnapshot(ctx, snapshot); err != nil {
			return err
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        auditID,
			ProjectID: task.ProjectID,
			TaskID:    &task.ID,
			SessionID: &session.ID,
			Actor:     in.Actor,
			Action:    "session.created",
			Detail:    auditDetail("session queued (runner=%s) intent recorded; no spawn", in.RunnerType),
			CreatedAt: now,
		}); err != nil {
			return err
		}
		result.Session = session
		result.Snapshot = snapshot
		return nil
	})
	if err != nil {
		return CreateSessionResult{}, err
	}
	return result, nil
}

// CancelSession applies the normative pre/active-launch cancel transition to a
// session (waiting_approval|queued|starting|running -> canceled) with a CAS
// update and audit event. No runner is signalled in Phase 1; the durable state
// change is recorded so a future reconciler observes a terminal session.
type CancelSession struct {
	store   ports.Store
	ids     ports.IDGenerator
	clock   ports.Clock
	runners ports.RunnerResolver
}

// NewCancelSession composes the use case.
func NewCancelSession(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *CancelSession {
	return &CancelSession{store: store, ids: ids, clock: clock}
}

// NewCancelSessionWithRunner composes cancellation with process-group
// signaling resolved by the session's own runner type (ADR-014).
func NewCancelSessionWithRunner(store ports.Store, ids ports.IDGenerator, clock ports.Clock, runners ports.RunnerResolver) *CancelSession {
	return &CancelSession{store: store, ids: ids, clock: clock, runners: runners}
}

// CancelSessionInput is the command payload.
type CancelSessionInput struct {
	SessionID domain.ID
	Actor     string
}

// Execute validates the cancel edge and persists it atomically.
func (uc *CancelSession) Execute(ctx context.Context, in CancelSessionInput) (domain.Session, error) {
	now := uc.clock.Now()
	auditID, err := uc.ids.New()
	if err != nil {
		return domain.Session{}, fmt.Errorf("cancel session: audit id: %w", err)
	}

	// Persist terminal intent first so a concurrent runner waiter cannot publish
	// failed after cancellation. Process signaling follows from the persisted
	// runtime metadata and is idempotent for an already-exited group.
	before, err := uc.store.GetSession(ctx, in.SessionID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return domain.Session{}, ErrSessionNotFound
		}
		return domain.Session{}, err
	}
	profile := ""
	var snapshot domain.ExecutionSnapshot
	hasSnapshot := false
	mode := domain.ExecutionModeIsolated
	if loaded, snapshotErr := uc.store.GetSnapshot(ctx, in.SessionID); snapshotErr == nil {
		snapshot = loaded
		hasSnapshot = true
		if domain.ValidReferenceToken(snapshot.ToolMetadata[domain.ToolMetadataProfile]) {
			profile = snapshot.ToolMetadata[domain.ToolMetadataProfile]
		}
		if normalized, normalizeErr := domain.NormalizeExecutionMode(snapshot.ExecutionMode); normalizeErr == nil {
			mode = normalized
		}
	}
	var updated domain.Session
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		session, err := tx.GetSession(ctx, in.SessionID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("cancel session: %w", ErrSessionNotFound)
			}
			return fmt.Errorf("cancel session: %w", err)
		}
		from := session.Status
		if err := domain.TransitionSession(&session, domain.SessionStatusCanceled); err != nil {
			return err
		}
		if err := tx.UpdateSessionStatus(ctx, in.SessionID, session.Version, domain.SessionStatusCanceled, now); err != nil {
			return err
		}
		session.Status = domain.SessionStatusCanceled
		session.Version++
		session.UpdatedAt = now
		detail := auditDetail("session canceled from %s runner=%s mode=%s", from, before.RunnerType, mode)
		if profile != "" {
			detail += " profile=" + profile
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        auditID,
			ProjectID: session.ProjectID,
			TaskID:    &session.TaskID,
			SessionID: &session.ID,
			Actor:     in.Actor,
			Action:    "session.canceled",
			Detail:    detail,
			CreatedAt: now,
		}); err != nil {
			return err
		}
		updated = session
		return nil
	})
	if err != nil {
		return domain.Session{}, err
	}
	if before.Runtime != nil && uc.runners != nil {
		var sessionRunner ports.Runner
		var rErr error
		if hasSnapshot {
			sessionRunner, rErr = runnerForSnapshot(uc.runners, snapshot)
		}
		if sessionRunner == nil && rErr == nil {
			sessionRunner, rErr = uc.runners.RunnerFor(before.RunnerType)
		}
		if rErr != nil {
			return updated, fmt.Errorf("cancel session: process group signal unavailable")
		}
		if err := sessionRunner.Cancel(ctx, *before.Runtime); err != nil {
			return updated, fmt.Errorf("cancel session: process group signal: %w", err)
		}
	}
	return updated, nil
}

// RetrySession creates a NEW session attempt referencing its terminal
// predecessor (ADR-007: retry creates a new attempt; no logs, result or audit
// record is overwritten). The predecessor must be terminal; in Phase 1 the only
// reachable terminal state without a runner is "canceled".
type RetrySession struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock
}

// NewRetrySession composes the use case.
func NewRetrySession(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *RetrySession {
	return &RetrySession{store: store, ids: ids, clock: clock}
}

// RetrySessionInput is the command payload.
type RetrySessionInput struct {
	PredecessorID domain.ID
	Actor         string
}

// Execute loads the predecessor, verifies it is terminal, and creates a fresh
// attempt referencing it. A retry of an approval-gated contract receives a new
// pending approval; an earlier approval never authorizes a new attempt.
func (uc *RetrySession) Execute(ctx context.Context, in RetrySessionInput) (domain.Session, error) {
	now := uc.clock.Now()
	sessID, err := uc.ids.New()
	if err != nil {
		return domain.Session{}, fmt.Errorf("retry session: %w", err)
	}
	snapID, err := uc.ids.New()
	if err != nil {
		return domain.Session{}, fmt.Errorf("retry session: snapshot id: %w", err)
	}
	auditID, err := uc.ids.New()
	if err != nil {
		return domain.Session{}, fmt.Errorf("retry session: audit id: %w", err)
	}
	var created domain.Session
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		pred, err := tx.GetSession(ctx, in.PredecessorID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("retry session: %w", ErrSessionNotFound)
			}
			return fmt.Errorf("retry session: %w", err)
		}
		if !domain.CanRetry(pred.Status) {
			return fmt.Errorf("retry session: predecessor %s is in non-terminal state %s; only terminal sessions can be retried",
				pred.ID, pred.Status)
		}

		predID := pred.ID
		session := domain.Session{
			ID:            domain.ID("sess_" + string(sessID)),
			TaskID:        pred.TaskID,
			ProjectID:     pred.ProjectID,
			RunnerType:    pred.RunnerType,
			Status:        domain.SessionStatusQueued,
			PredecessorID: &predID,
			CreatedBy:     in.Actor,
			CreatedAt:     now,
			UpdatedAt:     now,
			Version:       1,
		}
		// A retry is an independent attempt, but its runnable contract is an
		// exact immutable copy of the predecessor snapshot. Re-reading current
		// project configuration here would make a retry execute something other
		// than the reviewed/recorded attempt.
		predecessorSnapshot, err := tx.GetSnapshot(ctx, pred.ID)
		if err != nil {
			return fmt.Errorf("retry session: predecessor snapshot: %w", err)
		}
		snapshot := predecessorSnapshot
		snapshot.ID = domain.ID("snap_" + string(snapID))
		snapshot.SessionID = session.ID
		snapshot.CreatedAt = now
		if requiresApproval(snapshot) {
			session.Status = domain.SessionStatusWaitingApproval
		}
		if err := domain.ValidateSession(session); err != nil {
			return fmt.Errorf("retry session: %w", err)
		}
		if err := tx.CreateSession(ctx, session); err != nil {
			return err
		}
		if err := tx.CreateSnapshot(ctx, snapshot); err != nil {
			return err
		}
		if requiresApproval(snapshot) {
			approvalID, err := uc.ids.New()
			if err != nil {
				return fmt.Errorf("retry session: approval id: %w", err)
			}
			if err := tx.CreateApproval(ctx, domain.Approval{ID: domain.ID("approval_" + string(approvalID)), TaskID: &pred.TaskID, SessionID: &session.ID, Status: domain.ApprovalStatusPending, CreatedAt: now}); err != nil {
				return err
			}
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        auditID,
			ProjectID: pred.ProjectID,
			TaskID:    &pred.TaskID,
			SessionID: &session.ID,
			Actor:     in.Actor,
			Action:    "session.created",
			Detail:    auditDetail("retry session created; predecessor %s (%s) unchanged", pred.ID, pred.Status),
			CreatedAt: now,
		}); err != nil {
			return err
		}
		created = session
		return nil
	})
	if err != nil {
		return domain.Session{}, err
	}
	return created, nil
}

// GetSession returns a session by id (read-only; no audit event).
type GetSession struct {
	store ports.Store
}

// NewGetSession composes the use case.
func NewGetSession(store ports.Store) *GetSession { return &GetSession{store: store} }

// Execute loads the session.
func (uc *GetSession) Execute(ctx context.Context, id domain.ID) (domain.Session, error) {
	s, err := uc.store.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return domain.Session{}, ErrSessionNotFound
		}
		return domain.Session{}, err
	}
	return s, nil
}
