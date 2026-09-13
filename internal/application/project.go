package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// RegisterProject registers a project namespace with one canonical resource
// (plan 005 §5 Phase 1.6). A local resource URI is canonicalized to an absolute
// path at registration time — never at execution time (ADR-009). The project,
// resource and a project-scoped audit event commit in one transaction.
type RegisterProject struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock
	canon ports.PathCanonicalizer
}

// NewRegisterProject composes the use case. Generated ids are prefixed with
// human-scannable tokens (proj_, res_) derived from the base generator.
func NewRegisterProject(store ports.Store, ids ports.IDGenerator, clock ports.Clock, canon ports.PathCanonicalizer) *RegisterProject {
	return &RegisterProject{store: store, ids: ids, clock: clock, canon: canon}
}

// prefixedID generates a fresh id and prefixes it with token.
func (uc *RegisterProject) prefixedID(token string) (domain.ID, error) {
	id, err := uc.ids.New()
	if err != nil {
		return "", err
	}
	return domain.ID(token + "_" + string(id)), nil
}

// ResourceInput describes the single canonical resource attached at registration.
type ResourceInput struct {
	Type domain.ResourceType
	Name string
	URI  string // raw; local paths are canonicalized before persistence
}

// RegisterProjectInput is the command payload.
type RegisterProjectInput struct {
	Name        string
	Description string
	CreatedBy   string
	Resource    ResourceInput
}

// RegisterProjectResult is the command outcome.
type RegisterProjectResult struct {
	Project  domain.Project
	Resource domain.Resource
}

// Execute validates, canonicalizes the resource URI, and persists the project,
// resource and audit event atomically.
func (uc *RegisterProject) Execute(ctx context.Context, in RegisterProjectInput) (RegisterProjectResult, error) {
	now := uc.clock.Now()

	uri, err := uc.canonicalizeURI(in.Resource)
	if err != nil {
		return RegisterProjectResult{}, err
	}
	var result RegisterProjectResult
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		var err error
		result, err = uc.registerTx(ctx, tx, in, uri, now)
		return err
	})
	if err != nil {
		return RegisterProjectResult{}, err
	}
	return result, nil
}

// registerTx persists a fully canonical project/resource pair on an existing
// transaction. FastRun uses this to make resolve-or-create atomic with its
// deterministic lookup; callers must not pass uncanonicalized local URIs.
func (uc *RegisterProject) registerTx(ctx context.Context, tx ports.Tx, in RegisterProjectInput, uri string, now time.Time) (RegisterProjectResult, error) {

	pid, err := uc.prefixedID("proj")
	if err != nil {
		return RegisterProjectResult{}, fmt.Errorf("register project: %w", err)
	}
	rid, err := uc.prefixedID("res")
	if err != nil {
		return RegisterProjectResult{}, fmt.Errorf("register project: resource id: %w", err)
	}
	auditID, err := uc.prefixedID("audit")
	if err != nil {
		return RegisterProjectResult{}, fmt.Errorf("register project: audit id: %w", err)
	}

	project := domain.Project{
		ID:          pid,
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
		Version:     1,
	}
	if err := domain.ValidateProject(project); err != nil {
		return RegisterProjectResult{}, fmt.Errorf("register project: %w", err)
	}

	resource := domain.Resource{
		ID:        rid,
		ProjectID: pid,
		Type:      in.Resource.Type,
		Name:      strings.TrimSpace(in.Resource.Name),
		URI:       uri,
		CreatedAt: now,
		Version:   1,
	}
	if err := domain.ValidateResource(resource); err != nil {
		return RegisterProjectResult{}, fmt.Errorf("register project: %w", err)
	}

	if err := tx.CreateProject(ctx, project); err != nil {
		return RegisterProjectResult{}, err
	}
	if err := tx.CreateResource(ctx, resource); err != nil {
		return RegisterProjectResult{}, err
	}
	if _, err := tx.AppendAudit(ctx, domain.AuditEvent{
		ID:        auditID,
		ProjectID: pid,
		Actor:     in.CreatedBy,
		Action:    "project.registered",
		Detail:    auditDetail("registered project %q with resource %q (%s)", project.Name, resource.Name, resource.Type),
		CreatedAt: now,
	}); err != nil {
		return RegisterProjectResult{}, err
	}
	return RegisterProjectResult{Project: project, Resource: resource}, nil
}

// canonicalizeURI resolves a local resource URI to canonical absolute form and
// leaves remote URIs untouched (only basic non-emptiness is enforced by the
// domain). An empty resource input is rejected.
func (uc *RegisterProject) canonicalizeURI(r ResourceInput) (string, error) {
	if strings.TrimSpace(r.Name) == "" {
		return "", errors.New("register project: resource name must not be empty")
	}
	if r.URI == "" {
		return "", domain.ErrEmptyURI
	}
	if strings.ContainsRune(r.URI, '\x00') {
		return "", fmt.Errorf("register project: resource uri contains NUL")
	}
	if r.Type == domain.ResourceTypeLocalDir && domain.IsRemoteURI(r.URI) {
		return "", fmt.Errorf("register project: local_dir resource must use a local path")
	}
	if r.Type == domain.ResourceTypeLocalDir || (r.Type == domain.ResourceTypeGitRepo && !domain.IsRemoteURI(r.URI)) {
		canonical, err := uc.canon.CanonicalLocalURI(r.URI)
		if err != nil {
			return "", fmt.Errorf("register project: %w", err)
		}
		return canonical, nil
	}
	return r.URI, nil
}

// auditDetail formats a bounded, secret-free audit detail string.
func auditDetail(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
