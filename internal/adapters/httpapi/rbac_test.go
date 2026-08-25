package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestRBACKeyRoleMatrix drives the Phase-5.2-RBAC role model through the real
// handler stack: viewer is read-only, operator can invoke, and role checks
// precede any upstream dispatch.
func TestRBACKeyRoleMatrix(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],
"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	defer upstream.Close()

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultForProxy{values: map[domain.SecretRef][]byte{}}
	resolver := application.NewVaultCredentialResolver(vault)
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(), resolver)
	invoker, err := openaicompat.New(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{Scope: "project:p", ID: "k"}
	vault.values[ref] = []byte("k")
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
	p1 := &bootstrap.Phase1{ProxyRegistry: registry, ProxyKeys: keys,
		ProxyGateway: gateway}

	httpHandler := New(p1, "127.0.0.1:0", nil).Handler()
	httpSrv := httptest.NewServer(httpHandler)
	defer httpSrv.Close()

	keyFor := func(role string) string {
		t.Helper()
		issued, err := keys.Issue(ctx, application.IssueKeyInput{
			Principal: "p-" + role, Aliases: []string{"senior"}, Role: role,
		})
		if err != nil {
			t.Fatalf("issue %s: %v", role, err)
		}
		return issued.Plaintext
	}
	viewer := keyFor(domain.ProxyRoleViewer)
	operator := keyFor(domain.ProxyRoleOperator)

	do := func(key, method, path, body string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		httpHandler.ServeHTTP(rec, req)
		return rec
	}

	// Viewer: read surfaces OK, invoke forbidden with insufficient_role.
	if rec := do(viewer, "GET", "/v1/models", ""); rec.Code != 200 {
		t.Fatalf("viewer models: %d", rec.Code)
	}
	rec := do(viewer, "POST", "/v1/chat/completions",
		`{"model":"senior","messages":[{"role":"user","content":"x"}]}`)
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if rec.Code != 403 || env.Error.Code != "insufficient_role" {
		t.Fatalf("viewer completion wrong: %d %s", rec.Code, rec.Body.String())
	}

	// Operator: invocation allowed.
	rec = do(operator, "POST", "/v1/chat/completions",
		`{"model":"senior","messages":[{"role":"user","content":"x"}]}`)
	if rec.Code != 200 {
		t.Fatalf("operator completion: %d %s", rec.Code, rec.Body.String())
	}

	// MCP tool invocation also requires operator rank; the role gate must
	// precede server-existence checks.
	mcpReq := `{"name":"echo","arguments":{}}`
	rec = do(viewer, "POST", "/v1/mcp/srv/tools/call", mcpReq)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "insufficient_role") {
		t.Fatalf("viewer mcp call wrong: %d %s", rec.Code, rec.Body.String())
	}
}
