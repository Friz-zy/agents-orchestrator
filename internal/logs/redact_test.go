package logs

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func TestRedactor_ExactSecret(t *testing.T) {
	r := NewRedactor([]string{"sk-abc123", "ghp_secret"})
	result := r.Redact("using token sk-abc123 here")

	if strings.Contains(result, "sk-abc123") {
		t.Errorf("secret sk-abc123 not redacted: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	if strings.Contains(result, "[REDACTED:sk-abc123]") {
		t.Errorf("redaction marker must not contain the secret: %s", result)
	}
}

func TestRedactor_MultipleSecrets(t *testing.T) {
	r := NewRedactor([]string{"secret1", "secret2"})
	result := r.Redact("keys: secret1 and secret2")

	if strings.Contains(result, "secret1") || strings.Contains(result, "secret2") {
		t.Errorf("secrets not redacted: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
}

func TestRedactor_NoSecret_NoChange(t *testing.T) {
	r := NewRedactor([]string{"sk-abc"})
	original := "normal log output"
	result := r.Redact(original)

	if result != original {
		t.Errorf("expected no change, got %s", result)
	}
}

func TestRedactor_APIKeyPattern(t *testing.T) {
	r := NewRedactor(nil)
	result := r.Redact("api_key = abcdef123456")

	if strings.Contains(result, "abcdef123456") {
		t.Errorf("api key value leaked in redacted output: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	if strings.Contains(result, "[REDACTED:") {
		t.Errorf("redaction marker must not contain the matched value: %s", result)
	}
}

func TestRedactor_BearerToken(t *testing.T) {
	r := NewRedactor(nil)
	result := r.Redact("Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abc")

	if strings.Contains(result, "eyJhbGciOiJIUzI1NiJ9.abc") {
		t.Errorf("bearer token value leaked in redacted output: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	if strings.Contains(result, "[REDACTED:") {
		t.Errorf("redaction marker must not contain the matched value: %s", result)
	}
}

func TestRedactor_JWT(t *testing.T) {
	r := NewRedactor(nil)
	jwt := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IkpvaG4gRG9lIiwiaWF0IjoxNTE2MjM5MDIyfQ.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	result := r.Redact("token=" + jwt)

	if strings.Contains(result, jwt) {
		t.Errorf("jwt value leaked in redacted output: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	if strings.Contains(result, "[REDACTED:") {
		t.Errorf("redaction marker must not contain the matched value: %s", result)
	}
}

func TestRedactor_PrivateKey(t *testing.T) {
	r := NewRedactor(nil)
	result := r.Redact("key: -----BEGIN RSA PRIVATE KEY----- content")

	if strings.Contains(result, "-----BEGIN RSA PRIVATE KEY-----") {
		t.Errorf("private key header leaked in redacted output: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	if strings.Contains(result, "[REDACTED:") {
		t.Errorf("redaction marker must not contain the matched value: %s", result)
	}
}

func TestRedactor_RegisterSecret(t *testing.T) {
	r := NewRedactor(nil)

	r.RegisterSecret("new-secret-after-init")
	result := r.Redact("using new-secret-after-init here")

	if strings.Contains(result, "new-secret-after-init") {
		t.Errorf("registered secret leaked: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected redaction after register: %s", result)
	}
}

func TestRedactor_EmptySecretIgnored(t *testing.T) {
	r := NewRedactor([]string{"", "  ", "valid"})
	result := r.Redact("contains valid token")

	if strings.Contains(result, "valid") {
		t.Errorf("valid secret should be redacted: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
}

func TestRedactor_ConcurrentAccess(t *testing.T) {
	r := NewRedactor([]string{"secret-concurrent"})

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func() {
			r.Redact("using secret-concurrent")
			r.RegisterSecret("another-secret")
			done <- true
		}()
	}
	for i := 0; i < 10; i++ {
		<-done
	}
}

func TestRedactor_Base64EncodedSecret(t *testing.T) {
	secret := "super-secret-value"
	r := NewRedactor([]string{secret})

	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	result := r.Redact("payload: " + encoded)

	if strings.Contains(result, encoded) {
		t.Errorf("base64-encoded secret leaked: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
}

func TestRedactor_HexEncodedSecret(t *testing.T) {
	secret := "super-secret-value"
	r := NewRedactor([]string{secret})

	encoded := hex.EncodeToString([]byte(secret))
	result := r.Redact("payload: " + encoded)

	if strings.Contains(result, encoded) {
		t.Errorf("hex-encoded secret leaked: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
}

func TestRedactor_EncodedSecretRegisteredAfterInit(t *testing.T) {
	r := NewRedactor(nil)
	secret := "late-secret"
	r.RegisterSecret(secret)

	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	result := r.Redact("payload: " + encoded)

	if strings.Contains(result, encoded) {
		t.Errorf("base64-encoded secret leaked: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
}

func TestRedactor_PTYWithANSI(t *testing.T) {
	secret := "sk-ansi-secret"
	r := NewRedactor([]string{secret})

	// Secret interleaved with ANSI color escape codes, as produced by PTYs.
	input := "starting \x1b[32m" + secret + "\x1b[0m done"
	result := r.Redact(input)

	if strings.Contains(result, secret) {
		t.Errorf("secret leaked through ANSI interleaving: %q", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %q", result)
	}
	if strings.Contains(result, "\x1b[") {
		t.Errorf("ANSI escape codes should be stripped from redacted output: %q", result)
	}
}

func TestRedactor_StderrStream(t *testing.T) {
	r := NewRedactor([]string{"stderr-secret"})
	result := r.Redact("error: something failed with stderr-secret in stderr")

	if strings.Contains(result, "stderr-secret") {
		t.Errorf("stderr secret leaked: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	// Sanity check the stream type exists and is distinct, mirroring how
	// stderr content flows through the StreamWriter.
	if domain.StreamTypeStderr != "stderr" {
		t.Errorf("expected StreamTypeStderr to be stderr, got %s", domain.StreamTypeStderr)
	}
}

func TestRedactor_JSONEventOutput(t *testing.T) {
	secret := "json-secret-value"
	r := NewRedactor([]string{secret})

	// Mimics output from `opencode --format json` event lines.
	jsonEvent := `{"type":"message","content":"processing json-secret-value now"}`
	result := r.Redact(jsonEvent)

	if strings.Contains(result, secret) {
		t.Errorf("secret leaked in JSON event output: %s", result)
	}
	if !strings.Contains(result, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker: %s", result)
	}
	// The JSON structure should remain valid (the redaction only replaces
	// the secret value, not the surrounding framing).
	if !strings.Contains(result, `"type":"message"`) {
		t.Errorf("JSON framing should be preserved: %s", result)
	}
}
