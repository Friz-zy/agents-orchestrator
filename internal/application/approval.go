package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// LocalApprovalAuthorizer is intentionally authorization-free for the
// single-user local process. It is an explicit implementation of the future
// authorization boundary rather than an implicit bypass in the use case.
type LocalApprovalAuthorizer struct{}

func (LocalApprovalAuthorizer) AuthorizeApproval(context.Context, string) error { return nil }

type DecideApproval struct {
	store      ports.Store
	ids        ports.IDGenerator
	clock      ports.Clock
	authorizer ports.ApprovalAuthorizer
}

func NewDecideApproval(store ports.Store, ids ports.IDGenerator, clock ports.Clock, authorizer ports.ApprovalAuthorizer) *DecideApproval {
	return &DecideApproval{store, ids, clock, authorizer}
}

type DecideApprovalInput struct {
	ApprovalID     domain.ID
	Decision       domain.ApprovalStatus
	Actor, Comment string
}

func (uc *DecideApproval) Execute(ctx context.Context, in DecideApprovalInput) (domain.Approval, error) {
	if in.Decision != domain.ApprovalStatusApproved && in.Decision != domain.ApprovalStatusRejected && in.Decision != domain.ApprovalStatusFeedback {
		return domain.Approval{}, fmt.Errorf("approval: invalid decision")
	}
	if strings.TrimSpace(in.Actor) == "" {
		return domain.Approval{}, fmt.Errorf("approval: local actor is required")
	}
	if uc.authorizer == nil {
		return domain.Approval{}, fmt.Errorf("approval: authorization dependency unavailable")
	}
	if err := uc.authorizer.AuthorizeApproval(ctx, in.Actor); err != nil {
		return domain.Approval{}, fmt.Errorf("approval: actor is not authorized")
	}
	now := uc.clock.Now()
	raw, err := uc.ids.New()
	if err != nil {
		return domain.Approval{}, err
	}
	var updated domain.Approval
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		a, err := tx.GetApproval(ctx, in.ApprovalID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return fmt.Errorf("approval: not found")
			}
			return err
		}
		if a.Status != domain.ApprovalStatusPending || a.SessionID == nil || a.TaskID == nil {
			return fmt.Errorf("approval: decision is not applicable")
		}
		session, err := tx.GetSession(ctx, *a.SessionID)
		if err != nil {
			return err
		}
		if session.Status != domain.SessionStatusWaitingApproval {
			return fmt.Errorf("approval: session is not awaiting approval")
		}
		if err := tx.UpdateApproval(ctx, a.ID, in.Decision, in.Actor, in.Comment, now); err != nil {
			return err
		}
		if in.Decision == domain.ApprovalStatusApproved {
			if err := domain.TransitionSession(&session, domain.SessionStatusQueued); err != nil {
				return err
			}
			if err := tx.UpdateSessionStatus(ctx, session.ID, session.Version, session.Status, now); err != nil {
				return err
			}
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: session.ProjectID, TaskID: a.TaskID, SessionID: a.SessionID, Actor: in.Actor, Action: "approval." + string(in.Decision), Detail: "local single-user approval decision recorded", CreatedAt: now}); err != nil {
			return err
		}
		a.Status, a.Actor, a.Comment, a.DecidedAt = in.Decision, in.Actor, in.Comment, &now
		updated = a
		return nil
	})
	if err != nil {
		return domain.Approval{}, err
	}
	return updated, nil
}

type GetApproval struct{ store ports.Store }

func NewGetApproval(store ports.Store) *GetApproval { return &GetApproval{store} }
func (uc *GetApproval) Execute(ctx context.Context, id domain.ID) (domain.Approval, error) {
	return uc.store.GetApproval(ctx, id)
}

type ListApprovals struct{ store ports.Store }

func NewListApprovals(store ports.Store) *ListApprovals { return &ListApprovals{store} }
func (uc *ListApprovals) Execute(ctx context.Context, sessionID domain.ID) ([]domain.Approval, error) {
	return uc.store.ListApprovals(ctx, sessionID)
}

type ListArtifacts struct{ store ports.Store }

func NewListArtifacts(store ports.Store) *ListArtifacts { return &ListArtifacts{store} }
func (uc *ListArtifacts) Execute(ctx context.Context, sessionID domain.ID) ([]domain.Artifact, error) {
	return uc.store.ListArtifacts(ctx, sessionID)
}

type AttachSession struct {
	store    ports.Store
	attacher ports.TerminalAttacher
}

func NewAttachSession(store ports.Store, attacher ports.TerminalAttacher) *AttachSession {
	return &AttachSession{store, attacher}
}
func (uc *AttachSession) Execute(ctx context.Context, sessionID domain.ID) error {
	s, err := uc.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if s.RunnerType != domain.RunnerTypeTmux || s.Status != domain.SessionStatusRunning || s.Runtime == nil {
		return fmt.Errorf("session attach: only running tmux sessions can be attached")
	}
	if uc.attacher == nil {
		return fmt.Errorf("session attach: terminal attach unavailable")
	}
	return uc.attacher.Attach(ctx, *s.Runtime)
}
