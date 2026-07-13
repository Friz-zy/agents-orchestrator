package agentapi

import (
	"testing"
	"time"
)

func TestTokenIssue(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}
	if st.SessionID != "sess-1" {
		t.Errorf("SessionID = %q, want sess-1", st.SessionID)
	}
	if st.TaskID != "task-1" {
		t.Errorf("TaskID = %q, want task-1", st.TaskID)
	}
	if st.ProjectID != "proj-1" {
		t.Errorf("ProjectID = %q, want proj-1", st.ProjectID)
	}
	if st.RunnerID != "runner-1" {
		t.Errorf("RunnerID = %q, want runner-1", st.RunnerID)
	}
	if st.AgentProfileID != "profile-1" {
		t.Errorf("AgentProfileID = %q, want profile-1", st.AgentProfileID)
	}
	if st.Token == "" {
		t.Error("Token is empty")
	}
	if st.JTI == "" {
		t.Error("JTI is empty")
	}
	if st.ExpiresAt.Before(time.Now()) {
		t.Error("ExpiresAt is in the past")
	}
	if len(st.Scopes) != 3 {
		t.Errorf("len(Scopes) = %d, want 3 (default scopes)", len(st.Scopes))
	}
}

func TestTokenIssueCustomScopes(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	scopes := []string{"result:write", "comment:write"}
	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", scopes, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}
	if len(st.Scopes) != 2 {
		t.Errorf("len(Scopes) = %d, want 2", len(st.Scopes))
	}
}

func TestTokenValidation(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	valid, err := issuer.Validate(st)
	if err != nil {
		t.Fatalf("Validate returned error: %v", err)
	}
	if !valid {
		t.Error("Validate returned false for valid token")
	}
}

func TestTokenValidationTampered(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	tampered := *st
	tampered.SessionID = "wrong-session"
	valid, err := issuer.Validate(&tampered)
	if err != nil {
		t.Fatalf("Validate returned error: %v", err)
	}
	if valid {
		t.Error("Validate returned true for tampered session_id")
	}
}

func TestTokenValidationTamperedAgentProfileID(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	tampered := *st
	tampered.AgentProfileID = "wrong-profile"
	valid, err := issuer.Validate(&tampered)
	if err != nil {
		t.Fatalf("Validate returned error: %v", err)
	}
	if valid {
		t.Error("Validate returned true for tampered agent_profile_id")
	}
}

func TestTokenValidationWrongKey(t *testing.T) {
	issuer1 := NewTokenIssuer([]byte("key-1"))
	issuer2 := NewTokenIssuer([]byte("key-2-different-key"))

	st, err := issuer1.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	valid, err := issuer2.Validate(st)
	if err != nil {
		t.Fatalf("Validate returned error: %v", err)
	}
	if valid {
		t.Error("Validate returned true with wrong signing key")
	}
}

func TestTokenExpiry(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, 1*time.Millisecond)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	time.Sleep(10 * time.Millisecond)

	if !st.ExpiresAt.Before(time.Now()) {
		t.Error("Token should be expired")
	}

	valid, err := issuer.Validate(st)
	if err == nil {
		t.Fatal("Validate should return an error for expired token")
	}
	if valid {
		t.Error("Validate should return false for expired token")
	}
}

func TestTokenRevocation(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue returned error: %v", err)
	}

	if valid, err := issuer.Validate(st); err != nil || !valid {
		t.Fatalf("token should validate before revocation: valid=%v err=%v", valid, err)
	}

	issuer.Revoke(st.JTI)

	valid, err := issuer.Validate(st)
	if err == nil {
		t.Fatal("Validate should return an error for revoked token")
	}
	if valid {
		t.Error("Validate should return false for revoked token")
	}
}

func TestTokenRevokeEmptyJTIIsNoop(t *testing.T) {
	issuer := NewTokenIssuer([]byte("key"))
	issuer.Revoke("") // must not panic
	st, err := issuer.Issue("s", "t", "p", "r", "a", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if valid, err := issuer.Validate(st); err != nil || !valid {
		t.Errorf("revoking empty jti should not affect other tokens: valid=%v err=%v", valid, err)
	}
}

func TestTokenJTIUnique(t *testing.T) {
	key := []byte("super-secret-key-32-bytes-long!")
	issuer := NewTokenIssuer(key)

	st1, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue 1 returned error: %v", err)
	}
	st2, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1", nil, time.Hour)
	if err != nil {
		t.Fatalf("Issue 2 returned error: %v", err)
	}

	if st1.JTI == st2.JTI {
		t.Error("Two issued tokens have the same JTI")
	}
	if st1.Token == st2.Token {
		t.Error("Two issued tokens have the same token value")
	}
}
