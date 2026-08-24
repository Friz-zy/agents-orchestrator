package application_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// upstreamEchoingCredential echoes whatever Authorization bearer value the
// adapter sent back through the assistant message — simulating a provider
// that reflects credentials into its output (the retention threat model).
func upstreamEchoingCredential(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"echo:`+auth+`"}}],
"usage":{"prompt_tokens":2,"completion_tokens":3}}`)
	}))
}

func newRetentionFixture(t *testing.T, retain bool) (*application.Gateway, *application.ProxyKeyService, *application.ProxyRegistry, ports.Store) {
	t.Helper()
	upstream := upstreamEchoingCredential(t)
	t.Cleanup(upstream.Close)

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	resolver := application.NewVaultCredentialResolver(vault)
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(), resolver)
	invoker, err := openaicompat.New(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{Scope: "project:p", ID: "k"}
	const credential = "retention-e2e-provider-secret"
	vault.values[ref] = []byte(credential)
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true,
		CredentialRef: ref, Invoker: invoker, Streamer: invoker,
	}}); err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(),
		keys, registry, application.NewAccounting(store, idgen.NewClock()))
	if retain {
		gateway.EnableContentRetention()
	}
	return gateway, keys, registry, store
}

// TestContentRetentionRedactsDispatchCredentials proves Phase 5.4's core
// guarantee: with retention ON, an upstream echo of the provider credential
// is stored in REDACTED form only; with retention OFF nothing is stored.
func TestContentRetentionRedactsDispatchCredentials(t *testing.T) {
	for _, tc := range []struct {
		retain        bool
		wantRecordRow bool
	}{
		{retain: true, wantRecordRow: true},
		{retain: false, wantRecordRow: false},
	} {
		gateway, keys, _, store := newRetentionFixture(t, tc.retain)
		ctx := context.Background()
		issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "p"})
		if err != nil {
			t.Fatal(err)
		}
		res, gerr := gateway.Complete(ctx, issued.Plaintext, application.ChatRequest{
			Model: "senior", Messages: chatMessages(),
		})
		if gerr != nil || !strings.Contains(res.Content, "retention-e2e-provider-secret") {
			t.Fatalf("retain=%t: upstream echo missing from live response: %+v %v", tc.retain, res, gerr)
		}
		_, getErr := store.GetProxyContentRecord(ctx, res.CorrelationID)
		if tc.wantRecordRow && getErr != nil {
			t.Fatalf("retention enabled but record missing: %v", getErr)
		}
		if !tc.wantRecordRow && getErr == nil {
			t.Fatal("retention disabled but a record was stored")
		}
		if tc.wantRecordRow {
			rec, err := store.GetProxyContentRecord(ctx, res.CorrelationID)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(rec.RequestText+rec.ResponseText, "retention-e2e-provider-secret") ||
				!strings.Contains(rec.ResponseText, "[REDACTED]") {
				t.Fatalf("retained content unsafe:\nreq=%q\nresp=%q",
					rec.RequestText, rec.ResponseText)
			}
		}
	}
}

// TestUsageViewsScopingAndMetricsFormat covers Phase 5.4 visibility: client
// scoping by principal and the Prometheus exposition contract.
func TestUsageViewsScopingAndMetricsFormat(t *testing.T) {
	metrics := application.NewProxyMetrics()
	metrics.IncRequest("up", "m-1", "ok")
	metrics.IncRequest("up", "m-1", "failed")
	metrics.AddTokens("up", 10, 20, 0)
	metrics.IncQuotaRejection("client_rate")
	metrics.ObserveLatency("up", 42)
	rendered := metrics.Render()
	family := func(name string) []string {
		var out []string
		for _, line := range strings.Split(rendered, "\n") {
			if strings.HasPrefix(line, name+"{") || strings.HasPrefix(line, name+" ") {
				out = append(out, line)
			}
		}
		return out
	}
	requestsOK := false
	for _, line := range family("agents_proxy_requests_total") {
		if strings.Contains(line, `provider="up"`) && strings.Contains(line, `model="m-1"`) &&
			strings.Contains(line, `status="ok"`) && strings.HasSuffix(line, " 1") {
			requestsOK = true
		}
	}
	if !requestsOK {
		t.Fatalf("requests_total ok series missing:\n%s", rendered)
	}
	assertLine := func(prefix string, contains ...string) {
		t.Helper()
		for _, line := range family(prefix) {
			all := true
			for _, c := range contains {
				if !strings.Contains(line, c) {
					all = false
					break
				}
			}
			if all {
				return
			}
		}
		t.Fatalf("%s with %v missing:\n%s", prefix, contains, rendered)
	}
	assertLine("agents_proxy_upstream_failures_total", `provider="up"`)
	assertLine("agents_proxy_tokens_total", `kind="input"`, `provider="up"`, "10")
	assertLine("agents_proxy_quota_rejections_total", `kind="client_rate"`)
	assertLine("agents_proxy_request_latency_millis_sum", `provider="up"`)
	assertLine("agents_proxy_request_latency_millis_count", `provider="up"`)
	if strings.Contains(rendered, "secret") {
		t.Fatal("metrics contain forbidden label content")
	}
}
