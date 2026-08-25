package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// ErrProxyKeyInvalid is returned for unknown, malformed or revoked raw keys.
var ErrProxyKeyInvalid = errors.New("proxy key invalid")

// ProxyKeyService issues and manages gateway client credentials (ROADMAP
// Phase 5.2): only the SHA-256 verifier is durable; plaintext is returned
// exactly once at issuance.
type ProxyKeyService struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock
}

func NewProxyKeyService(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *ProxyKeyService {
	return &ProxyKeyService{store: store, ids: ids, clock: clock}
}

type IssueKeyInput struct {
	Principal    string
	Aliases      []string // empty ⇒ ["*"]
	ProjectScope string
	RatePerMin   int
	Role         string // viewer | operator | admin; empty = operator
}

type IssuedKey struct {
	Record    domain.ProxyClientKey // verifier-only record
	Plaintext string                // shown once by the CLI; never stored
}

func generateRawKey() (raw, hash, prefix string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	raw = domain.ProxyKeyPrefix + hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(raw))
	hash = hex.EncodeToString(sum[:])
	prefix = raw[:len(domain.ProxyKeyPrefix)+8]
	return raw, hash, prefix, nil
}

func normalizeAliasList(aliases []string) (string, error) {
	if len(aliases) == 0 {
		return "*", nil
	}
	cleaned := make([]string, 0, len(aliases))
	for _, a := range aliases {
		a = strings.TrimSpace(a)
		if a == "" {
			return "", errors.New("proxy key: empty alias entry")
		}
		cleaned = append(cleaned, a)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(cleaned))
	for _, a := range cleaned {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	if len(out) == 1 && out[0] == "*" {
		return "*", nil
	}
	return `["` + strings.Join(out, `","`) + `"]`, nil
}

// Issue creates a new active client credential and returns its plaintext once.
func (s *ProxyKeyService) Issue(ctx context.Context, in IssueKeyInput) (IssuedKey, error) {
	principal := strings.TrimSpace(in.Principal)
	if principal == "" {
		return IssuedKey{}, errors.New("proxy key: principal is required")
	}
	aliases, err := normalizeAliasList(in.Aliases)
	if err != nil {
		return IssuedKey{}, err
	}
	rate := in.RatePerMin
	if rate <= 0 {
		rate = 60
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = domain.ProxyRoleOperator
	}
	switch role {
	case domain.ProxyRoleViewer, domain.ProxyRoleOperator, domain.ProxyRoleAdmin:
	default:
		return IssuedKey{}, fmt.Errorf("proxy key: role %q is not recognized", role)
	}
	rawID, err := s.ids.New()
	if err != nil {
		return IssuedKey{}, err
	}
	raw, hash, prefix, err := generateRawKey()
	if err != nil {
		return IssuedKey{}, err
	}
	record := domain.ProxyClientKey{
		ID: "pkey_" + string(rawID), Principal: principal, KeyHash: hash,
		Prefix: prefix, Aliases: aliases, ProjectScope: strings.TrimSpace(in.ProjectScope),
		RatePerMin: rate, Role: role, Status: domain.ProxyKeyStatusActive,
		CreatedAt: s.clock.Now().Format(time.RFC3339Nano),
	}
	err = s.store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProxyClientKey(ctx, record); err != nil {
			return err
		}
		auditRaw, aerr := s.ids.New()
		if aerr != nil {
			return aerr
		}
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(auditRaw)),
			Actor:     "admin",
			Action:    "proxy.key_issued",
			Detail:    fmt.Sprintf("issued key %s for principal %q aliases=%s role=%s", record.Prefix, principal, aliases, role),
			CreatedAt: s.clock.Now(),
		})
		return err
	})
	if err != nil {
		return IssuedKey{}, err
	}
	return IssuedKey{Record: record, Plaintext: raw}, nil
}

// Authenticate resolves a raw bearer key to its active record. Revoked and
// unknown keys are indistinguishable to callers (ErrProxyKeyInvalid).
func (s *ProxyKeyService) Authenticate(ctx context.Context, rawKey string) (domain.ProxyClientKey, error) {
	rawKey = strings.TrimSpace(rawKey)
	if !strings.HasPrefix(rawKey, domain.ProxyKeyPrefix) || len(rawKey) < len(domain.ProxyKeyPrefix)+16 {
		return domain.ProxyClientKey{}, ErrProxyKeyInvalid
	}
	sum := sha256.Sum256([]byte(rawKey))
	record, err := s.store.GetProxyClientKeyByHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return domain.ProxyClientKey{}, ErrProxyKeyInvalid
		}
		return domain.ProxyClientKey{}, err
	}
	if record.Status != domain.ProxyKeyStatusActive {
		return domain.ProxyClientKey{}, ErrProxyKeyInvalid
	}
	return record, nil
}

// List returns all records (verifier material only).
func (s *ProxyKeyService) List(ctx context.Context) ([]domain.ProxyClientKey, error) {
	return s.store.ListProxyClientKeys(ctx)
}

// AuditMCPCall records one MCP tool invocation as metadata-only audit.
func (s *ProxyKeyService) AuditMCPCall(ctx context.Context, server, tool string,
	took time.Duration, argCount int) {

	raw, err := s.ids.New()
	if err != nil {
		return
	}
	_ = s.store.Atomic(ctx, func(tx ports.Tx) error {
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(raw)),
			Actor:     "proxy",
			Action:    "proxy.mcp_tool_called",
			Detail:    fmt.Sprintf("server %q tool %q duration_ms=%d args=%d", server, tool, took.Milliseconds(), argCount),
			CreatedAt: s.clock.Now(),
		})
		return err
	})
}

// Revoke flips an active key to revoked and audits the action. Revoking an
// already-revoked key is reported as not-found so double calls surface.
func (s *ProxyKeyService) Revoke(ctx context.Context, id string) error {
	existing, err := s.store.GetProxyClientKey(ctx, id)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	err = s.store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.RevokeProxyClientKey(ctx, id, now); err != nil {
			return err
		}
		auditRaw, aerr := s.ids.New()
		if aerr != nil {
			return aerr
		}
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(auditRaw)),
			Actor:     "admin",
			Action:    "proxy.key_revoked",
			Detail:    fmt.Sprintf("revoked key %s principal %q", existing.Prefix, existing.Principal),
			CreatedAt: now,
		})
		return err
	})
	return err
}
