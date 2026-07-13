package agentapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	idpkg "github.com/rzv/agents-orchestrator/internal/id"
)

type SessionToken struct {
	Token          string    `json:"token"`
	SessionID      string    `json:"session_id"`
	TaskID         string    `json:"task_id"`
	RunnerID       string    `json:"runner_id"`
	ProjectID      string    `json:"project_id"`
	AgentProfileID string    `json:"agent_profile_id"`
	Scopes         []string  `json:"scopes"`
	ExpiresAt      time.Time `json:"expires_at"`
	JTI            string    `json:"jti"`
}

type TokenIssuer struct {
	signingKey  []byte
	mu          sync.Mutex
	revokedJTIs map[string]struct{}
	issued      map[string]*SessionToken
}

func NewTokenIssuer(signingKey []byte) *TokenIssuer {
	return &TokenIssuer{
		signingKey:  signingKey,
		revokedJTIs: make(map[string]struct{}),
		issued:      make(map[string]*SessionToken),
	}
}

func (t *TokenIssuer) Issue(sessionID, taskID, projectID, runnerID, agentProfileID string, scopes []string, ttl time.Duration) (*SessionToken, error) {
	jti, err := idpkg.New()
	if err != nil {
		return nil, fmt.Errorf("generate jti: %w", err)
	}

	mac := hmac.New(sha256.New, t.signingKey)
	payload := fmt.Sprintf("%s:%s:%s:%s:%s:%s", sessionID, taskID, projectID, runnerID, agentProfileID, jti)
	mac.Write([]byte(payload))
	token := hex.EncodeToString(mac.Sum(nil))

	if len(scopes) == 0 {
		scopes = []string{"result:write", "artifact:write", "comment:write"}
	}

	st := &SessionToken{
		Token:          token,
		SessionID:      sessionID,
		TaskID:         taskID,
		RunnerID:       runnerID,
		ProjectID:      projectID,
		AgentProfileID: agentProfileID,
		Scopes:         scopes,
		ExpiresAt:      time.Now().Add(ttl),
		JTI:            jti,
	}

	t.mu.Lock()
	if t.issued == nil {
		t.issued = make(map[string]*SessionToken)
	}
	t.issued[token] = st
	t.mu.Unlock()

	return st, nil
}

// Lookup retrieves a previously-issued SessionToken by its token string.
// It returns the token struct so callers can run Validate and inspect scopes.
// Lookup does NOT verify the HMAC or expiry; call Validate for that.
func (t *TokenIssuer) Lookup(token string) (*SessionToken, bool) {
	if token == "" {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.issued[token]
	return st, ok
}

// Register stores an externally-constructed SessionToken so it can be resolved
// later via Lookup. This is primarily useful for tests that build tokens by hand.
func (t *TokenIssuer) Register(st *SessionToken) {
	if st == nil || st.Token == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.issued == nil {
		t.issued = make(map[string]*SessionToken)
	}
	t.issued[st.Token] = st
}

func (t *TokenIssuer) Validate(st *SessionToken) (bool, error) {
	if st == nil {
		return false, fmt.Errorf("token is required")
	}
	if !st.ExpiresAt.IsZero() && st.ExpiresAt.Before(time.Now()) {
		return false, fmt.Errorf("token expired at %s", st.ExpiresAt.UTC().Format(time.RFC3339))
	}
	t.mu.Lock()
	if _, revoked := t.revokedJTIs[st.JTI]; revoked {
		t.mu.Unlock()
		return false, fmt.Errorf("token %s is revoked", st.JTI)
	}
	t.mu.Unlock()

	mac := hmac.New(sha256.New, t.signingKey)
	payload := fmt.Sprintf("%s:%s:%s:%s:%s:%s", st.SessionID, st.TaskID, st.ProjectID, st.RunnerID, st.AgentProfileID, st.JTI)
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(st.Token), []byte(expected)), nil
}

// Revoke adds jti to the revocation set so subsequent Validate calls reject it.
func (t *TokenIssuer) Revoke(jti string) {
	if jti == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.revokedJTIs == nil {
		t.revokedJTIs = make(map[string]struct{})
	}
	t.revokedJTIs[jti] = struct{}{}
}
