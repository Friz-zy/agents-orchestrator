package application_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type gatewayFixture struct {
	gateway     *application.Gateway
	keys        *application.ProxyKeyService
	registry    *application.ProxyRegistry
	store       ports.Store
	vault       *fakeVaultWithKeys
	upstreamURL string
}

// newGatewayFixture wires a Gateway against a caller-controlled fake
// OpenAI-compatible upstream with one enabled provider and one alias.
func newGatewayFixture(t *testing.T, handler http.HandlerFunc) *gatewayFixture {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	resolver := application.NewVaultCredentialResolver(vault)
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(), resolver)

	invoker, err := openaicompat.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{Scope: "project:proj_x", ID: "up-key"}
	err = registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: server.URL, ModelAllowlist: []string{"m-1"},
		Enabled: true, CredentialRef: ref, Invoker: invoker, Streamer: invoker,
	}})
	if err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	vault.values[ref] = []byte("gateway-upstream-secret")

	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(), keys, registry, nil)
	return &gatewayFixture{gateway: gateway, keys: keys, registry: registry, store: store, vault: vault, upstreamURL: server.URL}
}

func chatMessages() []ports.ProxyMessage {
	return []ports.ProxyMessage{{Role: "user", Content: "ping"}}
}

func TestGatewayCompleteHappyPathAndAudit(t *testing.T) {
	f := newGatewayFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"}}],
"usage":{"prompt_tokens":5,"completion_tokens":7}}`)
	})
	issued, err := f.keys.Issue(context.Background(), application.IssueKeyInput{Principal: "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	res, gerr := f.gateway.Complete(context.Background(), issued.Plaintext, application.ChatRequest{
		Model: "senior", Messages: chatMessages(),
	})
	if gerr != nil {
		t.Fatalf("complete: %v", gerr)
	}
	if res.Content != "pong" || res.Provider != "up" || res.Model != "m-1" {
		t.Fatalf("result wrong: %+v", res)
	}

	events, err := application.NewReadAudit(f.store).Execute(context.Background(), application.ReadAuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	var sawCompleted bool
	for _, e := range events {
		if e.Action == "proxy.request_completed" && strings.Contains(e.Detail, "provider=up") {
			sawCompleted = true
		}
		if strings.Contains(e.Detail+e.Action, "gateway-upstream-secret") {
			t.Fatal("audit leaks upstream credential")
		}
	}
	if !sawCompleted {
		t.Fatal("completion not audited")
	}
}

func TestGatewayAuthorizationMatrix(t *testing.T) {
	f := newGatewayFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"x"}}]}`)
	})
	scoped, err := f.keys.Issue(context.Background(), application.IssueKeyInput{
		Principal: "scoped", Aliases: []string{"senior"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// Direct provider/model pair outside scope.
	if _, gerr := f.gateway.Complete(ctx, scoped.Plaintext, application.ChatRequest{
		Model: "up/m-1", Messages: chatMessages(),
	}); gerr == nil || !strings.Contains(gerr.Error(), "outside client scope") {
		t.Fatalf("direct pair allowed on scoped key: %v", gerr)
	}
	// Unknown alias.
	if _, gerr := f.gateway.Complete(ctx, scoped.Plaintext, application.ChatRequest{
		Model: "ghost", Messages: chatMessages(),
	}); gerr == nil {
		t.Fatal("unknown alias accepted")
	}
	// Invalid raw key.
	if _, gerr := f.gateway.Complete(ctx, domain.ProxyKeyPrefix+"ffffffff",
		application.ChatRequest{Model: "senior", Messages: chatMessages()}); gerr == nil ||
		!strings.Contains(gerr.Error(), "authorization failed") {
		t.Fatalf("invalid key accepted: %v", gerr)
	}

	// Wildcard covers configured aliases but NOT direct pairs.
	wild, err := f.keys.Issue(ctx, application.IssueKeyInput{Principal: "wild"})
	if err != nil {
		t.Fatal(err)
	}
	if _, gerr := f.gateway.Complete(ctx, wild.Plaintext, application.ChatRequest{
		Model: "senior", Messages: chatMessages()}); gerr != nil {
		t.Fatalf("wildcard alias rejected: %v", gerr)
	}
	if _, gerr := f.gateway.Complete(ctx, wild.Plaintext, application.ChatRequest{
		Model: "up/m-1", Messages: chatMessages()}); gerr == nil {
		t.Fatal("wildcard granted direct upstream access")
	}
}

func TestGatewayRevokedKeyRejected(t *testing.T) {
	f := newGatewayFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"x"}}]}`)
	})
	issued, err := f.keys.Issue(context.Background(), application.IssueKeyInput{Principal: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.keys.Revoke(context.Background(), issued.Record.ID); err != nil {
		t.Fatal(err)
	}
	if _, gerr := f.gateway.Complete(context.Background(), issued.Plaintext,
		application.ChatRequest{Model: "senior", Messages: chatMessages()}); gerr == nil {
		t.Fatal("revoked key accepted")
	}
	// Double revocation surfaces instead of silently succeeding twice.
	if err := f.keys.Revoke(context.Background(), issued.Record.ID); err == nil {
		t.Fatal("double revoke succeeded")
	}
}

func TestGatewayAliasFailoverOrder(t *testing.T) {
	var calls int32
	f := newGatewayFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"boom"}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"recovered"}}],
"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	})
	// Second candidate points at the same recovering upstream; first fails 500.
	f.registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"fallback": {{Provider: "up", Model: "m-bad"}, {Provider: "up", Model: "m-1"}},
	})
	res, gerr := f.gateway.Complete(context.Background(), mustIssueKey(t, f), application.ChatRequest{
		Model: "fallback", Messages: chatMessages(),
	})
	if gerr != nil {
		t.Fatalf("failover failed: %v", gerr)
	}
	if res.Model != "m-1" || res.Content != "recovered" {
		t.Fatalf("failover result wrong: %+v", res)
	}
}

func TestGatewayRateLimitTrips(t *testing.T) {
	f := newGatewayFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"x"}}]}`)
	})
	issued, err := f.keys.Issue(context.Background(), application.IssueKeyInput{
		Principal: "limited", RatePerMin: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := application.ChatRequest{Model: "senior", Messages: chatMessages()}
	for i := 0; i < 2; i++ {
		if _, gerr := f.gateway.Complete(context.Background(), issued.Plaintext, req); gerr != nil {
			t.Fatalf("request %d failed before limit: %v", i+1, gerr)
		}
	}
	_, gerr := f.gateway.Complete(context.Background(), issued.Plaintext, req)
	if gerr == nil || !strings.Contains(gerr.Error(), "rate_limited_client") {
		t.Fatalf("expected rate limit trip, got %v", gerr)
	}
}

// mustIssueKey issues a wildcard key through the fixture's service.
func mustIssueKey(t *testing.T, f *gatewayFixture) string {
	t.Helper()
	issued, err := f.keys.Issue(context.Background(), application.IssueKeyInput{Principal: "runner"})
	if err != nil {
		t.Fatal(err)
	}
	return issued.Plaintext
}
