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
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("workspace: not inside a git repository")
	}
	toplevel := filepath.Clean(strings.TrimSpace(string(out)))
	if !filepath.IsAbs(toplevel) {
		return "", fmt.Errorf("workspace: non-canonical toplevel")
	}
	return toplevel, nil
}
