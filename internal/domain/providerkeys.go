package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ProxyClientKey is a gateway client credential record. Only the SHA-256
// verifier hash is durable (ADR-017 §Credentials); the plaintext form exists
// solely at issuance time and is never persisted, logged or audited.
type ProxyClientKey struct {
	ID           string // "pkey_" + random
	Principal    string
	KeyHash      string // hex sha256 of raw secret
	Prefix       string // first chars of raw secret for display, ≤ 16
	Aliases      string // '*' (all) or JSON array of alias names / "provider/model"
	Role         string // viewer | operator | admin
	ProjectScope string // optional binding to one project
	RatePerMin   int
	BudgetNano   int64  // cumulative spend cap in nano-units; 0 = unlimited
	Status       string // active | revoked
	CreatedAt    string
	RevokedAt    string
}

const (
	ProxyKeyStatusActive  = "active"
	ProxyKeyStatusRevoked = "revoked"

	// Role hierarchy for gateway client keys (Phase 5.2 RBAC): viewer reads,
	// operator invokes, admin manages other keys.
	ProxyRoleViewer   = "viewer"
	ProxyRoleOperator = "operator"
	ProxyRoleAdmin    = "admin"

	// ProxyKeyPrefix is the recognizable raw-secret prefix consumed by
	// OpenAI-compatible clients (opencode, kilocode, curl) via Bearer auth.
	ProxyKeyPrefix = "agentsk_"
)

// ValidateProxyClientKey enforces identity/status integrity of the durable
// record. Raw secrets are out of its scope by design.
func ValidateProxyClientKey(k ProxyClientKey) error {
	if strings.TrimSpace(k.ID) == "" || strings.TrimSpace(k.Principal) == "" {
		return ErrEmptyID
	}
	if len(k.KeyHash) != 64 || strings.ContainsFunc(k.KeyHash, func(r rune) bool {
		return !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f'))
	}) {
		return errors.New("proxy key hash must be lowercase sha256 hex")
	}
	if strings.TrimSpace(k.Prefix) == "" || len(k.Prefix) > 16 {
		return errors.New("proxy key prefix invalid")
	}
	switch k.Status {
	case ProxyKeyStatusActive, ProxyKeyStatusRevoked:
	default:
		return fmt.Errorf("proxy key status %q is not recognized", k.Status)
	}
	if k.RatePerMin <= 0 || k.RatePerMin > 10000 {
		return errors.New("proxy key rate_per_min out of range [1,10000]")
	}
	switch k.Role {
	case ProxyRoleViewer, ProxyRoleOperator, ProxyRoleAdmin, "":
	default:
		return fmt.Errorf("proxy key role %q is not recognized", k.Role)
	}
	if k.BudgetNano < 0 {
		return errors.New("proxy key budget must not be negative")
	}
	for _, s := range []string{k.ID, k.Principal, k.Prefix, k.Aliases} {
		if strings.ContainsRune(s, '\x00') {
			return errors.New("proxy key contains NUL")
		}
	}
	return nil
}

// AliasesAllowAll reports whether the wildcard grants every configured alias.
func (k ProxyClientKey) AliasesAllowAll() bool { return strings.TrimSpace(k.Aliases) == "*" }

// AliasAllowed reports whether name (an alias, or a "provider/model" direct
// pair) is within this key's scope.
func (k ProxyClientKey) AliasAllowed(name string) bool {
	if k.AliasesAllowAll() {
		// The wildcard covers configured aliases; DIRECT provider/model pairs
		// still require an explicit grant so wildcards cannot become
		// unrestricted upstream access.
		if !strings.Contains(name, "/") {
			return true
		}
	}
	for _, entry := range strings.Split(strings.Trim(k.Aliases, "[]\""), "\",\"") {
		entry = strings.Trim(entry, "\" ")
		if entry == "*" && !strings.Contains(name, "/") {
			return true
		}
		if entry == name {
			return true
		}
	}
	return false
}
