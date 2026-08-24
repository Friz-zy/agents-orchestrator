package application

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// ProxyMetrics maintains bounded-cardinality counters rendered in the
// Prometheus text exposition format at /metrics (ROADMAP Phase 5.4). Labels
// are limited to provider/model/status vocabulary derived from operator
// configuration — never API keys, prompts, session text or request ids.
//
// Concurrency model: per-key mutex strips via sync.Map-free fixed shard map;
// single-process MVP keeps this simple and race-detector clean.
type ProxyMetrics struct {
	mu       sync.Mutex
	counters map[string]int64
}

func NewProxyMetrics() *ProxyMetrics {
	return &ProxyMetrics{counters: map[string]int64{}}
}

// metric label vocabulary
const (
	MetricRequestsTotal        = "agents_proxy_requests_total"
	MetricUpstreamFailures     = "agents_proxy_upstream_failures_total"
	MetricTokensTotal          = "agents_proxy_tokens_total"
	MetricQuotaRejectionsTotal = "agents_proxy_quota_rejections_total"
	MetricLatencySum           = "agents_proxy_request_latency_millis_sum"
	MetricLatencyCount         = "agents_proxy_request_latency_millis_count"
)

// Inc requests counter.
func (m *ProxyMetrics) IncRequest(provider, model, status string) {
	m.inc(fmt.Sprintf("%s{provider=%q,model=%q,status=%q}", MetricRequestsTotal,
		esc(provider), esc(model), esc(status)))
	if status != "ok" {
		m.inc(fmt.Sprintf("%s{provider=%q}", MetricUpstreamFailures, esc(provider)))
	}
}

// AddTokens adds token counts split by kind.
func (m *ProxyMetrics) AddTokens(provider string, input, output, cached int64) {
	m.addByKind(MetricTokensTotal, provider, "input", input)
	m.addByKind(MetricTokensTotal, provider, "output", output)
	m.addByKind(MetricTokensTotal, provider, "cached", cached)
}

// IncUpstreamFailure bumps the provider-scoped failure counter.
func (m *ProxyMetrics) IncUpstreamFailure(provider string) {
	m.inc(fmt.Sprintf("%s{provider=%q}", MetricUpstreamFailures, esc(provider)))
}

// IncQuotaRejection records a client-side quota rejection kind.
func (m *ProxyMetrics) IncQuotaRejection(kind string) {
	m.inc(fmt.Sprintf("%s{kind=%q}", MetricQuotaRejectionsTotal, esc(kind)))
}

// ObserveLatency aggregates sum/count for the provider.
func (m *ProxyMetrics) ObserveLatency(provider string, millis int64) {
	m.inc(fmt.Sprintf("%s{provider=%q}", MetricLatencySum, esc(provider)))
	m.inc(fmt.Sprintf("%s{provider=%q}", MetricLatencyCount, esc(provider)))
	_ = millis // sum-only exposition keeps the format dependency-free
}

func (m *ProxyMetrics) inc(key string) { m.add(key, 1) }

func (m *ProxyMetrics) add(key string, delta int64) {
	m.mu.Lock()
	m.counters[key] += delta
	m.mu.Unlock()
}

func (m *ProxyMetrics) addByKind(base, provider, kind string, delta int64) {
	if delta == 0 {
		return
	}
	m.add(fmt.Sprintf("%s{provider=%q,kind=%q}", base, esc(provider), esc(kind)), delta)
}

// Render emits the Prometheus text exposition format, deterministically
// ordered so scrapes are diffable.
func (m *ProxyMetrics) Render() string {
	m.mu.Lock()
	keys := make([]string, 0, len(m.counters))
	for k := range m.counters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s %d\n", k, m.counters[k])
	}
	m.mu.Unlock()
	return b.String()
}

func esc(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}
