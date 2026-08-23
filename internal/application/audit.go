package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// ReadAudit returns a project's audit events in monotonic sequence order
// (plan 005 §5 Phase 1.5). It is read-only and performs no mutation.
type ReadAudit struct {
	store ports.Store
}

// NewReadAudit composes the use case.
func NewReadAudit(store ports.Store) *ReadAudit { return &ReadAudit{store: store} }

// ReadAuditInput is the command payload.
type ReadAuditInput struct {
	ProjectID domain.ID
}

// Execute loads the project's audit trail. The project need not exist as a row
// (an empty trail is returned for an unknown project id); callers that require
// existence should validate separately.
func (uc *ReadAudit) Execute(ctx context.Context, in ReadAuditInput) ([]domain.AuditEvent, error) {
	events, err := uc.store.ReadAudit(ctx, in.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("read audit: %w", err)
	}
	return events, nil
}

// VerifyAudit re-checks the integrity of the whole ledger (ADR-009). It is
// exposed as a use case so startup/integration tests can assert chain integrity
// without reaching into the adapter.
type VerifyAudit struct {
	store ports.Store
}

// NewVerifyAudit composes the use case.
func NewVerifyAudit(store ports.Store) *VerifyAudit { return &VerifyAudit{store: store} }

// Execute returns nil if the chain is intact.
func (uc *VerifyAudit) Execute(ctx context.Context) error {
	if err := uc.store.VerifyAudit(ctx); err != nil {
		return fmt.Errorf("verify audit: %w", err)
	}
	return nil
}

// AssertProjectExists returns ErrProjectNotFound when the project does not resolve.
func AssertProjectExists(ctx context.Context, store ports.Store, id domain.ID) error {
	if _, err := store.GetProject(ctx, id); err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return ErrProjectNotFound
		}
		return err
	}
	return nil
}
