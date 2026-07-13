package v2

import (
	"fmt"
	"os"
	"path/filepath"
)

// projectStateBase returns the root directory that holds per-project session
// state. It honors the AGENTS_STATE_DIR env override (useful for tests) and
// otherwise defaults to ~/.agents/projects.
func projectStateBase() (string, error) {
	if dir := os.Getenv("AGENTS_STATE_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".agents", "projects"), nil
}

// projectSlug derives the project slug used in the state path. It falls back to
// "default" when no project id is available so sessions are still persisted.
func projectSlug(projectID string) string {
	if projectID == "" {
		return "default"
	}
	return projectID
}

// sessionStateDir returns the per-session state directory under the project
// state tree: <base>/<slug>/state/<session-id>.
func sessionStateDir(slug, sessionID string) (string, error) {
	base, err := projectStateBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, slug, "state", sessionID), nil
}

// writeSessionMetaFile persists raw metadata bytes for a session under the
// project state tree.
func writeSessionMetaFile(slug, sessionID string, data []byte) error {
	dir, err := sessionStateDir(slug, sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session state dir: %w", err)
	}
	return os.WriteFile(filepath.Join(dir, "session-meta.json"), data, 0o600)
}

// loadSessionMetaFile locates and reads the metadata file for a session. Since
// the slug is not known after a restart, it globs across all projects.
func loadSessionMetaFile(sessionID string) ([]byte, error) {
	base, err := projectStateBase()
	if err != nil {
		return nil, err
	}
	pattern := filepath.Join(base, "*", "state", sessionID, "session-meta.json")
	matches, _ := filepath.Glob(pattern)
	if len(matches) == 0 {
		return nil, fmt.Errorf("no session meta found for %s", sessionID)
	}
	return os.ReadFile(matches[0])
}

// removeSessionState removes the per-session state directory across all
// projects. Used during Cleanup to avoid leaving stale metadata.
func removeSessionState(sessionID string) {
	base, err := projectStateBase()
	if err != nil {
		return
	}
	pattern := filepath.Join(base, "*", "state", sessionID)
	matches, _ := filepath.Glob(pattern)
	for _, dir := range matches {
		_ = os.RemoveAll(dir)
	}
}
