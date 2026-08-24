package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCatalogParseMatchAndNanoMath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[
{"id":"openai/gpt-4o","pricing":{"prompt":"0.0000025","completion":"0.00001"}},
{"id":"anthropic/claude-sonnet-4","pricing":{"prompt":"0.000003","completion":"0.000015"}},
{"id":"free-model","pricing":{"prompt":"0","completion":"0"}},
{"id":"broken","pricing":{"prompt":"NaN","completion":"x"}}
]}`))
	}))
	defer server.Close()
	c := New(server.URL)
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	p, ok := c.Lookup("openai/gpt-4o")
	if !ok || p.InputNanoPerToken != 2500 || p.OutputNanoPerToken != 10000 {
		t.Fatalf("exact lookup wrong: %+v ok=%v", p, ok)
	}
	// Gateway references carry a different provider prefix: suffix match.
	p, ok = c.Lookup("gateway-x/gpt-4o")
	if !ok || p.InputNanoPerToken != 2500 {
		t.Fatalf("suffix lookup failed: %+v ok=%v", p, ok)
	}
	p, _ = c.Lookup("free-model")
	if p.InputNanoPerToken != 0 || p.OutputNanoPerToken != 0 {
		t.Fatalf("zero-price model wrong: %+v", p)
	}
	if _, ok := c.Lookup("unknown"); ok {
		t.Fatal("unknown model reported priced")
	}
	if _, ok = c.Lookup("broken"); ok {
		t.Fatal("malformed entry accepted")
	}
}

func TestCatalogSnapshotRetentionOnFailedRefresh(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"data":[{"id":"m","pricing":{"prompt":"0.001","completion":"0.002"}}]}`))
	}))
	defer server.Close()

	ctx := context.Background()
	c := New(server.URL)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	fail.Store(true)
	if err := c.Refresh(ctx); err == nil {
		t.Fatal("failing refresh unexpectedly succeeded")
	}
	// The previous snapshot survives a failed refresh.
	if p, ok := c.Lookup("m"); !ok || p.InputNanoPerToken != 1000000 {
		t.Fatalf("snapshot lost after failed refresh: %+v ok=%v", p, ok)
	}
}
