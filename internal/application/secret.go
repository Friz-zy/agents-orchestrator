package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// SecretScopePrefix is the scope namespace used for project-scoped secrets.
const SecretScopePrefix = "project:"

// SecretManager provides the administrative secret operations behind the vault
// CLI (PRD P1-1): put, rotate and list. Values are only ever supplied by the
// caller (CLI stdin) and are never returned by these use cases; Resolve at
// spawn time remains the sole value-releasing path (ADR-008).
//
// Known ceiling: the vault is file-backed while audit is SQLite-backed, so a
// secret mutation and its audit event cannot share one transaction. The
// mutation happens first; if the audit append then fails, the fact exists
// without an audit record. The alternative order would record facts that never
// happened. This is acceptable for the single-user local model and is
// re-evaluated when external secret backends land.
type SecretManager struct {
	store ports.Store
	vault ports.SecretVault
	ids   ports.IDGenerator
	clock ports.Clock
}

func NewSecretManager(store ports.Store, vault ports.SecretVault, ids ports.IDGenerator, clock ports.Clock) *SecretManager {
	return &SecretManager{store: store, vault: vault, ids: ids, clock: clock}
}

type PutSecretInput struct {
	ProjectID domain.ID
	SecretID  string
	Value     []byte // caller-owned plaintext; never persisted or logged
	Actor     string
}

type StoredSecret struct {
	Ref   domain.SecretRef
	KeyID string
}

// PutSecret stores or replaces a project-scoped secret and appends a
// secret.stored audit event containing reference metadata only.
func (uc *SecretManager) PutSecret(ctx context.Context, in PutSecretInput) (StoredSecret, error) {
	return uc.put(ctx, in, "secret.stored", false)
}

// RotateSecret replaces an existing secret's value. It fails closed when the
// reference does not exist so typos cannot silently create new material under
// the rotation verb, and appends a secret.rotated audit event.
func (uc *SecretManager) RotateSecret(ctx context.Context, in PutSecretInput) (StoredSecret, error) {
	return uc.put(ctx, in, "secret.rotated", true)
}

func (uc *SecretManager) put(ctx context.Context, in PutSecretInput, action string, requireExisting bool) (StoredSecret, error) {
	if err := AssertProjectExists(ctx, uc.store, in.ProjectID); err != nil {
		return StoredSecret{}, fmt.Errorf("vault %s: %w", actionVerb(action), err)
	}
	ref, err := projectSecretRef(in.ProjectID, in.SecretID)
	if err != nil {
		return StoredSecret{}, fmt.Errorf("vault %s: %w", actionVerb(action), err)
	}
	if len(in.Value) == 0 {
		return StoredSecret{}, fmt.Errorf("vault %s: secret value must not be empty", actionVerb(action))
	}
	if requireExisting {
		ok, err := uc.exists(ctx, ref)
		if err != nil {
			return StoredSecret{}, fmt.Errorf("vault %s: %w", actionVerb(action), err)
		}
		if !ok {
			return StoredSecret{}, fmt.Errorf("vault %s: unknown secret reference %q in scope %q", actionVerb(action), ref.ID, ref.Scope)
		}
	}
	if err := uc.vault.Put(ctx, ref, in.Value); err != nil {
		return StoredSecret{}, fmt.Errorf("vault %s: %w", actionVerb(action), err)
	}
	// Audit detail carries reference metadata only — never the value, its
	// length, or any encoded form (plan 005 §4.2 step 7).
	if err := uc.appendAudit(ctx, in.ProjectID, in.Actor, action,
		fmt.Sprintf("%s secret %q in scope %q", actionVerb(action), ref.ID, ref.Scope)); err != nil {
		return StoredSecret{}, fmt.Errorf("vault %s: %w", actionVerb(action), err)
	}
	return StoredSecret{Ref: ref}, nil
}

type ListSecretsInput struct {
	ProjectID domain.ID
}

// ListSecrets returns the project's secret references sorted by id. Listing is
// read-only and intentionally emits no audit event, mirroring other read use
// cases.
func (uc *SecretManager) ListSecrets(ctx context.Context, in ListSecretsInput) ([]domain.SecretRef, error) {
	if err := AssertProjectExists(ctx, uc.store, in.ProjectID); err != nil {
		return nil, fmt.Errorf("vault list: %w", err)
	}
	refs, err := uc.vault.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("vault list: %w", err)
	}
	scope := SecretScopePrefix + string(in.ProjectID)
	out := make([]domain.SecretRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Scope == scope {
			out = append(out, ref)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (uc *SecretManager) exists(ctx context.Context, ref domain.SecretRef) (bool, error) {
	refs, err := uc.vault.List(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range refs {
		if r.Scope == ref.Scope && r.ID == ref.ID {
			return true, nil
		}
	}
	return false, nil
}

func (uc *SecretManager) appendAudit(ctx context.Context, projectID domain.ID, actor, action, detail string) error {
	raw, err := uc.ids.New()
	if err != nil {
		return err
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(raw)),
			ProjectID: projectID,
			Actor:     actor,
			Action:    action,
			Detail:    detail,
			CreatedAt: uc.clock.Now(),
		})
		return err
	})
}

// projectSecretRef validates the user-supplied identifier. Colons are rejected
// so a secret id can never forge another scope inside display or log contexts.
func projectSecretRef(projectID domain.ID, secretID string) (domain.SecretRef, error) {
	id := strings.TrimSpace(secretID)
	if id == "" {
		return domain.SecretRef{}, errors.New("secret id must not be empty")
	}
	if strings.ContainsAny(id, ":\x00") {
		return domain.SecretRef{}, errors.New("secret id must not contain ':' or NUL")
	}
	if strings.TrimSpace(string(projectID)) == "" {
		return domain.SecretRef{}, errors.New("project id must not be empty")
	}
	return domain.SecretRef{Scope: SecretScopePrefix + string(projectID), ID: id}, nil
}

func actionVerb(action string) string {
	if idx := strings.LastIndex(action, "."); idx >= 0 {
		return action[idx+1:]
	}
	return action
}
