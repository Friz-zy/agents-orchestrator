package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestGitToplevelClassifiesPlainDirectoryAsNonGit(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "agents-workspace-plain-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_, err = New().GitToplevel(context.Background(), dir)
	if !errors.Is(err, ports.ErrNotGitRepository) {
		t.Fatalf("plain directory error = %v, want ErrNotGitRepository", err)
	}
}

func TestGitToplevelFailsClosedForBrokenGitMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("not a gitdir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New().GitToplevel(context.Background(), dir); err == nil || errors.Is(err, ports.ErrNotGitRepository) {
		t.Fatalf("broken Git marker was classified as safe non-Git: %v", err)
	}
}
