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

// TestProxyV1Endpoints drives the Stage 5.2 client surface end to end:
// /v1/models filtered by key scope, /v1/chat/completions returning the
// OpenAI wire shape, OpenAI-style error envelopes, and the streaming guard.
func TestProxyV1Endpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("upstream path = %q", r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "m-1" {
			t.Errorf("upstream model = %v", body["model"])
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
	gateway := application.NewGateway(store, idgen.NewGenerator(), idgen.NewClock(), keys, registry)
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

	// Streaming is explicitly outside this compatibility slice.
	streamReq, _ := http.NewRequest("POST", httpSrv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"senior","messages":[{"role":"user","content":"x"}],"stream":true}`))
	streamReq.Header.Set("Authorization", "Bearer "+issued.Plaintext)
	streamReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("streaming guard status = %d", resp.StatusCode)
	}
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
