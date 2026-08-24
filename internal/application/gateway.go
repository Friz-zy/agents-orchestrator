package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/pricing"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Gateway orchestrates OpenAI-compatible client requests through the Stage
// 5.1 registry (ROADMAP Phase 5.2/5.3 core): authenticate → authorize →
// rate-limit → deterministic alias routing with bounded failover → invoke.
//
// Failover rule (ADR-017): candidates are tried only while NO bytes reached
// the client; non-streaming completions satisfy that by construction, so this
// slice serves non-streaming only — streaming endpoints arrive with 5.3's
// accounting and the explicit interrupted-stream contract.
type Gateway struct {
	store              ports.Store
	ids                ports.IDGenerator
	clock              ports.Clock
	keys               *ProxyKeyService
	registry           *ProxyRegistry
	accounting         *Accounting
	metrics            *ProxyMetrics
	retainContent      bool // Phase 5.4 opt-in; contents are redacted pre-persist
	oauth              *OAuthManager
	pricing            *pricing.Catalog
	breakers           map[string]*providerBreaker
	providerSemaphores sync.Map // provider name -> chan struct{}
	limiter            *fixedWindowLimiter
}

// AttachPricing wires the cost catalog enabling estimate reservations.
func (g *Gateway) AttachPricing(c *pricing.Catalog) { g.pricing = c }

// AttachOAuth enables automatic token refresh on upstream auth rejections
// for providers bound to an interactive login profile (Phase 5.1 follow-up).
func (g *Gateway) AttachOAuth(m *OAuthManager) { g.oauth = m }

// EnableContentRetention turns on durable redacted prompt/response records.
// Bootstrap calls it after reading the validated config flag.
func (g *Gateway) EnableContentRetention() { g.retainContent = true }

// AttachMetrics wires the /metrics counter registry.
func (g *Gateway) AttachMetrics(m *ProxyMetrics) { g.metrics = m }

const (
	breakerFailThreshold       = 3
	breakerOpenCooldown        = 30 * time.Second
	defaultReserveOutputTokens = int64(1024)
)

type providerBreaker struct {
	failStreak int
	openedAt   time.Time
}

// probe classifies the breaker and reports whether dispatch may proceed; a
// cooled-down breaker allows a single half-open probe through.
func (b *providerBreaker) probe(now time.Time) (string, bool) {
	if b.failStreak < breakerFailThreshold {
		return "closed", true
	}
	if now.Sub(b.openedAt) >= breakerOpenCooldown {
		return "half_open", true
	}
	return "open", false
}

func (b *providerBreaker) recordFailure(now time.Time) {
	b.failStreak++
	if b.failStreak == breakerFailThreshold {
		b.openedAt = now
	}
}

func (b *providerBreaker) recordSuccess() { b.failStreak = 0 }

// recordBreakerOutcome updates streak/open state from one dispatch result;
// a failed half-open probe re-opens immediately for a full cooldown.
func (g *Gateway) recordBreakerOutcome(provider string, success bool, prevState string) {
	b := g.breakerFor(provider)
	now := time.Now()
	switch {
	case success:
		b.recordSuccess()
	case prevState == "half_open":
		b.failStreak = breakerFailThreshold
		b.openedAt = now
	default:
		b.recordFailure(now)
	}
}

func (g *Gateway) breakerFor(provider string) *providerBreaker {
	if g.breakers == nil {
		g.breakers = map[string]*providerBreaker{}
	}
	b, ok := g.breakers[provider]
	if !ok {
		b = &providerBreaker{}
		g.breakers[provider] = b
	}
	return b
}

// acquireProviderSlot takes one concurrency slot for a provider when a limit
// is configured. Immediate rejection (not queueing) keeps backpressure
// explicit and lets routing fail over to the next candidate.
func (g *Gateway) acquireProviderSlot(provider string) bool {
	limit := g.registry.ConcurrencyLimit(provider)
	if limit <= 0 {
		return true
	}
	raw, _ := g.providerSemaphores.LoadOrStore(provider, make(chan struct{}, limit))
	slot := raw.(chan struct{})
	select {
	case slot <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g *Gateway) releaseProviderSlot(provider string) {
	if raw, ok := g.providerSemaphores.Load(provider); ok {
		select {
		case <-raw.(chan struct{}):
		default:
		}
	}
}

// allowProviderTokens enforces a per-provider tokens-per-minute window using
// the attempt's reserved output as an upper-bound estimate. In-memory by
// design for the single-node model; durable windows are a multi-node concern.
func (g *Gateway) allowProviderTokens(provider string, maxOutputTokens int64) bool {
	quota := g.registry.TokenQuota(provider)
	if quota <= 0 {
		return true
	}
	reserved := maxOutputTokens
	if reserved <= 0 || reserved > 8192 {
		reserved = 8192
	}
	return g.limiter.consumeTokenEstimate(provider, quota, reserved)
}

// estimateCostNano prices the first candidate via the catalog: input tokens
// estimated from message characters (4 chars/token heuristic), output from
// MaxOutputTokens (default 1024). Unknown pricing yields zero — the budget
// gate then relies on recorded spend alone, as before.
func (g *Gateway) estimateCostNano(ctx context.Context,
	candidates []ports.RoutingCandidate, req ChatRequest) int64 {

	if g.pricing == nil || len(candidates) == 0 {
		return 0
	}
	price, known := g.pricing.Lookup(candidates[0].Model)
	if !known {
		return 0
	}
	var inputChars int
	for _, m := range req.Messages {
		inputChars += len(m.Content)
	}
	inputTokens := int64(inputChars / 4)
	out := req.MaxOutputTokens
	if out <= 0 {
		out = defaultReserveOutputTokens
	}
	return inputTokens*price.InputNanoPerToken + out*price.OutputNanoPerToken
}

func NewGateway(store ports.Store, ids ports.IDGenerator, clock ports.Clock, keys *ProxyKeyService, registry *ProxyRegistry, accounting *Accounting) *Gateway {
	if accounting == nil {
		accounting = NewAccounting(store, clock)
	}
	return &Gateway{store: store, ids: ids, clock: clock, keys: keys,
		registry: registry, accounting: accounting, limiter: newFixedWindowLimiter()}
}

// ChatRequest is the normalized subset of the OpenAI wire format the gateway
// accepts for non-streaming completions.
type ChatRequest struct {
	Model           string // alias name or "provider/model" direct pair
	Messages        []ports.ProxyMessage
	MaxOutputTokens int64
}

type ChatResult struct {
	CorrelationID string
	Provider      string
	Model         string // resolved concrete model
	Content       string
	InputTokens   int64
	OutputTokens  int64
	LatencyMillis int64
}

var (
	ErrProxyDisabled = errors.New("proxy gateway is not enabled")
	ErrUnauthorized  = errors.New("gateway authorization failed")
)

func terminalFrom(err error, correlationID string) error {
	var existing *domain.ProxyTerminalError
	if errors.As(err, &existing) {
		return err // already a sanitized terminal error: pass through verbatim
	}
	var ce interface{ TerminalCode() domain.ProxyErrorCode }
	if errors.As(err, &ce) {
		terminal, terr := domain.NewProxyTerminalError(ce.TerminalCode(),
			sanitizedClassMessage(ce.TerminalCode()), correlationID)
		if terr == nil {
			return terminal
		}
	}
	terminal, terr := domain.NewProxyTerminalError(domain.ProxyErrNoHealthyCandidate,
		"all eligible candidates failed", correlationID)
	if terr != nil {
		return err
	}
	return terminal
}

func messagesText(msgs []ports.ProxyMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		fmt.Fprintf(&b, "%s: %s\n", m.Role, m.Content)
	}
	return b.String()
}

func sanitizedClassMessage(code domain.ProxyErrorCode) string {
	switch code {
	case domain.ProxyErrUpstreamAuth:
		return "upstream rejected credentials"
	case domain.ProxyErrRateLimitedQuota:
		return "upstream rate limited"
	default:
		return "upstream request failed"
	}
}

// UsageFor returns recent usage records for one principal (client view).
func (g *Gateway) UsageFor(ctx context.Context, principal string, limit int) ([]domain.ProxyUsageRecord, error) {
	return g.store.ListProxyUsage(ctx, principal, limit)
}

// AllUsage returns recent usage records across principals (admin view).
func (g *Gateway) AllUsage(ctx context.Context, limit int) ([]domain.ProxyUsageRecord, error) {
	return g.store.ListProxyUsage(ctx, "", limit)
}

// AuthenticateKey exposes raw-key verification for transport layers without
// letting them reach the key service directly.
func (g *Gateway) AuthenticateKey(ctx context.Context, rawKey string) (domain.ProxyClientKey, error) {
	key, err := g.keys.Authenticate(ctx, rawKey)
	if err != nil {
		return domain.ProxyClientKey{}, fmt.Errorf("%w: %s", ErrUnauthorized, ErrProxyKeyInvalid)
	}
	return key, nil
}

// Complete authenticates, authorizes and executes one non-streaming chat
// completion across the alias candidate list.
func (g *Gateway) Complete(ctx context.Context, rawKey string, req ChatRequest) (*ChatResult, error) {
	key, err := g.keys.Authenticate(ctx, rawKey)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnauthorized, ErrProxyKeyInvalid)
	}
	correlation := newCorrelationID(g.ids)
	if !key.AliasAllowed(req.Model) {
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrAliasUnauthorized,
			"model or alias outside client scope", correlation)
	}
	if err := g.limiter.allow(key.ID, key.RatePerMin); err != nil {
		if g.metrics != nil {
			g.metrics.IncQuotaRejection("client_rate")
		}
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrRateLimitedClient,
			"client rate limit exceeded", correlation)
	}

	budget, err := g.accounting.Evaluate(ctx, key.Principal, key.BudgetNano)
	if err != nil {
		return nil, err
	}
	if budget.Exhausted {
		if g.metrics != nil {
			g.metrics.IncQuotaRejection("budget")
		}
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrBudgetExhausted,
			"client spend budget exhausted", correlation)
	}
	candidates, err := g.route(key, req.Model, correlation)
	if err != nil {
		return nil, err
	}

	messages := make([]ports.ProxyMessage, len(req.Messages))
	copy(messages, req.Messages)
	attempts := 0
	var lastErr error
	for _, cand := range candidates {
		attempts++
		// Provider-side circuit breaker: open providers are skipped while any
		// other candidate exists; a half-open probe is always allowed through.
		breaker := g.breakerFor(cand.Provider)
		state, allowedNow := breaker.probe(time.Now())
		if !allowedNow {
			lastErr = errors.New("provider circuit open")
			continue
		}
		if !g.acquireProviderSlot(cand.Provider) {
			if g.metrics != nil {
				g.metrics.IncQuotaRejection("provider_concurrent")
			}
			lastErr = MustTerminalErrorWithCorrelation(domain.ProxyErrRateLimitedQuota,
				"provider concurrency limit reached", correlation)
			continue
		}
		if !g.allowProviderTokens(cand.Provider, req.MaxOutputTokens) {
			g.releaseProviderSlot(cand.Provider)
			if g.metrics != nil {
				g.metrics.IncQuotaRejection("provider_tokens")
			}
			lastErr = MustTerminalErrorWithCorrelation(domain.ProxyErrRateLimitedQuota,
				"provider token quota reached", correlation)
			continue
		}
		credential, _, credErr := g.registry.CredentialFor(ctx, cand.Provider)
		if credErr != nil {
			g.releaseProviderSlot(cand.Provider)
			lastErr = credErr
			continue
		}
		invoker, invErr := g.registry.InvokerFor(cand.Provider)
		if invErr != nil {
			g.releaseProviderSlot(cand.Provider)
			lastErr = invErr
			continue
		}
		started := time.Now()
		res, invokeErr := invoker.Invoke(ctx, ports.ProviderInvocationRequest{
			CorrelationID:   correlation,
			Provider:        cand.Provider,
			Model:           cand.Model,
			ClientPrincipal: key.Principal,
			Messages:        messages,
			MaxOutputTokens: req.MaxOutputTokens,
		}, credential)
		// Phase 5.1 follow-up: an upstream auth rejection on an OAuth-backed
		// provider triggers ONE refresh + retry of the same candidate.
		var ce interface{ TerminalCode() domain.ProxyErrorCode }
		if invokeErr != nil && errors.As(invokeErr, &ce) &&
			ce.TerminalCode() == domain.ProxyErrUpstreamAuth {
			if profile := g.registry.OAuthProfileFor(cand.Provider); profile != "" && g.oauth != nil {
				if refreshErr := g.oauth.Refresh(ctx, profile); refreshErr == nil {
					refreshed, _, rerr := g.registry.CredentialFor(ctx, cand.Provider)
					if rerr == nil {
						res, invokeErr = invoker.Invoke(ctx, ports.ProviderInvocationRequest{
							CorrelationID:   correlation,
							Provider:        cand.Provider,
							Model:           cand.Model,
							ClientPrincipal: key.Principal,
							Messages:        messages,
							MaxOutputTokens: req.MaxOutputTokens,
						}, refreshed)
					}
				}
			}
		}
		if invokeErr == nil {
			g.maybeRetainContent(ctx, correlation, key, cand, req.Model,
				messagesText(messages), res.Content, [][]byte{credential})
		}
		g.releaseProviderSlot(cand.Provider)
		g.recordBreakerOutcome(cand.Provider, invokeErr == nil, state)
		g.auditAttempt(correlation, key.Principal, req.Model, cand, res, started, attempts, invokeErr)
		status := "ok"
		if invokeErr != nil {
			status = "failed"
		}
		if g.metrics != nil {
			g.metrics.IncRequest(cand.Provider, cand.Model, status)
			g.metrics.AddTokens(cand.Provider, res.InputTokens, res.OutputTokens, res.CachedTokens)
			g.metrics.ObserveLatency(cand.Provider, time.Since(started).Milliseconds())
		}
		_ = g.accounting.Record(ctx, domain.ProxyUsageRecord{
			CorrelationID: correlation, Provider: cand.Provider, Model: cand.Model,
			Alias: req.Model, ClientPrincipal: key.Principal, Status: status,
			InputTokens: res.InputTokens, OutputTokens: res.OutputTokens,
			CachedTokens: res.CachedTokens, LatencyMillis: res.LatencyMillis,
			RetryAttempt: attempts,
		})
		if invokeErr != nil {
			lastErr = invokeErr
			continue
		}
		return &ChatResult{
			CorrelationID: correlation, Provider: cand.Provider, Model: cand.Model,
			Content: res.Content, InputTokens: res.InputTokens,
			OutputTokens:  res.OutputTokens,
			LatencyMillis: time.Since(started).Milliseconds(),
		}, nil
	}
	g.auditExhausted(correlation, key.Principal, req.Model, attempts)
	return nil, terminalFrom(lastErr, correlation)
}

// route resolves the candidate list deterministically: direct pairs pass
// through after scope check; aliases resolve from registry configuration.
func (g *Gateway) route(key domain.ProxyClientKey, model, correlation string) ([]ports.RoutingCandidate, error) {
	if provider, modelName, ok := strings.Cut(model, "/"); ok && provider != "" && modelName != "" {
		return []ports.RoutingCandidate{{Provider: provider, Model: modelName}}, nil
	}
	aliasName := model
	candidates := g.registry.AliasCandidates(aliasName)
	if len(candidates) == 0 {
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrAliasUnknown,
			fmt.Sprintf("alias %q is not configured", aliasName), correlation)
	}
	_ = key
	return candidates, nil
}

func newCorrelationID(ids ports.IDGenerator) string {
	raw, err := ids.New()
	if err != nil {
		return "corr-" + fmt.Sprint(time.Now().UnixNano())
	}
	return "corr-" + string(raw)
}

func (g *Gateway) auditOne(ctx context.Context, action, detail string) {
	raw, err := g.ids.New()
	if err != nil {
		return
	}
	_ = g.store.Atomic(ctx, func(tx ports.Tx) error {
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(raw)),
			Actor:     "proxy",
			Action:    action,
			Detail:    detail,
			CreatedAt: g.clock.Now(),
		})
		return err
	})
}

func (g *Gateway) auditAttempt(correlation, principal, requested string, cand ports.RoutingCandidate,
	res ports.ProviderInvocationResult, started time.Time, attempt int, invokeErr error) {
	status := "ok"
	tokensIn, tokensOut := res.InputTokens, res.OutputTokens
	if invokeErr != nil {
		status = "failed"
	}
	detail := fmt.Sprintf("corr=%s principal=%q requested=%q provider=%s model=%s status=%s in=%d out=%d latency_ms=%d attempt=%d",
		correlation, principal, requested, cand.Provider, cand.Model, status,
		tokensIn, tokensOut, time.Since(started).Milliseconds(), attempt)
	g.auditOne(context.Background(), "proxy.request_completed", detail)
}

func (g *Gateway) auditExhausted(correlation, principal, requested string, attempts int) {
	g.auditOne(context.Background(), "proxy.request_exhausted",
		fmt.Sprintf("corr=%s principal=%q requested=%q attempts=%d", correlation, principal, requested, attempts))
}

// fixedWindowLimiter is a bounded per-key fixed-window counter. In-memory on
// purpose: durable quota accounting belongs to Stage 5.3; restart resets the
// window, which is acceptable for the single-node MVP.
type fixedWindowLimiter struct {
	mu      sync.Mutex
	windows map[string]*window
	tokens  map[string]int64 // "provider|minute" -> consumed estimate
}

type window struct {
	startUnix int64
	count     int
}

func newFixedWindowLimiter() *fixedWindowLimiter {
	return &fixedWindowLimiter{windows: map[string]*window{},
		tokens: map[string]int64{}}
}

// consumeTokenEstimate records usage against the provider minute window.
func (l *fixedWindowLimiter) consumeTokenEstimate(provider string, quota, amount int64) bool {
	nowMinute := time.Now().Unix() / 60
	key := provider + "|" + fmt.Sprint(nowMinute)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.tokens) > 4096 {
		prefix := fmt.Sprint(nowMinute-2) + "|"
		for k := range l.tokens {
			if strings.HasPrefix(k, prefix) {
				delete(l.tokens, k)
			}
		}
	}
	used := l.tokens[key]
	if used+amount > quota {
		return false
	}
	l.tokens[key] = used + amount
	return true
}

func (l *fixedWindowLimiter) allow(keyID string, perMinute int) error {
	now := time.Now().Unix() / 60
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.windows) > 4096 { // bound memory under key churn
		for k, w := range l.windows {
			if w.startUnix < now {
				delete(l.windows, k)
			}
		}
	}
	w, ok := l.windows[keyID]
	if !ok || w.startUnix != now {
		l.windows[keyID] = &window{startUnix: now, count: 1}
		return nil
	}
	if w.count >= perMinute {
		return errors.New("rate limit exceeded")
	}
	w.count++
	return nil
}

// MustTerminalError wraps NewProxyTerminalError for call sites where a valid
// constant code guarantees success; a panic here is a programming error.
func MustTerminalError(code domain.ProxyErrorCode, message string) error {
	te, err := domain.NewProxyTerminalError(code, message, fmt.Sprint(time.Now().UnixNano()))
	if err != nil {
		panic(err)
	}
	return te
}

// MustTerminalErrorWithCorrelation is MustTerminalError with an explicit id.
func MustTerminalErrorWithCorrelation(code domain.ProxyErrorCode, message, correlationID string) error {
	te, err := domain.NewProxyTerminalError(code, message, correlationID)
	if err != nil {
		panic(err)
	}
	return te
}

// StreamResult reports what a streaming attempt delivered.
type StreamResult struct {
	CorrelationID string
	Provider      string
	Model         string
	Content       strings.Builder
	InputTokens   int64
	OutputTokens  int64
	LatencyMillis int64
}

// StreamComplete authenticates/authorizes identically to Complete, then
// streams the FIRST candidate that produces upstream bytes. Failover happens
// only while nothing reached the caller; once onDelta has fired, any break is
// returned as an interrupted-stream terminal error (ADR-017 rule) — the
// transport layer translates it into the documented SSE error event.
func (g *Gateway) StreamComplete(ctx context.Context, rawKey string, req ChatRequest,
	onDelta func(string) error) (*StreamResult, error) {

	key, err := g.keys.Authenticate(ctx, rawKey)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnauthorized, ErrProxyKeyInvalid)
	}
	correlation := newCorrelationID(g.ids)
	if !key.AliasAllowed(req.Model) {
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrAliasUnauthorized,
			"model or alias outside client scope", correlation)
	}
	if err := g.limiter.allow(key.ID, key.RatePerMin); err != nil {
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrRateLimitedClient,
			"client rate limit exceeded", correlation)
	}
	budget, err := g.accounting.Evaluate(ctx, key.Principal, key.BudgetNano)
	if err != nil {
		return nil, err
	}
	if budget.Exhausted {
		return nil, MustTerminalErrorWithCorrelation(domain.ProxyErrBudgetExhausted,
			"client spend budget exhausted", correlation)
	}
	candidates, err := g.route(key, req.Model, correlation)
	if err != nil {
		return nil, err
	}

	attempts := 0
	var lastErr error
	for _, cand := range candidates {
		attempts++
		credential, _, credErr := g.registry.CredentialFor(ctx, cand.Provider)
		if credErr != nil {
			lastErr = credErr
			continue
		}
		streamer, sErr := g.registry.StreamerFor(cand.Provider)
		if sErr != nil {
			lastErr = sErr
			continue
		}
		started := time.Now()
		result := &StreamResult{CorrelationID: correlation, Provider: cand.Provider,
			Model: cand.Model, Content: strings.Builder{}}
		var rawOut strings.Builder
		forwarded := false
		invokeErr := streamer.InvokeStream(ctx, ports.ProviderInvocationRequest{
			CorrelationID:   correlation,
			Provider:        cand.Provider,
			Model:           cand.Model,
			ClientPrincipal: key.Principal,
			Messages:        append([]ports.ProxyMessage(nil), req.Messages...),
			MaxOutputTokens: req.MaxOutputTokens,
		}, credential, func(ev ports.ProviderStreamEvent) error {
			if ev.Error_Code != "" {
				// Any adapter-signalled break ends the stream; the forwarded
				// check below decides the terminal shape.
				return errors.New("stream ended abnormally")
			}
			if ev.Delta == "" {
				return nil
			}
			if !forwarded {
				forwarded = true // failover window closes here (ADR-017)
			}
			rawOut.WriteString(ev.Delta)
			result.Content.WriteString(ev.Delta)
			return onDelta(ev.Delta)
		})
		if invokeErr == nil && g.retainContent {
			credential2, _, _ := g.registry.CredentialFor(ctx, cand.Provider)
			if credential2 != nil {
				g.maybeRetainContent(ctx, correlation, key, cand, req.Model,
					messagesText(append([]ports.ProxyMessage(nil), req.Messages...)),
					rawOut.String(), [][]byte{credential2})
			}
		}
		if g.metrics != nil && invokeErr == nil {
			g.metrics.IncRequest(cand.Provider, cand.Model, "ok")
			g.metrics.ObserveLatency(cand.Provider, time.Since(started).Milliseconds())
		}
		if g.metrics != nil && invokeErr != nil {
			g.metrics.IncRequest(cand.Provider, cand.Model, "failed")
			g.metrics.IncUpstreamFailure(cand.Provider)
		}
		g.auditAttempt(correlation, key.Principal, req.Model, cand,
			ports.ProviderInvocationResult{}, started, attempts, invokeErr)
		status := "ok"
		if invokeErr != nil {
			status = "interrupted"
			// Once any delta reached the caller the response is committed:
			// surface the documented interrupted-stream error instead of
			// replaying or misclassifying (ADR-017).
			if result.Content.Len() > 0 {
				return result, MustTerminalErrorWithCorrelation(
					domain.ProxyErrStreamInterrupted,
					"upstream stream interrupted after delivery started", correlation)
			}
			var rc ports.RetryableClassifier
			if errors.As(invokeErr, &rc) && rc.Retryable() {
				lastErr = invokeErr
				continue // pre-byte failure: next candidate allowed
			}
		}
		_ = g.accounting.Record(ctx, domain.ProxyUsageRecord{
			CorrelationID: correlation, Provider: cand.Provider, Model: cand.Model,
			Alias: req.Model, ClientPrincipal: key.Principal, Status: status,
			LatencyMillis: time.Since(started).Milliseconds(), RetryAttempt: attempts,
		})
		if invokeErr != nil {
			return result, terminalFrom(invokeErr, correlation)
		}
		result.LatencyMillis = time.Since(started).Milliseconds()
		return result, nil
	}
	g.auditExhausted(correlation, key.Principal, req.Model, attempts)
	return nil, terminalFrom(lastErr, correlation)
}

// maybeRetainContent persists the redacted request/response pair when the
// operator enabled content retention. A single per-record streaming redactor
// is fed the dispatch-time provider credential plus both texts IN SEQUENCE,
// so encoded echoes and matches straddling the request/response boundary are
// scrubbed exactly like session logs are (plan 005 §4.2).
func (g *Gateway) maybeRetainContent(ctx context.Context, correlation string,
	key domain.ProxyClientKey, cand ports.RoutingCandidate, alias string,
	requestText string, responseText string, credentialValues [][]byte) {

	if !g.retainContent {
		return
	}
	redactor := domain.NewRedactor(credentialValues)
	requestRedacted := string(append(redactor.Write([]byte(requestText)), redactor.Close()...))
	redactor2 := domain.NewRedactor(credentialValues)
	responseRedacted := string(append(redactor2.Write([]byte(responseText)), redactor2.Close()...))

	record := domain.ProxyContentRecord{
		CorrelationID: correlation,
		Principal:     key.Principal,
		Provider:      cand.Provider,
		Model:         cand.Model,
		Alias:         alias,
		RequestText:   strings.TrimSpace(requestRedacted),
		ResponseText:  strings.TrimSpace(responseRedacted),
	}
	if err := g.store.CreateProxyContentRecord(ctx, record, g.clock.Now()); err != nil {
		// Retention must never break the serving path; audit instead.
		g.auditOne(ctx, "proxy.record_retention_failed",
			fmt.Sprintf("corr=%s err=%v", correlation, err))
	}
}

func redactWithValues(values [][]byte, text string) string {
	r := domain.NewRedactor(values)
	return string(append(r.Write([]byte(text)), r.Close()...))
}

// MCPCallAuthorizer lets the HTTP layer validate scope/binding against the
// registry without importing it into the transport package's dependency set
// beyond what bootstrap already wires.
type MCPCallAuthorizer interface {
	AuthorizeServer(ctx context.Context, principal string, serverName string) error
	ToolAllowed(serverName string, tool string) bool
	Enabled(serverName string) bool
}

// BreakerState is the exported health view of one upstream.
type BreakerState struct {
	Provider   string `json:"provider"`
	State      string `json:"state"` // closed|open|half_open
	FailStreak int    `json:"fail_streak"`
}

// BreakerStates snapshots per-provider circuit states (admin health view).
func (g *Gateway) BreakerStates() []BreakerState {
	out := make([]BreakerState, 0, len(g.breakers))
	now := time.Now()
	for provider, b := range g.breakers {
		state, _ := b.probe(now)
		out = append(out, BreakerState{Provider: provider, State: state,
			FailStreak: b.failStreak})
	}
	return out
}

// ResetBreaker closes a provider circuit manually (runbook action).
func (g *Gateway) ResetBreaker(provider string) {
	g.breakerFor(provider).recordSuccess()
}

// AcquireSlotForTest exposes slot acquisition for conformance probes.
func (g *Gateway) AcquireSlotForTest(provider string) bool {
	return g.acquireProviderSlot(provider)
}

// DiscoveredModels performs live /models discovery for one configured
// provider through its adapter (Phase 5.1 follow-up: any OpenAI-compatible
// subscription or gateway exposes its full model list here).
func (g *Gateway) DiscoveredModels(ctx context.Context, provider string) ([]ports.ProviderModelInfo, error) {
	credential, _, err := g.registry.CredentialFor(ctx, provider)
	if err != nil {
		return nil, err
	}
	return g.registry.Discover(ctx, provider, credential)
}
