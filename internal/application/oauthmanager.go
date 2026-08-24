package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/oauth"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// OAuth vault namespace: every profile stores its tokens under the scope
// "oauth:<profile>" so provider credentials and session tokens never share a
// namespace (ROADMAP Phase 5.1 follow-up; refresh tokens are vault-only).
const OAuthScopePrefix = "oauth:"

const (
	oauthAccessID  = "access_token"
	oauthRefreshID = "refresh_token"
)

func oauthRef(profile, id string) domain.SecretRef {
	return domain.SecretRef{Scope: OAuthScopePrefix + profile, ID: id}
}

// OAuthManager owns interactive login flows for configured profiles.
type OAuthManager struct {
	store    ports.Store
	ids      ports.IDGenerator
	clock    ports.Clock
	vault    ports.SecretVault
	profiles map[string]oauth.Profile
	grants   map[string]string
	order    []string

	mu            sync.Mutex
	lastRefreshOK map[string]bool
}

func NewOAuthManager(store ports.Store, ids ports.IDGenerator, clock ports.Clock,
	vault ports.SecretVault, profiles map[string]oauth.Profile,
	grants map[string]string) *OAuthManager {

	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sortStringsAsc(names)
	return &OAuthManager{store: store, ids: ids, clock: clock, vault: vault,
		profiles: profiles, grants: grants, order: names,
		lastRefreshOK: map[string]bool{}}
}

func sortStringsAsc(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Profile returns the client-side endpoints for a configured profile.
func (m *OAuthManager) Profile(name string) (oauth.Profile, error) {
	p, ok := m.profiles[name]
	if !ok {
		return oauth.Profile{}, fmt.Errorf("oauth: unknown profile %q", name)
	}
	return p, nil
}

// Names lists configured profiles in deterministic order.
func (m *OAuthManager) Names() []string { return append([]string(nil), m.order...) }

// BeginDeviceFlow starts an RFC 8628 session for the profile.
func (m *OAuthManager) BeginDeviceFlow(ctx context.Context, profile string) (oauth.DeviceCodeStart, error) {
	p, err := m.Profile(profile)
	if err != nil {
		return oauth.DeviceCodeStart{}, err
	}
	start, err := oauth.StartDeviceFlow(ctx, p)
	if err != nil {
		return start, fmt.Errorf("oauth %q: %w", profile, err)
	}
	m.audit(ctx, "proxy.oauth_login_started",
		fmt.Sprintf("profile %q grant=device user_code_issued=true", profile))
	return start, nil
}

// CompleteDeviceFlow exchanges the pending device code and stores tokens in
// the vault namespace of the profile.
func (m *OAuthManager) CompleteDeviceFlow(ctx context.Context, profile, deviceCode string) error {
	p, err := m.Profile(profile)
	if err != nil {
		return err
	}
	ts, pending, pollErr := oauth.PollDeviceToken(ctx, p, deviceCode)
	if pollErr != nil {
		return fmt.Errorf("oauth %q: %w", profile, pollErr)
	}
	if pending != "" {
		return fmt.Errorf("oauth %q: authorization still pending (%s)", profile, pending)
	}
	m.storeTokens(ctx, profile, ts, "device")
	return nil
}

func (m *OAuthManager) storeTokens(ctx context.Context, profile string, ts oauth.TokenSet, source string) {
	scope := oauthRef(profile, oauthAccessID).Scope
	put := func(id string, value []byte) error {
		return m.vault.Put(ctx, domain.SecretRef{Scope: scope, ID: id}, value)
	}
	if err := put(oauthAccessID, []byte(ts.AccessToken)); err != nil {
		m.audit(ctx, "proxy.oauth_store_failed",
			fmt.Sprintf("profile %q stage=access err=%v", profile, err))
		return
	}
	if ts.RefreshToken != "" {
		if err := put(oauthRefreshID, []byte(ts.RefreshToken)); err != nil {
			m.audit(ctx, "proxy.oauth_store_failed",
				fmt.Sprintf("profile %q stage=refresh err=%v", profile, err))
			return
		}
	}
	m.mu.Lock()
	m.lastRefreshOK[profile] = true
	m.mu.Unlock()
	m.audit(ctx, "proxy.oauth_tokens_stored",
		fmt.Sprintf("profile %q source=%s expires_in=%d", profile, source, ts.ExpiresIn))
}

// CodeCallbackSession is one started code+PKCE flow. Callers surface URL
// immediately, then Wait for the browser round-trip.
type CodeCallbackSession struct {
	AuthorizeURL string
	wait         func(context.Context) error
}

// Wait blocks until tokens are stored, the flow fails, ctx ends, or the
// 10-minute login window closes.
func (s *CodeCallbackSession) Wait(ctx context.Context) error { return s.wait(ctx) }

// BeginCodeCallback starts the code+PKCE flow with a loopback redirect
// listener on an ephemeral port.
func (m *OAuthManager) BeginCodeCallback(ctx context.Context, profile string) (
	*CodeCallbackSession, error) {

	p, err := m.Profile(profile)
	if err != nil {
		return nil, err
	}
	pkce, err := oauth.NewPKCE()
	if err != nil {
		return nil, err
	}
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return nil, err
	}
	state := hex.EncodeToString(stateBytes)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		if r.URL.Query().Get("state") != state || code == "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "<html><body>bad callback</body></html>")
			select {
			case errCh <- fmt.Errorf("state mismatch"):
			default:
			}
			return
		}
		fmt.Fprint(w, "<html><body>Login complete — return to the CLI.</body></html>")
		codeCh <- code
	})
	listener, lerr := net.Listen("tcp", "127.0.0.1:0")
	if lerr != nil {
		return nil, fmt.Errorf("oauth %q: listener: %w", profile, lerr)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if serr := srv.Serve(listener); serr != nil && serr != http.ErrServerClosed {
			fmt.Println("[dbg] oauth listener serve error:", serr)
		}
	}()
	shutdown := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
	redirectURI := "http://" + listener.Addr().String() + "/callback"
	authorizeURL := oauth.AuthorizeURL(p, redirectURI, pkce, state)
	m.audit(ctx, "proxy.oauth_login_started",
		fmt.Sprintf("profile %q grant=code_local_callback redirect=%s", profile, redirectURI))

	session := &CodeCallbackSession{AuthorizeURL: authorizeURL}
	session.wait = func(waitCtx context.Context) error {
		defer shutdown()
		select {
		case code := <-codeCh:
			ts, xerr := oauth.ExchangeCode(waitCtx, p, code, redirectURI, pkce.Verifier)
			if xerr != nil {
				return fmt.Errorf("oauth %q: exchange: %w", profile, xerr)
			}
			m.storeTokens(waitCtx, profile, ts, "code_local_callback")
			return nil
		case xerr := <-errCh:
			return fmt.Errorf("oauth %q: %w", profile, xerr)
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-time.After(10 * time.Minute):
			return fmt.Errorf("oauth %q: login timed out", profile)
		}
	}
	return session, nil
}

// Refresh rotates tokens using the stored refresh secret. A rotated refresh
// value replaces the stored one; failures flip the status view and audit.
func (m *OAuthManager) Refresh(ctx context.Context, profile string) error {
	p, err := m.Profile(profile)
	if err != nil {
		return err
	}
	refreshBytes, err := m.vault.Resolve(ctx, oauthRef(profile, oauthRefreshID))
	if err != nil || len(refreshBytes) == 0 {
		m.noteRefresh(profile, false)
		return fmt.Errorf("oauth %q: no refresh token in vault", profile)
	}
	ts, rerr := oauth.Refresh(ctx, p, string(refreshBytes))
	if rerr != nil {
		m.noteRefresh(profile, false)
		m.audit(ctx, "proxy.oauth_refresh_failed",
			fmt.Sprintf("profile %q reason=%v", profile, rerr))
		return fmt.Errorf("oauth %q: refresh failed", profile)
	}
	m.storeTokens(ctx, profile, ts, "refresh")
	return nil
}

// AccessCredential resolves current bearer material for a provider riding on
// an OAuth profile.
var ErrOAuthLoginRequired = fmt.Errorf("oauth: login required")

func (m *OAuthManager) AccessCredential(ctx context.Context, profile string) ([]byte, error) {
	value, err := m.vault.Resolve(ctx, oauthRef(profile, oauthAccessID))
	if err != nil || len(value) == 0 {
		return nil, ErrOAuthLoginRequired
	}
	return value, nil
}

// OAuthStatus reports per-profile lifecycle facts without token values.
type OAuthStatus struct {
	Profile     string `json:"profile"`
	Grant       string `json:"grant"`
	State       string `json:"state"` // active | login_required | unknown
	LastRefresh bool   `json:"last_refresh_ok"`
}

func (m *OAuthManager) Status(ctx context.Context) []OAuthStatus {
	out := make([]OAuthStatus, 0, len(m.order))
	for _, name := range m.order {
		state := "unknown"
		if access, aerr := m.vault.Resolve(ctx, oauthRef(name, oauthAccessID)); aerr == nil && len(access) > 0 {
			state = "active"
		} else if refresh, rerr := m.vault.Resolve(ctx, oauthRef(name, oauthRefreshID)); rerr == nil && len(refresh) > 0 {
			state = "login_required"
		}
		m.mu.Lock()
		last, tracked := m.lastRefreshOK[name]
		m.mu.Unlock()
		out = append(out, OAuthStatus{Profile: name, Grant: m.grants[name],
			State: state, LastRefresh: !tracked || last})
	}
	return out
}

func (m *OAuthManager) noteRefresh(profile string, ok bool) {
	m.mu.Lock()
	m.lastRefreshOK[profile] = ok
	m.mu.Unlock()
}

func (m *OAuthManager) audit(ctx context.Context, action, detail string) {
	raw, err := m.ids.New()
	if err != nil {
		return
	}
	_ = m.store.Atomic(ctx, func(tx ports.Tx) error {
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(raw)),
			Actor:     "admin",
			Action:    action,
			Detail:    detail,
			CreatedAt: m.clock.Now(),
		})
		return err
	})
}

// VaultCredentialResolver adapts the AES-256-GCM vault to the provider
// credential port for static API-key providers.
type VaultCredentialResolver struct{ vault ports.SecretVault }

func NewVaultCredentialResolver(vault ports.SecretVault) *VaultCredentialResolver {
	return &VaultCredentialResolver{vault: vault}
}

func (r *VaultCredentialResolver) ResolveProviderCredential(
	ctx context.Context, _ string, ref domain.SecretRef) ([]byte, error) {
	return r.vault.Resolve(ctx, ref)
}

var _ ports.ProviderCredentialResolver = (*VaultCredentialResolver)(nil)
