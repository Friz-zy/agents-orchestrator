package ports

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// Provider proxy contracts — ROADMAP Phase 5.0 "contracts and safety
// baseline". These interfaces are the ONLY sanctioned path from gateway
// transport code to upstream providers: adapters must not bypass domain
// validation or the vault. Implementation stages 5.1+ follow in separate
// gated phases; nothing here is wired into bootstrap yet.
//
// Cross-cutting rules every implementation must honor (ADR-017):
//   - provider credentials exist only as scoped SecretRefs and are resolved
//     by CredentialResolver immediately before dispatch, never cached in
//     config, snapshots, logs, audit detail or metrics;
//   - provider responses are UNTRUSTED input: they pass domain validation and
//     the streaming secret redactor before any persistence or client fan-out;
//   - raw unredacted archival stays disabled by default.

// ProviderCredentialResolver resolves a scoped SecretRef to dispatch-ready
// credential material at the last responsible moment. Implementations must
// never log, cache beyond the request, or return material to transport code
// that persists it.
type ProviderCredentialResolver interface {
	// ResolveProviderCredential returns dispatch-ready bearer material for
	// one configured provider. Implementations decide between static vault
	// references and interactive OAuth sessions by provider name.
	ResolveProviderCredential(ctx context.Context, provider string, ref domain.SecretRef) ([]byte, error)
}

// ProviderModelInfo is one model offered by an upstream provider connection.
// A configured allowlist is policy/UX only; it does not guarantee the
// upstream currently serves the model.
type ProviderModelInfo struct {
	Provider string
	Model    string
	Enabled  bool
}

// ProviderDiscovery lists models for configured connections after domain
// validation of provider responses (which are untrusted).
type ProviderDiscovery interface {
	ListModels(ctx context.Context, credential []byte) ([]ProviderModelInfo, error)
}

// ProviderInvocationRequest is the normalized non-streaming invocation.
// Messages are redacted at record time; they may still contain user content
// by design — retention policy governs storage, not transit.
type ProviderInvocationRequest struct {
	CorrelationID   string
	Alias           string // resolved alias; empty = direct model request
	Provider        string
	Model           string
	ClientPrincipal string
	Messages        []ProxyMessage
	MaxOutputTokens int64
}

// ProxyMessage is one normalized conversation message.
type ProxyMessage struct {
	Role    string // system | user | assistant | tool
	Content string
}

func (r ProviderInvocationRequest) Validate() error {
	if strings.TrimSpace(r.CorrelationID) == "" || strings.TrimSpace(r.Provider) == "" ||
		strings.TrimSpace(r.Model) == "" || strings.TrimSpace(r.ClientPrincipal) == "" {
		return errors.New("proxy invocation requires correlation id, provider, model and client")
	}
	if len(r.Messages) == 0 {
		return errors.New("proxy invocation requires at least one message")
	}
	for _, m := range r.Messages {
		switch m.Role {
		case "system", "user", "assistant", "tool":
		default:
			return fmt.Errorf("proxy message role %q is not recognized", m.Role)
		}
	}
	return nil
}

// ProviderInvocationResult is the normalized non-streaming response plus the
// authoritative usage reported by the upstream when available.
type ProviderInvocationResult struct {
	Content       string
	InputTokens   int64
	OutputTokens  int64
	CachedTokens  int64
	LatencyMillis int64
	UsageReported bool // false ⇒ any recorded cost must be marked estimated
}

// RetryableClassifier lets routing layers ask whether a provider failure is
// worth failing over for, without leaking upstream diagnostics.
type RetryableClassifier interface {
	Retryable() bool
}

// ProviderInvoker performs validated non-streaming invocations against one
// configured provider connection. Implementations classify failures into the
// domain.ProxyErrorCode taxonomy and never surface raw upstream bodies.
type ProviderInvoker interface {
	Invoke(ctx context.Context, req ProviderInvocationRequest, credential []byte) (ProviderInvocationResult, error)
}

// ProviderStreamEvent is one normalized streaming delta. Once any event has
// been forwarded to the client, failover MUST stop: an interrupted-stream
// terminal error with the correlation id replaces silent replay (Phase 5.3).
type ProviderStreamEvent struct {
	Delta      string
	Finished   bool
	Error_Code domain.ProxyErrorCode // set when Finished && failed
}

// StreamingProviderInvoker is the streaming counterpart of ProviderInvoker.
type StreamingProviderInvoker interface {
	InvokeStream(ctx context.Context, req ProviderInvocationRequest, credential []byte, onEvent func(ProviderStreamEvent) error) error
}

// RoutingCandidate is one ordered fallback entry behind an alias.
type RoutingCandidate struct {
	Provider string
	Model    string
}

// AliasRoutingPolicy resolves aliases deterministically to ordered candidate
// lists and authorizes direct-model requests against per-client scope.
type AliasRoutingPolicy interface {
	ResolveAlias(ctx context.Context, principal, alias string) ([]RoutingCandidate, error)
	AuthorizeDirectModel(ctx context.Context, principal, provider, model string) error
}

// UsageAccounting reserves and reconciles per-attempt accounting atomically
// enough that budget reservation cannot leak on completion paths.
type UsageAccounting interface {
	Reserve(ctx context.Context, principal string, estCostNano int64) error
	Record(ctx context.Context, rec domain.ProxyUsageRecord) error
	Release(ctx context.Context, principal string, estCostNano int64) error
}

// ProxySessionRecords persists redacted request/response metadata with
// retention policy applied; full content retention is opt-in per scope.
type ProxySessionRecords interface {
	RecordRequest(ctx context.Context, correlationID string, redactedMetadata map[string]string) error
}
