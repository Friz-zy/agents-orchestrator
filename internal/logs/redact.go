package logs

import (
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
)

type Redactor struct {
	mu       sync.RWMutex
	secrets  []string
	matchers []*regexp.Regexp
}

var commonPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(api[_-]?key|apikey|secret|token|password|passwd|auth)\s*[:=]\s*\S+`),
	regexp.MustCompile(`(?i)Bearer\s+\S+`),
	regexp.MustCompile(`(?i)-----BEGIN\s+(RSA\s+)?PRIVATE\s+KEY-----`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
}

// ansiPattern matches common ANSI escape sequences (CSI and OSC) so that
// secrets interleaved with terminal escape codes in PTY output can still be
// detected and redacted.
var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)")

func NewRedactor(secrets []string) *Redactor {
	r := &Redactor{}
	for _, s := range secrets {
		r.addSecret(s)
	}
	r.matchers = commonPatterns
	return r
}

func (r *Redactor) RegisterSecret(secret string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addSecret(secret)
}

// addSecret registers a literal secret together with its common encodings
// (base64 and hex) so that encoded variants of the secret are also redacted.
// Caller must hold r.mu (or be constructing the receiver).
func (r *Redactor) addSecret(secret string) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return
	}
	r.secrets = append(r.secrets, secret)

	if enc := base64.StdEncoding.EncodeToString([]byte(secret)); enc != "" && enc != secret {
		r.secrets = append(r.secrets, enc)
	}
	if enc := base64.URLEncoding.EncodeToString([]byte(secret)); enc != "" && enc != secret {
		r.secrets = append(r.secrets, enc)
	}
	if enc := hex.EncodeToString([]byte(secret)); enc != "" && enc != secret {
		r.secrets = append(r.secrets, enc)
	}
}

// stripANSI removes ANSI escape sequences from content so that secrets
// interleaved with terminal escape codes (e.g. PTY output) can be matched.
func stripANSI(content string) string {
	return ansiPattern.ReplaceAllString(content, "")
}

func (r *Redactor) Redact(content string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Remove ANSI escape sequences before matching so that secrets split
	// across escape codes in PTY output are still detected. The redacted
	// result is emitted without the escape codes, which is desirable for
	// stored log content.
	redacted := stripANSI(content)

	anyRedacted := false

	for _, secret := range r.secrets {
		if strings.Contains(redacted, secret) {
			redacted = strings.ReplaceAll(redacted, secret, "[REDACTED]")
			anyRedacted = true
		}
	}

	for _, pattern := range r.matchers {
		if pattern.MatchString(redacted) {
			redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
			anyRedacted = true
		}
	}

	if !anyRedacted {
		return content
	}
	return redacted
}
