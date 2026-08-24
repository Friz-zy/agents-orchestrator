package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Provider proxy normalized terminal error codes (ROADMAP Phase 5.3). Codes
// are part of the gateway's public contract; never embed upstream diagnostics
// or secret material in details.
type ProxyErrorCode string

const (
	ProxyErrAuthRequired        ProxyErrorCode = "auth_required"
	ProxyErrAliasUnknown        ProxyErrorCode = "alias_unknown"
	ProxyErrAliasUnauthorized   ProxyErrorCode = "alias_unauthorized"
	ProxyErrModelUnauthorized   ProxyErrorCode = "model_unauthorized"
	ProxyErrNoHealthyCandidate  ProxyErrorCode = "no_healthy_candidate"
	ProxyErrUpstreamAuth        ProxyErrorCode = "upstream_auth"
	ProxyErrRateLimitedClient   ProxyErrorCode = "rate_limited_client"
	ProxyErrRateLimitedQuota    ProxyErrorCode = "rate_limited_quota"
	ProxyErrBudgetExhausted     ProxyErrorCode = "budget_exhausted"
	ProxyErrStreamInterrupted   ProxyErrorCode = "stream_interrupted"
	ProxyErrUpstreamBadResponse ProxyErrorCode = "upstream_bad_response"
	ProxyErrMCPServerUnknown    ProxyErrorCode = "mcp_server_unknown"
	ProxyErrMCPToolDenied       ProxyErrorCode = "mcp_tool_denied"
	ProxyErrMCPUpstreamFailure  ProxyErrorCode = "mcp_upstream_failure"
)

// ValidProxyErrorCode reports whether code is part of the stable taxonomy.
func ValidProxyErrorCode(code ProxyErrorCode) bool {
	switch code {
	case ProxyErrAuthRequired, ProxyErrAliasUnknown, ProxyErrAliasUnauthorized,
		ProxyErrModelUnauthorized, ProxyErrNoHealthyCandidate, ProxyErrUpstreamAuth,
		ProxyErrRateLimitedClient, ProxyErrRateLimitedQuota, ProxyErrBudgetExhausted,
		ProxyErrStreamInterrupted, ProxyErrUpstreamBadResponse,
		ProxyErrMCPServerUnknown, ProxyErrMCPToolDenied, ProxyErrMCPUpstreamFailure:
		return true
	default:
		return false
	}
}

// ProxyTerminalError is the sanitized error returned after all eligible
// candidates and bounded retries are exhausted. CorrelationID lets operators
// join the failure to its audited attempts without exposing upstream bodies.
type ProxyTerminalError struct {
	Code          ProxyErrorCode
	Message       string // sanitized, human-readable; no upstream payloads
	CorrelationID string
}

func (e *ProxyTerminalError) Error() string {
	return fmt.Sprintf("proxy %s: %s (correlation %s)", e.Code, e.Message, e.CorrelationID)
}

func NewProxyTerminalError(code ProxyErrorCode, message, correlationID string) (*ProxyTerminalError, error) {
	if !ValidProxyErrorCode(code) {
		return nil, fmt.Errorf("unknown proxy error code %q", string(code))
	}
	if strings.TrimSpace(message) == "" {
		return nil, errors.New("proxy error message is required")
	}
	if strings.TrimSpace(correlationID) == "" {
		return nil, errors.New("proxy correlation id is required")
	}
	for _, s := range []string{message, correlationID} {
		if strings.ContainsRune(s, '\x00') {
			return nil, errors.New("proxy error contains NUL")
		}
	}
	return &ProxyTerminalError{Code: code, Message: message, CorrelationID: correlationID}, nil
}

// ProxyUsageRecord captures per-attempt accounting facts (ROADMAP Phase 5.3).
// Token counts are populated only when reported by the upstream; CostEstimated
// MUST be true whenever authoritative provider confirmation is absent.
type ProxyUsageRecord struct {
	CorrelationID    string    `json:"correlation_id"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	Alias            string    `json:"alias,omitempty"`
	ClientPrincipal  string    `json:"principal"`
	InputTokens      int64     `json:"input_tokens"`
	OutputTokens     int64     `json:"output_tokens"`
	CachedTokens     int64     `json:"cached_tokens,omitempty"`
	ReasoningTokens  int64     `json:"reasoning_tokens,omitempty"`
	LatencyMillis    int64     `json:"latency_ms"`
	Status           string    `json:"status"`    // "ok" | "failed" | "interrupted" | ...
	CostEstimateNano int64     `json:"cost_nano"` // integer nano-units to avoid float drift
	CostEstimated    bool      `json:"cost_estimated"`
	RetryAttempt     int       `json:"attempt"`
	CreatedAt        time.Time `json:"created_at"`
}

// ValidateProxyUsageRecord enforces identity and estimate-honesty invariants;
// token/cost numbers are informational and validated only for sign.
func ValidateProxyUsageRecord(r ProxyUsageRecord) error {
	if strings.TrimSpace(r.CorrelationID) == "" || strings.TrimSpace(r.Provider) == "" ||
		strings.TrimSpace(r.Model) == "" || strings.TrimSpace(r.ClientPrincipal) == "" {
		return errors.New("proxy usage record requires correlation id, provider, model and client")
	}
	if r.InputTokens < 0 || r.OutputTokens < 0 || r.CachedTokens < 0 || r.ReasoningTokens < 0 ||
		r.LatencyMillis < 0 || r.CostEstimateNano < 0 || r.RetryAttempt < 0 {
		return errors.New("proxy usage record has negative counters")
	}
	switch r.Status {
	case "ok", "failed", "interrupted":
	default:
		return fmt.Errorf("proxy usage record status %q is not recognized", r.Status)
	}
	if r.CostEstimateNano > 0 && !r.CostEstimated {
		return errors.New("proxy usage cost without provider confirmation must be marked estimated")
	}
	for _, s := range []string{r.CorrelationID, r.Provider, r.Model, r.Alias, r.ClientPrincipal} {
		if strings.ContainsRune(s, '\x00') {
			return errors.New("proxy usage record contains NUL")
		}
	}
	return nil
}

// ProxyContentRecord is one optionally-retained request/response pair. Both
// texts MUST already be redacted by the caller using dispatch-time credential
// values (streaming redactor, chunk-boundary safe) — Validate rejects NUL and
// enforces the correlation linkage, but cannot verify redaction itself.
type ProxyContentRecord struct {
	CorrelationID string
	Principal     string
	Provider      string
	Model         string
	Alias         string
	RequestText   string
	ResponseText  string
	CreatedAt     time.Time
}

func ValidateProxyContentRecord(r ProxyContentRecord) error {
	if strings.TrimSpace(r.CorrelationID) == "" || strings.TrimSpace(r.Principal) == "" ||
		strings.TrimSpace(r.Provider) == "" || strings.TrimSpace(r.Model) == "" {
		return errors.New("proxy content record requires correlation id, principal, provider and model")
	}
	if strings.ContainsRune(r.RequestText+r.ResponseText, '\x00') {
		return errors.New("proxy content record contains NUL")
	}
	if len(r.RequestText)+len(r.ResponseText) > 1<<20 {
		return errors.New("proxy content record exceeds size bound")
	}
	return nil
}
