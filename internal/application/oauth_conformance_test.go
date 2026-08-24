package application_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/oauth"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// fakeIdP is a configurable OAuth IdP covering device authorization, token
// issuance and refresh-with-rotation — the Phase 20 conformance target.
type fakeIdP struct {
	server        *httptest.Server
	mu            sync.Mutex
	pending       int
	refreshCalls  int
	lastRefreshIn string
	issuedAccess  []string
}

func (f *fakeIdP) start(t *testing.T) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{
			"device_code":      "dev-code-1",
			"user_code":        "ABCD-EFGH",
			"verification_uri": "https://idp.example/activate",
			"interval":         0,
			"expires_in":       600,
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		switch r.PostFormValue("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			if f.pending > 0 {
				f.pending--
				f.mu.Unlock()
				w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			f.issuedAccess = append(f.issuedAccess, "access-v1")
			f.mu.Unlock()
			w.Write([]byte(`{"access_token":"access-v1","refresh_token":"refresh-v1","expires_in":3600}`))
		case "refresh_token":
			f.refreshCalls++
			f.lastRefreshIn = r.PostFormValue("refresh_token")
			token := "access-v" + itoa(f.refreshCalls+1)
			rotated := "refresh-v" + itoa(f.refreshCalls+1)
			f.issuedAccess = append(f.issuedAccess, token)
			f.mu.Unlock()
			w.Write([]byte(`{"access_token":"` + token + `","refresh_token":"` + rotated + `","expires_in":3600}`))
		default:
			f.mu.Unlock()
			w.Write([]byte(`{"error":"unsupported_grant_type"}`))
		}
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func newOAuthFixture(t *testing.T, idp *fakeIdP) (*application.OAuthManager, ports.Store, *fakeVaultWithKeys) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	manager := application.NewOAuthManager(store, idgen.NewGenerator(), idgen.NewClock(),
		vault, map[string]oauth.Profile{
			"codex-like": {AuthURL: idp.server.URL + "/device",
				TokenURL: idp.server.URL + "/token", ClientID: "test-client"},
		}, map[string]string{"codex-like": "device"})
	return manager, store, vault
}

func TestOAuthDeviceFlowConformance(t *testing.T) {
	idp := &fakeIdP{}
	idp.start(t)
	idp.pending = 1 // first poll pending, second approves
	manager, store, vault := newOAuthFixture(t, idp)
	ctx := context.Background()

	start, err := manager.BeginDeviceFlow(ctx, "codex-like")
	if err != nil || start.UserCode != "ABCD-EFGH" {
		t.Fatalf("device start wrong: %+v err=%v", start, err)
	}

	if err := manager.CompleteDeviceFlow(ctx, "codex-like", start.DeviceCode); err == nil ||
		!strings.Contains(err.Error(), "pending") {
		t.Fatalf("expected pending, got %v", err)
	}
	if err := manager.CompleteDeviceFlow(ctx, "codex-like", start.DeviceCode); err != nil {
		t.Fatalf("complete: %v", err)
	}
	scope := application.OAuthScopePrefix + "codex-like"
	if v := vault.values[domain.SecretRef{Scope: scope, ID: "access_token"}]; string(v) != "access-v1" {
		t.Fatalf("access token not stored: %q", v)
	}
	if v := vault.values[domain.SecretRef{Scope: scope, ID: "refresh_token"}]; string(v) != "refresh-v1" {
		t.Fatalf("refresh token not stored: %q", v)
	}

	if err := manager.Refresh(ctx, "codex-like"); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if idp.lastRefreshIn != "refresh-v1" {
		t.Fatalf("IdP received refresh=%q", idp.lastRefreshIn)
	}
	if v := vault.values[domain.SecretRef{Scope: scope, ID: "refresh_token"}]; string(v) != "refresh-v2" {
		t.Fatalf("rotated refresh not persisted: %q", v)
	}
	if v := vault.values[domain.SecretRef{Scope: scope, ID: "access_token"}]; string(v) != "access-v2" {
		t.Fatalf("rotated access not persisted: %q", v)
	}

	events, err := application.NewReadAudit(store).Execute(ctx, application.ReadAuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	sawStart, sawStored, sawRotated := false, false, false
	for _, e := range events {
		switch e.Action {
		case "proxy.oauth_login_started":
			sawStart = true
		case "proxy.oauth_tokens_stored":
			sawStored = true
			if strings.Contains(e.Detail, "source=refresh") {
				sawRotated = true
			}
		}
	}
	if !sawStart || !sawStored || !sawRotated {
		t.Fatalf("audit incomplete: start=%v stored=%v rotated=%v", sawStart, sawStored, sawRotated)
	}
}

// TestOAuthCodeCallbackFlow drives BeginCodeCallback end to end by acting as
// the browser against the loopback listener.
func TestOAuthCodeCallbackFlow(t *testing.T) {
	var tokenCalls int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		w.Write([]byte(`{"access_token":"cb-access","refresh_token":"cb-refresh","expires_in":600}`))
	}))
	defer upstream.Close()

	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	manager := application.NewOAuthManager(store, idgen.NewGenerator(), idgen.NewClock(),
		vault, map[string]oauth.Profile{
			"browser-provider": {AuthURL: upstream.URL + "/authorize",
				TokenURL: upstream.URL + "/token", ClientID: "cb-client"},
		}, map[string]string{"browser-provider": "code_local_callback"})

	session, err := manager.BeginCodeCallback(ctx, "browser-provider")
	if err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- session.Wait(ctx) }()

	u, _ := url.Parse(session.AuthorizeURL)
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != "cb-client" ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("authorize URL malformed: %s", session.AuthorizeURL)
	}

	// The browser redirects to the redirect_uri carried by the authorize URL.
	cb := q.Get("redirect_uri") + "?code=the-code&state=" + q.Get("state")
	resp, herr := http.Get(cb)
	if herr != nil {
		t.Fatal(herr)
	}
	resp.Body.Close()

	select {
	case werr := <-waitDone:
		if werr != nil {
			t.Fatalf("wait: %v", werr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("callback wait timed out")
	}
	scope := application.OAuthScopePrefix + "browser-provider"
	if v := vault.values[domain.SecretRef{Scope: scope, ID: "access_token"}]; string(v) != "cb-access" {
		t.Fatalf("callback tokens not stored: %q", v)
	}
	if atomic.LoadInt32(&tokenCalls) != 1 {
		t.Fatalf("token endpoint calls = %d", tokenCalls)
	}
}
