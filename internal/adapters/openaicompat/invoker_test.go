package openaicompat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

const testCredential = "sk-test-secret-value-123"

func baseRequest() ports.ProviderInvocationRequest {
	return ports.ProviderInvocationRequest{
		CorrelationID: "corr-1", Provider: "p", Model: "m-1", ClientPrincipal: "client",
		Messages: []ports.ProxyMessage{{Role: "user", Content: "hello"}},
	}
}

func TestInvokeSuccess(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer text"}}],
"usage":{"prompt_tokens":12,"completion_tokens":34,"prompt_tokens_details":{"cached_tokens":3}}}`)
	}))
	defer server.Close()
	inv, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	res, err := inv.Invoke(context.Background(), baseRequest(), []byte(testCredential))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if res.Content != "answer text" || !res.UsageReported ||
		res.InputTokens != 12 || res.OutputTokens != 34 || res.CachedTokens != 3 {
		t.Fatalf("result wrong: %+v", res)
	}
	if gotAuth != "Bearer "+testCredential {
		t.Fatalf("authorization header wrong: %q", gotAuth)
	}
}

func TestInvokeErrorClassificationSanitized(t *testing.T) {
	upstreamBody := "upstream says: your key sk-test-secret-value-123 is bad"
	cases := []struct {
		status    int
		wantCode  domain.ProxyErrorCode
		retryable bool
	}{
		{http.StatusUnauthorized, domain.ProxyErrUpstreamAuth, false},
		{http.StatusForbidden, domain.ProxyErrUpstreamAuth, false},
		{http.StatusTooManyRequests, domain.ProxyErrRateLimitedQuota, true},
		{http.StatusInternalServerError, domain.ProxyErrNoHealthyCandidate, true},
		{http.StatusBadRequest, domain.ProxyErrUpstreamBadResponse, false},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, upstreamBody, tc.status)
		}))
		inv, _ := New(server.URL)
		_, err := inv.Invoke(context.Background(), baseRequest(), []byte(testCredential))
		server.Close()
		var ce *classifiedError
		if !errors.As(err, &ce) {
			t.Fatalf("status %d: expected classified error, got %v", tc.status, err)
		}
		if ce.code != tc.wantCode || ce.retryable != tc.retryable {
			t.Fatalf("status %d: code=%s retryable=%t", tc.status, ce.code, ce.retryable)
		}
		if strings.Contains(err.Error(), testCredential) || strings.Contains(err.Error(), "your key") {
			t.Fatalf("status %d: error leaks upstream body: %q", tc.status, err.Error())
		}
	}
}

func TestInvokeMalformedAndOversizedBodies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{not json"))
	}))
	inv, _ := New(server.URL)
	if _, err := inv.Invoke(context.Background(), baseRequest(), []byte(testCredential)); err == nil {
		t.Fatal("malformed body accepted")
	} else if strings.Contains(err.Error(), "{not json") {
		t.Fatal("error leaks body content")
	}
	server.Close()

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, maxResponseBody+16))
	}))
	defer big.Close()
	inv2, _ := New(big.URL)
	_, err := inv2.Invoke(context.Background(), baseRequest(), []byte(testCredential))
	var ce *classifiedError
	if !errors.As(err, &ce) || ce.code != domain.ProxyErrUpstreamBadResponse {
		t.Fatalf("oversized body classification wrong: %v", err)
	}
}

func sseHandler(t *testing.T, chunks []string, terminate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, c := range chunks {
			io.WriteString(w, "data: "+c+"\n\n")
			flusher.Flush()
		}
		if terminate {
			io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
		}
	}
}

func collectStream(t *testing.T, inv *Invoker) (string, ports.ProviderStreamEvent, error) {
	t.Helper()
	var sb strings.Builder
	var final ports.ProviderStreamEvent
	err := inv.InvokeStream(context.Background(), baseRequest(), []byte(testCredential),
		func(ev ports.ProviderStreamEvent) error {
			if ev.Delta != "" {
				sb.WriteString(ev.Delta)
			}
			if ev.Finished {
				final = ev
			}
			return nil
		})
	return sb.String(), final, err
}

func TestInvokeStreamSuccess(t *testing.T) {
	server := httptest.NewServer(sseHandler(t, []string{
		`{"choices":[{"delta":{"content":"hel"}}]}`,
		`{"choices":[{"delta":{"content":"lo"}}]}`,
	}, true))
	defer server.Close()
	inv, _ := New(server.URL)
	deltas, final, err := collectStream(t, inv)
	if err != nil || deltas != "hello" || !final.Finished || final.Error_Code != "" {
		t.Fatalf("stream wrong: deltas=%q final=%+v err=%v", deltas, final, err)
	}
}

// TestInvokeStreamInterrupted pins the no-silent-replay rule at the adapter
// layer: a stream that breaks before [DONE] surfaces as an interrupted-stream
// failure instead of a clean finish.
func TestInvokeStreamInterrupted(t *testing.T) {
	server := httptest.NewServer(sseHandler(t, []string{
		`{"choices":[{"delta":{"content":"par"}}]}`,
	}, false))
	defer server.Close()
	inv, _ := New(server.URL)
	_, final, err := collectStream(t, inv)
	if err != nil {
		t.Fatalf("transport error unexpected: %v", err)
	}
	if !final.Finished || final.Error_Code != domain.ProxyErrStreamInterrupted {
		t.Fatalf("expected interrupted finish, got %+v", final)
	}
}

func TestInvokeStreamHTTPErrorClassified(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied "+testCredential, http.StatusUnauthorized)
	}))
	defer server.Close()
	inv, _ := New(server.URL)
	err := inv.InvokeStream(context.Background(), baseRequest(), []byte(testCredential),
		func(ports.ProviderStreamEvent) error { return nil })
	var ce *classifiedError
	if !errors.As(err, &ce) || ce.code != domain.ProxyErrUpstreamAuth {
		t.Fatalf("classification wrong: %v", err)
	}
	if strings.Contains(err.Error(), testCredential) {
		t.Fatal("stream error leaks credential")
	}
}

func TestListModelsDiscovery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		io.WriteString(w, `{"data":[{"id":"m-1"},{"id":"m-2"},{"id":""}]}`)
	}))
	defer server.Close()
	inv, _ := New(server.URL)
	models, err := inv.ListModels(context.Background(), []byte(testCredential))
	if err != nil {
		t.Fatalf("discovery: %v", err)
	}
	if len(models) != 2 || models[0].Model != "m-1" || models[1].Model != "m-2" {
		t.Fatalf("models = %+v", models)
	}
}

var (
	_ ports.ProviderInvoker          = (*Invoker)(nil)
	_ ports.StreamingProviderInvoker = (*Invoker)(nil)
)
