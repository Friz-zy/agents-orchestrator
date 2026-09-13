// Package workspace implements ports.WorkspaceInspector for local git
// discovery. It shells out to the git binary with argv-only arguments and
// treats all repository-controlled output as untrusted: the toplevel path is
// canonicalized before it is returned, and diagnostics are never surfaced
// across the trust boundary.
package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

type Inspector struct{}

func New() Inspector { return Inspector{} }

var _ interface {
	GitToplevel(ctx context.Context, dir string) (string, error)
} = Inspector{}

// GitToplevel resolves the containing git repository root for dir.
func (Inspector) GitToplevel(ctx context.Context, dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("workspace: directory is required")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspace: directory does not exist or is not a directory")
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	out, err := cmd.Output()
	if err != nil {
		if _, lookErr := exec.LookPath("git"); lookErr != nil {
			return "", fmt.Errorf("workspace: git inspector unavailable")
		}
		if !hasGitMetadata(dir) {
			return "", fmt.Errorf("workspace: %w", ports.ErrNotGitRepository)
		}
		// A Git marker exists but inspection failed. Do not relabel this as a
		// safe non-Git directory: local config, permissions, or a damaged
		// worktree must fail closed.
		return "", fmt.Errorf("workspace: git inspection failed")
	}
	toplevel := filepath.Clean(strings.TrimSpace(string(out)))
	if !filepath.IsAbs(toplevel) {
		return "", fmt.Errorf("workspace: non-canonical toplevel")
	}
	physical, err := filepath.EvalSymlinks(toplevel)
	if err != nil || !filepath.IsAbs(physical) || filepath.Clean(physical) != physical {
		return "", fmt.Errorf("workspace: non-canonical toplevel")
	}
	return physical, nil
}

func hasGitMetadata(dir string) bool {
	for current := filepath.Clean(dir); ; current = filepath.Dir(current) {
		if _, err := os.Lstat(filepath.Join(current, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
	}
}
