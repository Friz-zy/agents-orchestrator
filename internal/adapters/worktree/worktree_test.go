package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}
func TestProvisionRejectsTraversalAndCleansOwnedWorktree(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init")
	git(t, repo, "config", "user.email", "test@example.invalid")
	git(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "a")
	git(t, repo, "commit", "-m", "initial")
	p := New(t.TempDir())
	ctx := context.Background()
	if _, err := p.Provision(ctx, ports.WorktreeRequest{Repository: repo, BaseRef: "HEAD", Branch: "../../escape", SessionID: domain.ID("s")}); err == nil {
		t.Fatal("expected branch traversal rejection")
	}
	path, err := p.Provision(ctx, ports.WorktreeRequest{Repository: repo, BaseRef: "HEAD", Branch: "agents/s", SessionID: domain.ID("s")})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Cleanup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("owned worktree remains: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.Cleanup(ctx, outside); err == nil {
		t.Fatal("expected containment rejection")
	}
}

func TestCleanupResolvesOwnedRootAndRejectsSymlinkOrUnsafeMarker(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init")
	git(t, repo, "config", "user.email", "test@example.invalid")
	git(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "a")
	git(t, repo, "commit", "-m", "initial")
	dataReal := t.TempDir()
	dataLink := filepath.Join(t.TempDir(), "data-link")
	if err := os.Symlink(dataReal, dataLink); err != nil {
		t.Fatal(err)
	}
	p := New(dataLink)
	path, err := p.Provision(context.Background(), ports.WorktreeRequest{Repository: repo, BaseRef: "HEAD", Branch: "agents/symlink", SessionID: domain.ID("symlink")})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) == filepath.Join(dataLink, "state", "worktrees") {
		t.Fatal("provision returned lexical symlink root instead of resolved owned root")
	}
	if err := p.Cleanup(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	root, err := p.ownedRoot()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escaped")); err != nil {
		t.Fatal(err)
	}
	if err := p.Cleanup(context.Background(), filepath.Join(root, "escaped")); err == nil {
		t.Fatal("cleanup accepted symlink escaping owned root")
	}
	fake := filepath.Join(root, "fake")
	if err := os.Mkdir(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "marker"), filepath.Join(fake, marker)); err != nil {
		t.Fatal(err)
	}
	if err := p.Cleanup(context.Background(), fake); err == nil {
		t.Fatal("cleanup accepted symlink ownership marker")
	}
}

func TestProvisionRetainsNoFollowRootAcrossSymlinkReplacement(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init")
	git(t, repo, "config", "user.email", "test@example.invalid")
	git(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "a")
	git(t, repo, "commit", "-m", "initial")

	data := t.TempDir()
	p := New(data)
	if err := os.MkdirAll(p.root, 0o700); err != nil {
		t.Fatal(err)
	}
	// Open and retain the directory before an attacker-controlled lexical path
	// is swapped to a symlink. The test is deterministic because ownedRoot
	// caches the descriptor before the replacement.
	if _, err := p.ownedRoot(); err != nil {
		t.Fatal(err)
	}
	held := p.root + ".held"
	if err := os.Rename(p.root, held); err != nil {
		t.Fatal(err)
	}
	replacement := t.TempDir()
	if err := os.Symlink(replacement, p.root); err != nil {
		t.Fatal(err)
	}

	path, err := p.Provision(context.Background(), ports.WorktreeRequest{Repository: repo, BaseRef: "HEAD", Branch: "agents/root-swap", SessionID: domain.ID("root-swap")})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(resolved) != held {
		t.Fatalf("worktree followed replacement root: resolved=%q held=%q", resolved, held)
	}
	if _, err := os.Stat(filepath.Join(replacement, "root-swap")); !os.IsNotExist(err) {
		t.Fatalf("replacement root was used: %v", err)
	}
	if err := p.Cleanup(context.Background(), path); err != nil {
		t.Fatal(err)
	}
}
