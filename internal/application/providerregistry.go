package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Credential states surfaced by the registry. Values are never included —
// only lifecycle facts (ROADMAP Phase 5.1: "credential status ... without
// exposing secret values").
const (
	CredentialStateConfigured   = "configured"
	CredentialStateUnresolvable = "unresolvable"
	CredentialStateDisabled     = "disabled"
)

// VaultCredentialResolver adapts the existing AES-256-GCM vault to the
// provider-proxy credential port: material is resolved immediately before
// dispatch and never cached here.
// ConfiguredProvider is one validated upstream connection handed to the
// registry at bootstrap (from the strict provider_proxy config block).
type ConfiguredProvider struct {
	Name           string
	BaseURL        string
	ModelAllowlist []string
	Enabled        bool
	CredentialRef  domain.SecretRef
	Invoker        ports.ProviderInvoker
	Streamer       ports.StreamingProviderInvoker
	// Provider-side quotas (Phase 5.3 follow-up). Zero = unlimited.
	MaxTokensPerMin int64
	MaxConcurrent   int
	// OAuthProfile names an interactive login session backing this provider
	// (Phase 5.1 follow-up). Empty = static vault API key.
	OAuthProfile string
}

type providerEntry struct {
	spec ConfiguredProvider
}

// Quotas returns the provider-side limits (zero = unlimited).
func (e providerEntry) Quotas() (int64, int) {
	return e.spec.MaxTokensPerMin, e.spec.MaxConcurrent
}

// TokenQuota and ConcurrencyLimit accessors for routing layers.
func (r *ProxyRegistry) TokenQuota(provider string) int64 {
	if e, ok := r.providers[provider]; ok {
		t, _ := e.Quotas()
		return t
	}
	return 0
}

func (r *ProxyRegistry) ConcurrencyLimit(provider string) int {
	if e, ok := r.providers[provider]; ok {
		_, c := e.Quotas()
		return c
	}
	return 0
}

// ProviderStatus reports connection and credential lifecycle facts.
type ProviderStatus struct {
	Name            string
	BaseURL         string
	Models          []string
	Enabled         bool
	CredentialState string
}

// ProxyRegistry is the Stage-5.1 provider registry: it owns configured
// connections, resolves their credentials through the vault-backed resolver,
// records registration in the audit ledger, and answers status queries.
// Routing/failover (5.3) and the client-facing API (5.2) build on it.
//
// The registry is seeded once at bootstrap and treated as immutable after
// Start; configuration changes require a restart by design so that every
// launch's effective routing surface is auditable as a unit.
type ProxyRegistry struct {
	store     ports.Store
	ids       ports.IDGenerator
	clock     ports.Clock
	creds     ports.ProviderCredentialResolver
	providers map[string]providerEntry
	order     []string
	aliases   map[string][]ports.RoutingCandidate
}

func NewProxyRegistry(store ports.Store, ids ports.IDGenerator, clock ports.Clock, creds ports.ProviderCredentialResolver) *ProxyRegistry {
	return &ProxyRegistry{store: store, ids: ids, clock: clock, creds: creds,
		providers: map[string]providerEntry{}, aliases: map[string][]ports.RoutingCandidate{}}
}

// SeedAliases registers deterministic alias → ordered candidate lists from
// validated configuration. Candidates referencing unknown providers are the
// config layer's responsibility to reject; this method trusts its input.
func (r *ProxyRegistry) SeedAliases(aliases map[string][]ports.RoutingCandidate) {
	for name, candidates := range aliases {
		r.aliases[name] = append([]ports.RoutingCandidate(nil), candidates...)
	}
}

// AliasCandidates returns the ordered fallback list for a configured alias.
func (r *ProxyRegistry) AliasCandidates(name string) []ports.RoutingCandidate {
	candidates := r.aliases[name]
	if len(candidates) == 0 {
		return nil
	}
	out := make([]ports.RoutingCandidate, len(candidates))
	copy(out, candidates)
	return out
}

// Aliases lists configured alias names in insertion order of seeding.
func (r *ProxyRegistry) Aliases() []string {
	names := make([]string, 0, len(r.aliases))
	for name := range r.aliases {
		names = append(names, name)
	}
	return names
}

// SeedFromConfig registers every configured provider, writing one audited
// event per connection plus a summary. Detail fields carry metadata only.
func (r *ProxyRegistry) SeedFromConfig(ctx context.Context, providers []ConfiguredProvider) error {
	for _, p := range providers {
		name := strings.TrimSpace(p.Name)
		if name == "" || p.Invoker == nil || p.Streamer == nil {
			return fmt.Errorf("proxy registry: invalid provider entry %q", name)
		}
		if _, dup := r.providers[name]; dup {
			return fmt.Errorf("proxy registry: duplicate provider %q", name)
		}
		r.providers[name] = providerEntry{spec: p}
		r.order = append(r.order, name)
		raw, err := r.ids.New()
		if err != nil {
			return err
		}
		modelsCount := len(p.ModelAllowlist)
		if err := r.store.Atomic(ctx, func(tx ports.Tx) error {
			_, err := tx.AppendAudit(ctx, domain.AuditEvent{
				ID:        domain.ID("audit_" + string(raw)),
				Actor:     "bootstrap",
				Action:    "proxy.provider_registered",
				Detail:    fmt.Sprintf("provider %q base=%q models_allowlisted=%d enabled=%t", name, p.BaseURL, modelsCount, p.Enabled),
				CreatedAt: r.clock.Now(),
			})
			return err
		}); err != nil {
			return fmt.Errorf("proxy registry: audit %q: %w", name, err)
		}
	}
	return nil
}

// Status reports every provider with its credential lifecycle state. A
// disabled provider is reported disabled without touching the vault;
// resolution failures degrade to unresolvable and never leak error bodies.
func (r *ProxyRegistry) Status(ctx context.Context) ([]ProviderStatus, error) {
	out := make([]ProviderStatus, 0, len(r.order))
	for _, name := range r.order {
		entry := r.providers[name]
		state := CredentialStateConfigured
		if !entry.spec.Enabled {
			state = CredentialStateDisabled
		} else if _, err := r.creds.ResolveProviderCredential(ctx, name, entry.spec.CredentialRef); err != nil {
			state = CredentialStateUnresolvable
		}
		out = append(out, ProviderStatus{
			Name:            name,
			BaseURL:         entry.spec.BaseURL,
			Models:          append([]string(nil), entry.spec.ModelAllowlist...),
			Enabled:         entry.spec.Enabled,
			CredentialState: state,
		})
	}
	return out, nil
}

// InvokerFor returns the non-streaming invoker for a configured provider.
func (r *ProxyRegistry) InvokerFor(provider string) (ports.ProviderInvoker, error) {
	entry, ok := r.providers[provider]
	if !ok {
		return nil, fmt.Errorf("proxy registry: unknown provider %q", provider)
	}
	return entry.spec.Invoker, nil
}

// StreamerFor returns the streaming invoker for a configured provider.
func (r *ProxyRegistry) StreamerFor(provider string) (ports.StreamingProviderInvoker, error) {
	entry, ok := r.providers[provider]
	if !ok {
		return nil, fmt.Errorf("proxy registry: unknown provider %q", provider)
	}
	return entry.spec.Streamer, nil
}

// CredentialFor resolves dispatch-ready material for one provider at the last
// responsible moment.
func (r *ProxyRegistry) CredentialFor(ctx context.Context, provider string) ([]byte, domain.SecretRef, error) {
	entry, ok := r.providers[provider]
	if !ok {
		return nil, domain.SecretRef{}, fmt.Errorf("proxy registry: unknown provider %q", provider)
	}
	material, err := r.creds.ResolveProviderCredential(ctx, provider, entry.spec.CredentialRef)
	if err != nil {
		return nil, domain.SecretRef{}, fmt.Errorf("proxy registry: credential unavailable")
	}
	return material, entry.spec.CredentialRef, nil
}

// Allowlist returns the configured model allowlist for a provider. An empty
// list means "no operator restriction"; it is policy/UX only and does not
// guarantee upstream availability (Phase 5.1 wording).
func (r *ProxyRegistry) Allowlist(provider string) []string {
	entry, ok := r.providers[provider]
	if !ok {
		return nil
	}
	return append([]string(nil), entry.spec.ModelAllowlist...)
}

// Discover performs live model discovery for one provider using its adapter.
func (r *ProxyRegistry) Discover(ctx context.Context, provider string,
	credential []byte) ([]ports.ProviderModelInfo, error) {

	e, ok := r.providers[provider]
	if !ok {
		return nil, fmt.Errorf("proxy registry: unknown provider %q", provider)
	}
	discovery, ok := e.spec.Invoker.(ports.ProviderDiscovery)
	if !ok {
		return nil, fmt.Errorf("proxy registry: provider %q does not support discovery", provider)
	}
	all, err := discovery.ListModels(ctx, credential)
	if err != nil {
		return nil, err
	}
	allowlist := e.spec.ModelAllowlist
	for i := range all {
		all[i].Provider = provider
		if len(allowlist) == 0 {
			all[i].Enabled = true
			continue
		}
		for _, allowedModel := range allowlist {
			if all[i].Model == allowedModel {
				all[i].Enabled = true
				break
			}
		}
	}
	return all, nil
}

// OAuthProfileFor returns the interactive login profile bound to a provider.
func (r *ProxyRegistry) OAuthProfileFor(provider string) string {
	if e, ok := r.providers[provider]; ok {
		return e.spec.OAuthProfile
	}
	return ""
}
