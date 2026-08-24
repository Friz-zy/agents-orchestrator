// Package oauth implements the client side of two authorization grants used
// by interactive provider logins (ROADMAP Phase 5.1 follow-up): RFC 8628
// device authorization and authorization-code with PKCE against a loopback
// listener. Only the standard library is used. Tokens returned by this
// package are handed to the vault-backed manager immediately; nothing here
// persists or logs them.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const tokenTimeout = 30 * time.Second

// TokenSet is one successful grant outcome.
type TokenSet struct {
	AccessToken  string
	RefreshToken string // may be empty when the IdP did not rotate it
	ExpiresIn    int64
	ReceivedAt   time.Time
}

// DeviceCodeStart is the RFC 8628 authorization response.
type DeviceCodeStart struct {
	DeviceCode      string
	UserCode        string
	VerificationURI string
	Interval        int64
	ExpiresIn       int64
}

type Profile struct {
	AuthURL  string // device: device_authorization endpoint; code: authorize URL base
	TokenURL string
	ClientID string
	Scopes   []string
}

func postForm(ctx context.Context, url string, form map[string]string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	values := make([]string, 0, len(form))
	for k, v := range form {
		values = append(values, escape(k)+"="+escape(v))
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, url,
		strings.NewReader(strings.Join(values, "&")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return body, fmt.Errorf("http %d", resp.StatusCode)
	}
	return body, nil
}

func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '~':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", r)
		}
	}
	return b.String()
}

func parseToken(body []byte) (TokenSet, error) {
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return TokenSet{}, err
	}
	if parsed.Error != "" || parsed.AccessToken == "" {
		return TokenSet{}, fmt.Errorf("token endpoint error %q", parsed.Error)
	}
	return TokenSet{AccessToken: parsed.AccessToken, RefreshToken: parsed.RefreshToken,
		ExpiresIn: parsed.ExpiresIn, ReceivedAt: time.Now()}, nil
}

// StartDeviceFlow calls the IdP's device authorization endpoint.
func StartDeviceFlow(ctx context.Context, p Profile) (DeviceCodeStart, error) {
	form := map[string]string{"client_id": p.ClientID}
	if len(p.Scopes) > 0 {
		form["scope"] = strings.Join(p.Scopes, " ")
	}
	body, err := postForm(ctx, p.AuthURL, form)
	if err != nil {
		return DeviceCodeStart{}, fmt.Errorf("oauth: device start: %w", err)
	}
	var parsed struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		Interval        int64  `json:"interval"`
		ExpiresIn       int64  `json:"expires_in"`
		Error           string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.DeviceCode == "" {
		return DeviceCodeStart{}, fmt.Errorf("oauth: malformed device response")
	}
	return DeviceCodeStart{DeviceCode: parsed.DeviceCode, UserCode: parsed.UserCode,
		VerificationURI: parsed.VerificationURI,
		Interval:        clampInterval(parsed.Interval), ExpiresIn: parsed.ExpiresIn}, nil
}

func clampInterval(v int64) int64 {
	if v < 1 {
		return 5
	}
	return v
}

// PollDeviceToken performs ONE token poll for the pending device session.
// The caller owns the interval loop and maps "authorization_pending" to a
// retry decision.
func PollDeviceToken(ctx context.Context, p Profile, deviceCode string) (TokenSet, string, error) {
	body, err := postForm(ctx, p.TokenURL, map[string]string{
		"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
		"device_code": deviceCode,
		"client_id":   p.ClientID,
	})
	if err != nil {
		return TokenSet{}, "", err
	}
	var parsed struct {
		Error string `json:"error"`
	}
	slErr := ""
	_ = json.Unmarshal(body, &parsed)
	if parsed.Error == "authorization_pending" || parsed.Error == "slow_down" {
		return TokenSet{}, parsed.Error, nil
	}
	ts, terr := parseToken(body)
	if terr != nil {
		slErr = strings.TrimSpace(string(body))
		if len(slErr) > 200 {
			slErr = slErr[:200]
		}
		return TokenSet{}, "", fmt.Errorf("oauth: token error (%s)", slErr)
	}
	return ts, slErr, nil
}

// PKCEPair holds the verifier/challenge pair for the code+PKCE flow.
type PKCEPair struct{ Verifier, Challenge string }

func NewPKCE() (PKCEPair, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return PKCEPair{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	return PKCEPair{Verifier: verifier,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:])}, nil
}

// AuthorizeURL builds the user-facing authorize URL for code+PKCE.
func AuthorizeURL(p Profile, redirectURI string, pkce PKCEPair, state string) string {
	u := p.AuthURL + "?response_type=code&client_id=" + escape(p.ClientID) +
		"&redirect_uri=" + escape(redirectURI) +
		"&state=" + escape(state) +
		"&code_challenge=" + escape(pkce.Challenge) +
		"&code_challenge_method=S256"
	if len(p.Scopes) > 0 {
		u += "&scope=" + escape(strings.Join(p.Scopes, " "))
	}
	return u
}

// ExchangeCode swaps an authorization code for tokens.
func ExchangeCode(ctx context.Context, p Profile, code, redirectURI, verifier string) (TokenSet, error) {
	body, err := postForm(ctx, p.TokenURL, map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"redirect_uri":  redirectURI,
		"client_id":     p.ClientID,
		"code_verifier": verifier,
	})
	if err != nil {
		return TokenSet{}, err
	}
	return parseToken(body)
}

// Refresh rotates/extends a session from a refresh token.
func Refresh(ctx context.Context, p Profile, refreshToken string) (TokenSet, error) {
	body, err := postForm(ctx, p.TokenURL, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refreshToken,
		"client_id":     p.ClientID,
	})
	if err != nil {
		return TokenSet{}, err
	}
	return parseToken(body)
}
