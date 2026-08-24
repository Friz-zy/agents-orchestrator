package application_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// newQuotaFixture wires a gateway whose single provider enforces the passed
// quotas, backed by an upstream whose behavior the test controls.
func newQuotaFixture(t *testing.T, maxConcurrent int, maxTokensPerMin int64,
	handler http.HandlerFunc) (*application.Gateway, *application.ProxyKeyService,
	*application.ProxyRegistry, *application.ProxyMetrics) {

	t.Helper()
	upstream := httptest.NewServer(handler)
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
	vault.values[ref] = []byte("quota-fixture-secret")
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true, CredentialRef: ref,
		Invoker: invoker, Streamer: invoker,
		MaxConcurrent: maxConcurrent, MaxTokensPerMin: maxTokensPerMin,
	}}); err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	metrics := application.NewProxyMetrics()
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(),
		keys, registry, application.NewAccounting(store, idgen.NewClock()))
	gateway.AttachMetrics(metrics)
	return gateway, keys, registry, metrics
}

// TestAccountingReservationGateIsAtomic proves an OPEN reservation counts
// against the budget before dispatch, and Confirm frees capacity.
func TestAccountingReservationGateIsAtomic(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	accounting := application.NewAccounting(store, idgen.NewClock())

	if err := accounting.Reserve(ctx, "c1", "p", 10, 6); err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	err = accounting.Reserve(ctx, "c2", "p", 10, 6)
	var terminal *domain.ProxyTerminalError
	if !errors.As(err, &terminal) || terminal.Code != domain.ProxyErrBudgetExhausted {
		t.Fatalf("expected budget_exhausted, got %v", err)
	}
	if err := accounting.Confirm(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if err := accounting.Reserve(ctx, "c2", "p", 10, 6); err != nil {
		t.Fatalf("reserve after confirm: %v", err)
	}
}

// TestProviderConcurrencyLimitFailsOverFast proves MaxConcurrent=1
// backpressure rejects the third request immediately with a retryable quota
// classification while the second request holds the only slot.
func TestProviderConcurrencyLimitFailsOverFast(t *testing.T) {
	var calls int32
	entered2 := make(chan struct{})
	var enterOnce2 sync.Once
	release2 := make(chan struct{})
	var releaseOnce2 sync.Once
	closeRelease2 := func() { releaseOnce2.Do(func() { close(release2) }) }
	t.Cleanup(closeRelease2)

	handler := func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			w.Write([]byte(`{"choices":[{"message":{"content":"one"}}]}`))
		default:
			enterOnce2.Do(func() { close(entered2) })
			<-release2
			w.Write([]byte(`{"choices":[{"message":{"content":"two"}}]}`))
		}
	}
	gateway, keys, _, metrics := newQuotaFixture(t, 1, 0, handler)
	ctx := context.Background()
	issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "p"})
	if err != nil {
		t.Fatal(err)
	}

	req := application.ChatRequest{Model: "senior",
		Messages: []ports.ProxyMessage{{Role: "user", Content: "a"}}}

	// First request: synchronous, acquires and frees the slot cleanly.
	if _, gerr := gateway.Complete(ctx, issued.Plaintext, req); gerr != nil {
		t.Fatalf("first complete: %v", gerr)
	}

	// Second request: takes the slot and blocks inside the fake upstream.
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		_, _ = gateway.Complete(ctx, issued.Plaintext, req)
	}()
	select {
	case <-entered2:
	case <-time.After(10 * time.Second):
		closeRelease2()
		t.Fatal("second request never reached the upstream")
	}

	// Third request must be rejected immediately (slot held by second).
	start := time.Now()
	_, thirdErr := gateway.Complete(ctx, issued.Plaintext, req)
	elapsed := time.Since(start)
	if thirdErr == nil || !strings.Contains(thirdErr.Error(), "rate_limited_quota") {
		t.Fatalf("expected rate_limited_quota rejection, got %v", thirdErr)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("rejection was not immediate: %s", elapsed)
	}

	found := false
	for _, line := range strings.Split(metrics.Render(), "\n") {
		if strings.HasPrefix(line, "agents_proxy_quota_rejections_total{") &&
			strings.Contains(line, `kind="provider_concurrent"`) {
			found = true
		}
	}
	if !found {
		t.Fatal("provider_concurrent rejection not counted")
	}

	closeRelease2()
	<-secondDone
}
