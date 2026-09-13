// Package worktree provisions owned detached Git worktrees for local sessions.
package worktree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

const marker = ".agents-worktree-owner"

type Provisioner struct {
	root string

	mu     sync.Mutex
	rootFD *os.File
}

var _ ports.WorktreeProvisioner = (*Provisioner)(nil)

func New(dataDir string) *Provisioner {
	return &Provisioner{root: filepath.Join(dataDir, "state", "worktrees")}
}

func (p *Provisioner) Provision(ctx context.Context, r ports.WorktreeRequest) (string, error) {
	if !filepath.IsAbs(r.Repository) {
		return "", fmt.Errorf("worktree: repository must be canonical absolute")
	}
	if filepath.Clean(r.Repository) != r.Repository {
		return "", fmt.Errorf("worktree: repository must be clean canonical path")
	}
	if err := p.ValidateDir(ctx, r.Repository); err != nil {
		return "", fmt.Errorf("worktree: repository path is unsafe")
	}
	if strings.TrimSpace(r.BaseRef) == "" || strings.HasPrefix(r.BaseRef, "-") || strings.ContainsAny(r.BaseRef, "\x00\r\n") {
		return "", fmt.Errorf("worktree: invalid base ref")
	}
	if strings.TrimSpace(r.Branch) == "" || strings.HasPrefix(r.Branch, "-") || strings.ContainsAny(r.Branch, "\x00\r\n") {
		return "", fmt.Errorf("worktree: invalid branch")
	}
	if out, err := p.git(ctx, r.Repository, "check-ref-format", "--branch", r.Branch).CombinedOutput(); err != nil {
		return "", fmt.Errorf("worktree: invalid branch name")
	} else {
		_ = out
	}
	if err := p.git(ctx, r.Repository, "rev-parse", "--verify", r.BaseRef+"^{commit}").Run(); err != nil {
		return "", fmt.Errorf("worktree: base ref does not resolve to a commit")
	}
	root, err := p.ownedRoot()
	if err != nil {
		return "", err
	}
	if err := validateSessionID(string(r.SessionID)); err != nil {
		return "", err
	}
	dest := filepath.Join(root, string(r.SessionID))
	if err := p.contained(dest); err != nil {
		return "", err
	}
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("worktree: destination already exists")
	} else if !os.IsNotExist(err) {
		return "", err
	}
	// A linked `git worktree add` stores a .git file whose common-dir points
	// back into the source checkout. That path is not available when the
	// container runner mounts only the session directory. Use an explicit,
	// standalone clone setup instead: it copies objects without hardlinks and
	// leaves a self-contained .git directory in the mounted worktree.
	if _, err := p.git(ctx, "", "clone", "--no-local", "--no-hardlinks", "--no-checkout", "--", r.Repository, dest).CombinedOutput(); err != nil {
		return "", fmt.Errorf("worktree: standalone clone failed")
	}
	if _, err := p.git(ctx, dest, "checkout", "--detach", r.BaseRef).CombinedOutput(); err != nil {
		_ = os.RemoveAll(dest)
		return "", fmt.Errorf("worktree: checkout failed")
	}
	// The clone's local origin would otherwise retain the source checkout path
	// inside the mounted metadata. Isolated sessions do not need a remote and
	// must not expose that host spelling to helper processes.
	if _, err := p.git(ctx, dest, "remote", "remove", "origin").CombinedOutput(); err != nil {
		_ = os.RemoveAll(dest)
		return "", fmt.Errorf("worktree: remote metadata cleanup failed")
	}
	if err := p.materializeSelfContainedWorktree(ctx, dest, string(r.SessionID)); err != nil {
		_ = os.RemoveAll(dest)
		return "", fmt.Errorf("worktree: metadata setup failed")
	}
	if err := os.WriteFile(filepath.Join(dest, marker), []byte(string(r.SessionID)+"\n"), 0o600); err != nil {
		_ = os.RemoveAll(dest)
		return "", fmt.Errorf("worktree: owner marker: %w", err)
	}
	physical, err := filepath.EvalSymlinks(dest)
	if err != nil || !filepath.IsAbs(physical) || filepath.Clean(physical) != physical {
		_ = os.RemoveAll(dest)
		return "", fmt.Errorf("worktree: standalone clone path is not canonical")
	}
	return physical, nil
}

// materializeSelfContainedWorktree keeps the linked-worktree shape expected by
// the helper image while moving all common Git metadata inside the mounted
// session directory. The .git file uses a relative path, so the same worktree
// remains valid after the host directory is presented as /workspace.
func (p *Provisioner) materializeSelfContainedWorktree(ctx context.Context, path, sessionID string) error {
	gitDir := filepath.Join(path, ".git")
	commonDir := filepath.Join(path, ".git-common")
	head, err := p.git(ctx, path, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	if err := os.Rename(gitDir, commonDir); err != nil {
		return err
	}
	adminDir := filepath.Join(commonDir, "worktrees", sessionID)
	if err := os.MkdirAll(adminDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(adminDir, "HEAD"), head, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(adminDir, "commondir"), []byte("../..\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(adminDir, "gitdir"), []byte("../../../.git\n"), 0o600); err != nil {
		return err
	}
	if index := filepath.Join(commonDir, "index"); fileExists(index) {
		if err := os.Rename(index, filepath.Join(adminDir, "index")); err != nil {
			return err
		}
	}
	if logHead := filepath.Join(commonDir, "logs", "HEAD"); fileExists(logHead) {
		if err := os.MkdirAll(filepath.Join(adminDir, "logs"), 0o700); err != nil {
			return err
		}
		if err := os.Rename(logHead, filepath.Join(adminDir, "logs", "HEAD")); err != nil {
			return err
		}
	}
	return os.WriteFile(gitDir, []byte("gitdir: .git-common/worktrees/"+sessionID+"\n"), 0o600)
}

func fileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
func (p *Provisioner) Cleanup(ctx context.Context, path string) error {
	if err := p.contained(path); err != nil {
		return err
	}
	root, err := p.ownedRoot()
	if err != nil {
		return err
	}
	if validateSessionID(filepath.Base(path)) != nil {
		return fmt.Errorf("worktree: cleanup target has invalid ownership name")
	}
	// Re-address the child through the retained root descriptor. This keeps a
	// post-validation rename of the lexical data directory from redirecting
	// cleanup to a replacement tree.
	resolved := filepath.Join(root, filepath.Base(path))
	info, err := os.Lstat(resolved)
	if err != nil {
		return fmt.Errorf("worktree: stat cleanup target: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("worktree: cleanup target is not owned directory")
	}
	// The Lstat above rejects a symlink target. Keep the descriptor-relative
	// spelling rather than resolving it back into a replaceable lexical root.
	ownerPath := filepath.Join(resolved, marker)
	owner, err := os.Lstat(ownerPath)
	if err != nil {
		return fmt.Errorf("worktree: ownership marker missing")
	}
	if !owner.Mode().IsRegular() || owner.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("worktree: ownership marker is unsafe")
	}
	ownerValue, err := os.ReadFile(ownerPath)
	if err != nil || string(ownerValue) != filepath.Base(resolved)+"\n" {
		return fmt.Errorf("worktree: ownership marker does not match target")
	}
	// Provision creates a standalone clone, so cleanup must not ask the source
	// repository to interpret a linked-worktree admin record. Remove only the
	// descriptor-safe, directly owned directory; RemoveAll does not follow
	// symlink entries and leaving the directory on any error is fail-closed.
	if err := os.RemoveAll(resolved); err != nil {
		return fmt.Errorf("worktree: standalone cleanup failed")
	}
	return nil
}

// git applies the same non-inherited environment boundary used by the runner.
// Local worktree operations must never consult host credential helpers/config.
func (p *Provisioner) git(ctx context.Context, dir string, args ...string) *exec.Cmd {
	argv := args
	if dir != "" {
		argv = append([]string{"-C", dir}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", argv...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	return cmd
}
func (p *Provisioner) contained(path string) error {
	root, err := p.ownedRoot()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// All worktree operations use the retained descriptor path. It remains bound
	// to the directory we opened even if the lexical root is replaced later.
	// Only a direct, validated child may be addressed through it.
	physicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil || (filepath.Dir(abs) != root && filepath.Dir(abs) != physicalRoot) || validateSessionID(filepath.Base(abs)) != nil {
		return fmt.Errorf("worktree: destination escapes owned root")
	}
	return nil
}

func (p *Provisioner) ownedRoot() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rootFD == nil {
		if err := os.MkdirAll(p.root, 0o700); err != nil {
			return "", fmt.Errorf("worktree: create root: %w", err)
		}
		fd, err := syscall.Open(p.root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return "", fmt.Errorf("worktree: open owned root without following links: %w", err)
		}
		p.rootFD = os.NewFile(uintptr(fd), "agents-worktree-root")
		if info, err := p.rootFD.Stat(); err != nil || !info.IsDir() {
			_ = p.rootFD.Close()
			p.rootFD = nil
			return "", fmt.Errorf("worktree: owned root is not a directory")
		}
	}
	// /proc/<our-pid>/fd is a descriptor-relative path on the supported Linux
	// platform. Retaining rootFD prevents a root-symlink replacement from
	// redirecting Git, marker, or cleanup operations after validation.
	return filepath.Join("/proc", strconv.Itoa(os.Getpid()), "fd", strconv.Itoa(int(p.rootFD.Fd()))), nil
}

func validateSessionID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
		return fmt.Errorf("worktree: invalid session id")
	}
	return nil
}

// ValidateDir asserts that path resolves to a real directory with no symlink
// components, using the same O_NOFOLLOW walk as artifact collection (ADR-011:
// current-worktree execution must fail closed on swapped components).
func (p *Provisioner) ValidateDir(_ context.Context, path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("worktree: execution dir must be canonical and absolute")
	}
	root, err := os.Open("/")
	if err != nil {
		return fmt.Errorf("worktree: open root: %w", err)
	}
	defer root.Close()
	dirFD := int(root.Fd())
	components := strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator))
	for i, component := range components {
		if component == "" || component == "." || component == ".." {
			return fmt.Errorf("worktree: invalid path component %q", component)
		}
		flags := syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW
		if i < len(components)-1 {
			flags |= syscall.O_DIRECTORY
		}
		fd, err := syscall.Openat(dirFD, component, flags, 0)
		if err != nil {
			return fmt.Errorf("worktree: resolve execution dir")
		}
		if dirFD != int(root.Fd()) {
			_ = syscall.Close(dirFD)
		}
		dirFD = fd
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(dirFD, &stat); err != nil {
		_ = syscall.Close(dirFD)
		return fmt.Errorf("worktree: stat execution dir")
	}
	_ = syscall.Close(dirFD)
	if stat.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return fmt.Errorf("worktree: execution dir is not a directory")
	}
	return nil
}
