package application_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/oauth"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestGatewayAutoRefreshOnUpstreamAuth covers the Phase 5.1 follow-up end to
// end: an expired OAuth access token gets a 401 from the upstream, the
// gateway refreshes via the bound profile and retries the same candidate.
func TestGatewayAutoRefreshOnUpstreamAuth(t *testing.T) {
	var mu sync.Mutex
	validBearer := "fresh-access-v2"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		valid := validBearer
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"authorized-after-refresh"}}]}`))
	}))
	defer upstream.Close()

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vault.values[domain.SecretRef{Scope: "oauth:codex-like", ID: "access_token"}] =
			[]byte("fresh-access-v2")
		w.Write([]byte(`{"access_token":"fresh-access-v2","expires_in":3600}`))
	}))
	defer idp.Close()

	clock := idgen.NewClock()
	oauthMgr := application.NewOAuthManager(store, idgen.NewGenerator(), clock, vault,
		map[string]oauth.Profile{"codex-like": {TokenURL: idp.URL, ClientID: "c"}},
		map[string]string{"codex-like": "device"})
	// Seed an EXPIRED access token plus a usable refresh token.
	vault.values[domain.SecretRef{Scope: "oauth:codex-like", ID: "access_token"}] =
		[]byte("stale-access-v1")
	vault.values[domain.SecretRef{Scope: "oauth:codex-like", ID: "refresh_token"}] =
		[]byte("refresh-v1")

	fallback := application.NewVaultCredentialResolver(vault)
	resolver := application.NewOAuthAwareResolver(fallback, oauthMgr,
		map[string]string{"up": "codex-like"})
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), clock, resolver)
	invoker, err := openaicompat.New(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true,
		CredentialRef: domain.SecretRef{Scope: "project:p", ID: "ignored"},
		OAuthProfile:  "codex-like",
		Invoker:       invoker, Streamer: invoker,
	}}); err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), clock)
	gateway := application.NewGateway(store, idgen.NewGenerator(), clock,
		keys, registry, application.NewAccounting(store, clock))
	gateway.AttachOAuth(oauthMgr)
	issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "p"})
	if err != nil {
		t.Fatal(err)
	}

	res, gerr := gateway.Complete(ctx, issued.Plaintext, application.ChatRequest{
		Model: "senior", Messages: []ports.ProxyMessage{{Role: "user", Content: "x"}},
	})
	if gerr != nil {
		t.Fatalf("auto-refresh completion failed: %v", gerr)
	}
	if !strings.Contains(res.Content, "authorized-after-refresh") {
		t.Fatalf("unexpected content after refresh: %+v", res)
	}

	statuses := oauthMgr.Status(ctx)
	if statuses[0].State != "active" || !statuses[0].LastRefresh {
		t.Fatalf("oauth status wrong: %+v", statuses[0])
	}
}
