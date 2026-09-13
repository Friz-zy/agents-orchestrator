// Package pathcanon implements ports.PathCanonicalizer using the standard
// library: a local URI is canonicalized to an absolute, cleaned path at project
// registration (ADR-009 §Source Of Truth). The resolved form is the only form
// ever persisted; no relative path reaches execution.
package pathcanon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Compile-time interface check.
var (
	_ ports.PathCanonicalizer         = Canonicalizer{}
	_ ports.ExistingPathCanonicalizer = Canonicalizer{}
)

// Canonicalizer resolves local paths to their canonical absolute form.
type Canonicalizer struct{}

// New returns a Canonicalizer backed by filepath.Abs + filepath.Clean.
func New() Canonicalizer { return Canonicalizer{} }

// CanonicalLocalURI resolves raw to an absolute, cleaned path. Relative inputs
// are resolved against the process working directory (registration time, never
// execution time). Empty input is rejected. Symlink evaluation and existence
// checks are intentionally deferred to worktree provisioning (Phase 2/3) so
// registration is decoupled from the resource existing on disk yet.
func (Canonicalizer) CanonicalLocalURI(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("pathcanon: local uri must not be empty")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("pathcanon: resolve %q: %w", raw, err)
	}
	return filepath.Clean(abs), nil
}

// CanonicalExistingLocalURI resolves an existing local path physically. It is
// used for a caller's current directory so a forged PWD or a symlink spelling
// cannot become the persisted project root. Registration keeps the older
// lexical method above for compatibility with resources that may be created
// before they exist.
func (Canonicalizer) CanonicalExistingLocalURI(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("pathcanon: existing local uri must not be empty")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("pathcanon: resolve existing path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(abs))
	if err != nil {
		return "", fmt.Errorf("pathcanon: resolve existing path")
	}
	resolved = filepath.Clean(resolved)
	if !filepath.IsAbs(resolved) {
		return "", fmt.Errorf("pathcanon: existing path is not absolute")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("pathcanon: existing path is not a directory")
	}
	return resolved, nil
}
