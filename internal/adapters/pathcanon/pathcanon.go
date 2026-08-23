// Package pathcanon implements ports.PathCanonicalizer using the standard
// library: a local URI is canonicalized to an absolute, cleaned path at project
// registration (ADR-009 §Source Of Truth). The resolved form is the only form
// ever persisted; no relative path reaches execution.
package pathcanon

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Compile-time interface check.
var _ ports.PathCanonicalizer = Canonicalizer{}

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
