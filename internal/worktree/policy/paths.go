package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
)

var defaultDenyPaths = []string{
	".env",
	".ssh",
	".aws",
	".gcloud",
	".azure",
	".docker",
	".gnupg",
	".gitconfig",
	".git-credentials",
	"secrets",
	".config/gh",
	".config/kilo",
	".config/opencode",
}

func ValidatePathsForWorktree(worktreePath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}

	for _, deny := range defaultDenyPaths {
		checkPath := filepath.Join(home, deny)
		if strings.HasPrefix(checkPath, worktreePath) || strings.HasPrefix(worktreePath, checkPath) {
			continue
		}

		if _, err := os.Stat(checkPath); err == nil {
			rel, err := filepath.Rel(worktreePath, checkPath)
			if err == nil && !strings.HasPrefix(rel, "..") {
				return fmt.Errorf("restricted path %q is inside worktree %q", deny, worktreePath)
			}
		}
	}
	return nil
}

func ShouldSymlink(path string, pathRules cfgv2.PathRules) bool {
	if isDenied(path, pathRules.Deny) {
		return false
	}
	if len(pathRules.Symlink) == 0 {
		return false
	}
	return isInAllowlist(path, pathRules.Symlink)
}

func ShouldCopy(path string, pathRules cfgv2.PathRules) bool {
	if isDenied(path, pathRules.Deny) {
		return false
	}
	if len(pathRules.Copy) == 0 {
		return false
	}
	return isInAllowlist(path, pathRules.Copy)
}

func isDenied(path string, deny []string) bool {
	for _, d := range deny {
		if matched, _ := filepath.Match(d, filepath.Base(path)); matched {
			return true
		}
		expanded := expandHome(d)
		if strings.HasPrefix(path, expanded) || path == expanded {
			return true
		}
	}
	for _, d := range defaultDenyPaths {
		expanded := expandHome(d)
		if strings.HasPrefix(path, expanded) || path == expanded {
			return true
		}
	}
	return false
}

func isInAllowlist(path string, allowlist []string) bool {
	for _, pattern := range allowlist {
		if matched, _ := filepath.Match(pattern, filepath.Base(path)); matched {
			return true
		}
		expanded := expandHome(pattern)
		if strings.HasPrefix(path, expanded) || path == expanded {
			return true
		}
	}
	return false
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return filepath.Join(home, p[2:])
	}
	if !filepath.IsAbs(p) {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return filepath.Join(home, p)
	}
	return p
}
