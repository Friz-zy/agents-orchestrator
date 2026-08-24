package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateDirAcceptsRealDirectory(t *testing.T) {
	p := New(t.TempDir())
	dir := t.TempDir()
	if err := p.ValidateDir(context.Background(), dir); err != nil {
		t.Fatalf("ValidateDir(%q): %v", dir, err)
	}
}

func TestValidateDirRejectsInvalidPaths(t *testing.T) {
	p := New(t.TempDir())
	ctx := context.Background()
	cases := map[string]string{
		"missing":   filepath.Join(t.TempDir(), "nope"),
		"relative":  "relative/path",
		"uncleaned": t.TempDir() + string(filepath.Separator) + ".",
		"traversal": t.TempDir() + "/../escape",
	}
	for name, path := range cases {
		if err := p.ValidateDir(ctx, path); err == nil {
			t.Fatalf("%s: ValidateDir(%q) unexpectedly succeeded", name, path)
		}
	}
	// A regular file is not a directory.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateDir(ctx, file); err == nil {
		t.Fatal("file accepted as execution dir")
	}
}

// TestValidateDirRejectsSymlinkComponent proves the fail-closed symlink rule:
// a final component (or any parent) that is a symlink must be rejected even
// though it resolves to a real directory.
func TestValidateDirRejectsSymlinkComponent(t *testing.T) {
	p := New(t.TempDir())
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := p.ValidateDir(context.Background(), link); err == nil {
		t.Fatal("symlinked execution dir accepted")
	}
}
