package httpapi

import (
	"context"
	"encoding/json"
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
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestProxyV1Endpoints drives the Stage 5.2 client surface end to end:
// /v1/models filtered by key scope, /v1/chat/completions returning the
// OpenAI wire shape, OpenAI-style error envelopes, and the streaming guard.
func TestProxyV1Endpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("upstream path = %q", r.URL.Path)
		}
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "m-1" {
			t.Errorf("upstream model = %v", body.Model)
		}
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			if f, ok := w.(http.Flusher); ok {
				w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"gateway says hi\"}}]}\n\n"))
				f.Flush()
				w.Write([]byte("data: [DONE]\n\n"))
				f.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"gateway says hi"}}],
"usage":{"prompt_tokens":3,"completion_tokens":4}}`))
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
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true, CredentialRef: ref,
		Invoker: invoker, Streamer: invoker,
	}}); err != nil {
		t.Fatal(err)
	}
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	vault.values[ref] = []byte("httpapi-e2e-upstream-secret")

	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(), keys, registry, nil)
	p1 := &bootstrap.Phase1{ProxyRegistry: registry, ProxyKeys: keys, ProxyGateway: gateway}

	httpSrv := httptest.NewServer(New(p1, "127.0.0.1:0", nil).Handler())
	defer httpSrv.Close()

	issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "opencode"})
	if err != nil {
		t.Fatal(err)
	}

	// /v1/models lists the configured alias for a valid key.
	modelsReq, _ := http.NewRequest("GET", httpSrv.URL+"/v1/models", nil)
	modelsReq.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	resp, err := http.DefaultClient.Do(modelsReq)
	if err != nil {
		t.Fatal(err)
	}
	var modelsBody struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&modelsBody)
	resp.Body.Close()
	if resp.StatusCode != 200 || modelsBody.Object != "list" || len(modelsBody.Data) == 0 || modelsBody.Data[0].ID != "senior" {
		t.Fatalf("models response wrong: status=%d body=%+v", resp.StatusCode, modelsBody)
	}

	payload := `{"model":"senior","messages":[{"role":"user","content":"hi"}]}`
	chatReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(payload))
	chatReq.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	chatReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatal(err)
	}
	var completion struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&completion)
	resp.Body.Close()
	if resp.StatusCode != 200 || completion.Object != "chat.completion" ||
		len(completion.Choices) != 1 || completion.Choices[0].Message.Content != "gateway says hi" ||
		completion.Choices[0].FinishReason != "stop" || completion.Usage.TotalTokens != 7 {
		t.Fatalf("completion wrong: status=%d %+v", resp.StatusCode, completion)
	}
	if !strings.HasPrefix(completion.ID, "chatcmpl-") {
		t.Fatalf("completion id format wrong: %q", completion.ID)
	}

	// Bad key produces the OpenAI error envelope with 401.
	badReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(payload))
	badReq.Header.Set("Authorization", "Bearer "+domain.ProxyKeyPrefix+"deadbeef")
	badReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Error struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&envelope)
	resp.Body.Close()
	if resp.StatusCode != 401 || envelope.Error.Code != "invalid_api_key" {
		t.Fatalf("bad key envelope wrong: status=%d %+v", resp.StatusCode, envelope)
	}

	// Streaming returns canonical chat.completion.chunk deltas and [DONE].
	streamReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"senior","messages":[{"role":"user","content":"hi"}],"stream":true}`))
	streamReq.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	streamReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	sseBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Logf("stream failure body: %s", string(sseBody))
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status/content-type wrong: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	body := string(sseBody)
	if !strings.Contains(body, `"object":"chat.completion.chunk"`) ||
		!strings.Contains(body, `"content":"gateway says hi"`) ||
		!strings.Contains(body, `"finish_reason":"stop"`) ||
		!strings.Contains(body, "data: [DONE]") {
		t.Fatalf("stream body missing expected frames:\n%s", body)
	}

	// Upstream break before [DONE]: documented error event then [DONE], no
	// silent replay (ADR-017 rule).
	// Broken upstream: one valid delta, then a malformed SSE payload. The
	// adapter flags abnormal termination; with deltas already delivered the
	// gateway must surface stream_interrupted instead of replaying.
	brokenUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"par\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		io.WriteString(w, "data: not-json-at-all\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	defer brokenUpstream.Close()
	brokenBase := brokenUpstream.URL

	registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "broken", BaseURL: brokenBase, Enabled: true,
		CredentialRef: domain.SecretRef{Scope: "project:p", ID: "k"},
		Invoker:       mustInvokerFull(t, brokenBase),
		Streamer:      mustStreamerFull(t, brokenBase),
	}})
	registry.SeedAliases(map[string][]ports.RoutingCandidate{
		"fragile": {{Provider: "broken", Model: "m-1"}},
	})
	streamReq2, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"fragile","messages":[{"role":"user","content":"x"}],"stream":true}`))
	streamReq2.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	streamReq2.Header.Set("Content-Type", "application/json")
	brokenStart := time.Now()
	resp2, err := http.DefaultClient.Do(streamReq2)
	if err != nil {
		t.Fatal(err)
	}
	brokenBody, _ := io.ReadAll(resp2.Body)
	t.Logf("broken stream elapsed=%s", time.Since(brokenStart))
	resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("interrupted stream status = %d", resp2.StatusCode)
	}
	if !strings.Contains(string(brokenBody), "proxy_error") ||
		!strings.Contains(string(brokenBody), "data: [DONE]") {
		t.Fatalf("interrupted stream lacks error envelope/[DONE]:\n%s", brokenBody)
	}
}

func mustInvokerFull(t *testing.T, baseURL string) ports.ProviderInvoker {
	t.Helper()
	inv, err := openaicompat.New(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func mustStreamerFull(t *testing.T, baseURL string) ports.StreamingProviderInvoker {
	t.Helper()
	inv, err := openaicompat.New(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// fakeVaultForProxy is a minimal SecretVault double for handler tests.
type fakeVaultForProxy struct {
	values map[domain.SecretRef][]byte
}

func (v *fakeVaultForProxy) Put(context.Context, domain.SecretRef, []byte) error { return nil }
func (v *fakeVaultForProxy) List(context.Context) ([]domain.SecretRef, error)    { return nil, nil }
func (v *fakeVaultForProxy) ValidateNoSecretMaterial(context.Context, []domain.SecretRef, []string) error {
	return nil
}
func (v *fakeVaultForProxy) Resolve(_ context.Context, ref domain.SecretRef) ([]byte, error) {
	if value, ok := v.values[ref]; ok {
		return append([]byte(nil), value...), nil
	}
	return nil, domain.ErrEmptyID
}

// TestProxyUsageAndMetricsEndpoints covers Stage 5.4 visibility surfaces:
// the client /v1/usage scoping, the admin aggregate endpoint, and the opt-in
// Prometheus /metrics exposition (absent unless enabled).
func TestProxyUsageAndMetricsEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"x"}}],
"usage":{"prompt_tokens":2,"completion_tokens":5}}`))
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
		"senior": {{Provider: "up", Model: "m-1"}},
	})
	metrics := application.NewProxyMetrics()
	keys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(),
		keys, registry, application.NewAccounting(store, idgen.NewClock()))
	gateway.AttachMetrics(metrics)
	p1 := &bootstrap.Phase1{ProxyRegistry: registry, ProxyKeys: keys,
		ProxyGateway: gateway, ProxyMetrics: metrics}

	httpSrv := httptest.NewServer(New(p1, "127.0.0.1:0", nil).Handler())
	defer httpSrv.Close()

	issued, err := keys.Issue(ctx, application.IssueKeyInput{Principal: "client-a"})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"model":"senior","messages":[{"role":"user","content":"hi"}]}`
	req, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// Client usage view: own records only.
	usageReq, _ := http.NewRequest("GET", httpSrv.URL+"/v1/usage", nil)
	usageReq.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	resp, err = http.DefaultClient.Do(usageReq)
	if err != nil {
		t.Fatal(err)
	}
	var usageBody struct {
		Data []struct {
			CorrelationID string `json:"correlation_id"`
			Status        string `json:"status"`
			InputTokens   int64  `json:"input_tokens"`
		} `json:"data"`
	}
	rawUsage, _ := io.ReadAll(resp.Body)
	t.Logf("usage body: %s", string(rawUsage))
	_ = json.NewDecoder(strings.NewReader(string(rawUsage))).Decode(&usageBody)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(usageBody.Data) != 1 ||
		usageBody.Data[0].Status != "ok" || usageBody.Data[0].InputTokens != 2 {
		t.Fatalf("client usage wrong: status=%d %+v", resp.StatusCode, usageBody)
	}

	// Admin aggregate spans principals.
	adminResp, err := http.DefaultClient.Get(httpSrv.URL + "/api/v1/proxy/admin/usage")
	if err != nil {
		t.Fatal(err)
	}
	adminBody, _ := io.ReadAll(adminResp.Body)
	adminResp.Body.Close()
	if !strings.Contains(string(adminBody), `"principal":"client-a"`) {
		t.Fatalf("admin usage missing principal:\n%s", adminBody)
	}

	// Metrics endpoint enabled → exposition contains counters.
	mResp, err := http.DefaultClient.Get(httpSrv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	if mResp.StatusCode != 200 ||
		!strings.Contains(string(mBody), `agents_proxy_requests_total`) {
		t.Fatalf("metrics exposition wrong: %d\n%s", mResp.StatusCode, mBody)
	}

	// Disabled proxy metrics: a fresh server without the registry renders 404.
	p1Disabled := &bootstrap.Phase1{}
	disabledSrv := httptest.NewServer(New(p1Disabled, "127.0.0.1:0", nil).Handler())
	defer disabledSrv.Close()
	if r2, err := http.DefaultClient.Get(disabledSrv.URL + "/metrics"); err != nil {
		t.Fatal(err)
	} else if r2.StatusCode != http.StatusNotFound && r2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("disabled /metrics unexpected status %d", r2.StatusCode)
	} else {
		r2.Body.Close()
	}
}

// TestProxyMCPEndpoints covers Stage 5.5 over the real handler stack:
// allowlisted tools listing, tool call, denial of non-allowlisted tools,
// and unauthenticated rejection.
func TestProxyMCPEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mcp-upstream-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]string{
				{"name": "echo", "description": "d"},
				{"name": "secret-tool", "description": "not allowlisted"},
			}}
		case "tools/call":
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": "called-ok"}}}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer upstream.Close()

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultForProxy{values: map[domain.SecretRef][]byte{}}
	registry := application.NewMCPServerRegistry(store, idgen.NewGenerator(), idgen.NewClock())
	err = registry.SeedFromConfig(ctx, []application.ConfiguredMCPServer{{
		Name: "srv", Transport: "http", URL: upstream.URL,
		Credential:   []byte("mcp-upstream-secret"),
		ProjectScope: "project:p",
		AllowedTools: []string{"echo"},
		Enabled:      true,
	}})
	if err != nil {
		t.Fatal(err)
	}

	proxyKeys := application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock())
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(),
		proxyKeys, nil, nil)
	p1 := &bootstrap.Phase1{ProxyKeys: proxyKeys, ProxyGateway: gateway,
		ProxyRegistry: application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(),
			application.NewVaultCredentialResolver(vault)),
		MCPRegistry: registry}
	httpSrv := httptest.NewServer(New(p1, "127.0.0.1:0", nil).Handler())
	defer httpSrv.Close()

	scoped, err := proxyKeys.Issue(ctx, application.IssueKeyInput{
		Principal: "agent", Aliases: []string{"mcp/srv"},
	})
	if err != nil {
		t.Fatal(err)
	}

	listReq, _ := http.NewRequest("GET", httpSrv.URL+"/v1/mcp/srv/tools", nil)
	listReq.Header.Set("Authorization", "Bearer "+scoped.Plaintext)
	resp, err := http.DefaultClient.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	listBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.Contains(string(listBody), "secret-tool") ||
		!strings.Contains(string(listBody), `"echo"`) {
		t.Fatalf("tools list wrong: %d\n%s", resp.StatusCode, listBody)
	}

	callReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/mcp/srv/tools/call",
		strings.NewReader(`{"name":"echo","arguments":{"x":1}}`))
	callReq.Header.Set("Authorization", "Bearer "+scoped.Plaintext)
	callReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(callReq)
	if err != nil {
		t.Fatal(err)
	}
	callBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(callBody), "called-ok") {
		t.Fatalf("call wrong: %d\n%s", resp.StatusCode, callBody)
	}

	denyReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/mcp/srv/tools/call",
		strings.NewReader(`{"name":"secret-tool","arguments":{}}`))
	denyReq.Header.Set("Authorization", "Bearer "+scoped.Plaintext)
	denyReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(denyReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 || !strings.Contains(resp.Header.Get("Content-Type"), "json") {
		t.Fatalf("denied tool status = %d", resp.StatusCode)
	}

	noAuth, _ := http.NewRequest("GET", httpSrv.URL+"/v1/mcp/srv/tools", nil)
	resp, err = http.DefaultClient.Do(noAuth)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("unauthenticated status = %d", resp.StatusCode)
	}
}

// TestProxyAdminProvidersEndpoint covers the Phase 5.4 operator health view:
// credential states merged with breaker snapshots per provider.
func TestProxyAdminProvidersEndpoint(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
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
	ref := domain.SecretRef{Scope: "project:p", ID: "k"}
	vault.values[ref] = []byte("k")
	inv, err := openaicompat.New(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{{
		Name: "up", BaseURL: upstream.URL, Enabled: true,
		CredentialRef: ref, Invoker: inv, Streamer: inv,
	}}); err != nil {
		t.Fatal(err)
	}
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(),
		application.NewProxyKeyService(store, idgen.NewGenerator(), idgen.NewClock()),
		registry, application.NewAccounting(store, idgen.NewClock()))
	gateway.ResetBreaker("up") // ensure clean state exists in the snapshot
	p1 := &bootstrap.Phase1{ProxyRegistry: registry, ProxyGateway: gateway}

	httpSrv := httptest.NewServer(New(p1, "127.0.0.1:0", nil).Handler())
	defer httpSrv.Close()
	resp, err := http.DefaultClient.Get(httpSrv.URL + "/api/v1/proxy/admin/providers")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"credential_state":"configured"`) ||
		!strings.Contains(string(body), `"breaker":"closed"`) {
		t.Fatalf("admin providers view wrong: %d\n%s", resp.StatusCode, body)
	}
}
