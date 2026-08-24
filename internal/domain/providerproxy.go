package domain

import (
	"errors"
	"fmt"
	"strings"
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
)

// ValidProxyErrorCode reports whether code is part of the stable taxonomy.
func ValidProxyErrorCode(code ProxyErrorCode) bool {
	switch code {
	case ProxyErrAuthRequired, ProxyErrAliasUnknown, ProxyErrAliasUnauthorized,
		ProxyErrModelUnauthorized, ProxyErrNoHealthyCandidate, ProxyErrUpstreamAuth,
		ProxyErrRateLimitedClient, ProxyErrRateLimitedQuota, ProxyErrBudgetExhausted,
		ProxyErrStreamInterrupted, ProxyErrUpstreamBadResponse:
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
	CorrelationID    string
	Provider         string
	Model            string
	Alias            string
	ClientPrincipal  string
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	ReasoningTokens  int64
	LatencyMillis    int64
	Status           string // "ok" | "failed" | "interrupted" | ...
	CostEstimateNano int64  // integer nano-units to avoid float drift
	CostEstimated    bool
	RetryAttempt     int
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
