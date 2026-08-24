package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestStreamAbortSurfacesInterruptedFast measures how fast a hard-aborted upstream
// surfaces as an interrupted-stream terminal error through the gateway.
func TestStreamAbortSurfacesInterruptedFast(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"delta":{"content":"par"}}]}`+"\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	}))
	defer upstream.Close()

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	vault := &fakeVaultForProxy{values: map[domain.SecretRef][]byte{}}
	resolver := application.NewVaultCredentialResolver(vault)
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(), resolver)
	inv, err := openaicompat.New(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{Scope: "project:p", ID: "k"}
	vault.values[ref] = []byte("k")
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true,
		CredentialRef: ref, Invoker: inv, Streamer: inv,
	}}); err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"fragile": {{Provider: "up", Model: "m-1"}},
	})
	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(), keys, registry, nil)
	issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "probe"})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	var sb strings.Builder
	result, streamErr := gateway.StreamComplete(ctx, issued.Plaintext,
		application.ChatRequest{
			Model:    "fragile",
			Messages: []ports.ProxyMessage{{Role: "user", Content: "x"}},
		},
		func(delta string) error { sb.WriteString(delta); return nil })
	elapsed := time.Since(start)
	t.Logf("elapsed=%s deltas=%q provider=%q err=%v",
		elapsed, sb.String(), providerOf(result), streamErr)
	if elapsed > 10*time.Second {
		t.Fatalf("abort surfaced too slowly: %s", elapsed)
	}
	if sb.String() != "par" {
		t.Fatalf("deltas = %q", sb.String())
	}
	var terminal *domain.ProxyTerminalError
	if !errors.As(streamErr, &terminal) || terminal.Code != domain.ProxyErrStreamInterrupted {
		t.Fatalf("expected stream_interrupted terminal, got %v", streamErr)
	}
}

func providerOf(r *application.StreamResult) string {
	if r == nil {
		return ""
	}
	return r.Provider
}
