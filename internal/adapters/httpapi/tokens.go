package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// attachTokenStore issues short-lived, single-use, session-bound attach tokens
// for terminal WebSocket authorization (plan 005 §5 Phase 4 step 4). A token is
// valid for exactly one use within its TTL and is bound to a specific session.
type attachTokenStore struct {
	mu     sync.Mutex
	tokens map[string]attachToken
}

type attachToken struct {
	sessionID domain.ID
	expiresAt time.Time
}

const attachTokenTTL = 30 * time.Second

func newAttachTokenStore() *attachTokenStore {
	return &attachTokenStore{tokens: make(map[string]attachToken)}
}

// Issue creates a single-use token bound to the given session. The token
// expires after a short TTL.
func (a *attachTokenStore) Issue(sessionID domain.ID) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	a.mu.Lock()
	a.tokens[token] = attachToken{sessionID: sessionID, expiresAt: time.Now().Add(attachTokenTTL)}
	a.mu.Unlock()
	return token, nil
}

// Consume validates a token against a session and removes it (single-use). It
// returns true only if the token exists, is not expired, and matches the session.
func (a *attachTokenStore) Consume(token string, sessionID domain.ID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	at, ok := a.tokens[token]
	if !ok {
		return false
	}
	delete(a.tokens, token)
	return ok && at.sessionID == sessionID && time.Now().Before(at.expiresAt)
}
