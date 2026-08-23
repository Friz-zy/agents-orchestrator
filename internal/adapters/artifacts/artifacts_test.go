package artifacts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestCollectRejectsTraversalAndSymlinkEscape(t *testing.T) {
	worktree, archive := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(worktree, "safe.txt"), []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(worktree, "escape")); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(worktree, "parent")); err != nil {
		t.Fatal(err)
	}
	c := New(archive)
	for _, path := range []string{"../secret.txt", "escape", "parent/secret.txt"} {
		if _, err := c.Collect(context.Background(), ports.ArtifactCollectRequest{SessionID: "s", Worktree: worktree, Paths: []string{path}}); err == nil {
			t.Fatalf("path %q was accepted", path)
		}
	}
}

func TestCollectPersistsRedactedBoundedMetadata(t *testing.T) {
	worktree, archive := t.TempDir(), t.TempDir()
	secret := "artifact-secret"
	for _, variant := range domain.SecretVariants([][]byte{[]byte(secret)}) {
		if err := os.WriteFile(filepath.Join(worktree, "out.txt"), append([]byte("value="), variant...), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := New(archive).Collect(context.Background(), ports.ArtifactCollectRequest{SessionID: "s", Worktree: worktree, Paths: []string{"out.txt"}, Secrets: [][]byte{[]byte(secret)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || strings.Contains(got[0].Preview, string(variant)) || got[0].SHA256 == "" || got[0].SizeBytes == 0 {
			t.Fatalf("unsafe or incomplete metadata: %#v", got)
		}
		persisted, err := os.ReadFile(got[0].PathOrURI)
		if err != nil || strings.Contains(string(persisted), string(variant)) {
			t.Fatalf("unsafe archive err=%v data=%q", err, persisted)
		}
	}
}

func TestCollectNeverFollowsSymlinkSwap(t *testing.T) {
	worktree, archive, outside := t.TempDir(), t.TempDir(), t.TempDir()
	parent := filepath.Join(worktree, "parent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "out.txt"), []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "out.txt"), []byte("outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Remove(filepath.Join(parent, "out.txt"))
			_ = os.Remove(parent)
			_ = os.Symlink(outside, parent)
			_ = os.Remove(parent)
			_ = os.Mkdir(parent, 0o700)
			_ = os.WriteFile(filepath.Join(parent, "out.txt"), []byte("safe"), 0o600)
		}
	}()
	defer func() { close(stop); <-done }()

	collector := New(archive)
	for range 100 {
		got, err := collector.Collect(context.Background(), ports.ArtifactCollectRequest{SessionID: "s", Worktree: worktree, Paths: []string{"parent/out.txt"}})
		if err != nil {
			continue
		}
		if len(got) != 1 || strings.Contains(got[0].Preview, "outside-secret") {
			t.Fatalf("symlink race escaped worktree: %#v", got)
		}
		persisted, err := os.ReadFile(got[0].PathOrURI)
		if err != nil || strings.Contains(string(persisted), "outside-secret") {
			t.Fatalf("symlink race archived outside content: err=%v data=%q", err, persisted)
		}
	}
}

// TestCleanRelativeRejectsBlankAndWhitespacePaths locks the fuzz regression:
// inputs that Clean collapses to blank paths (" /") must be rejected instead
// of accepted as a whitespace-only relative path.
func TestCleanRelativeRejectsBlankAndWhitespacePaths(t *testing.T) {
	rejected := []string{"", " ", "  ", "\t", " /", "/ ", ".", "..", "/abs", "../../escape"}
	for _, path := range rejected {
		if got, err := cleanRelative(path); err == nil {
			t.Fatalf("cleanRelative(%q) unexpectedly accepted as %q", path, got)
		}
	}
	accepted := map[string]string{
		"file.txt":          "file.txt",
		"sub/dir/file.txt":  "sub/dir/file.txt",
		"./a/./b/../c.txt":  "a/c.txt",
		"a..b/trace..1.log": "a..b/trace..1.log",
	}
	for input, want := range accepted {
		got, err := cleanRelative(input)
		if err != nil {
			t.Fatalf("cleanRelative(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("cleanRelative(%q) = %q, want %q", input, got, want)
		}
	}
}
