// Package artifacts archives bounded, redacted files selected by an immutable
// session allowlist. It deliberately never follows symlinks in an agent-owned
// worktree, including symlinked parent directories.
package artifacts

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

const (
	maxArtifactBytes = 10 << 20
	maxPreviewBytes  = 64 << 10
)

type Collector struct{ root string }

var _ ports.ArtifactCollector = (*Collector)(nil)

func New(root string) *Collector { return &Collector{root: root} }

func (c *Collector) Collect(ctx context.Context, req ports.ArtifactCollectRequest) ([]domain.Artifact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Worktree == "" {
		return nil, fmt.Errorf("artifact: worktree is required")
	}
	if !safeSessionID(req.SessionID) {
		return nil, fmt.Errorf("artifact: session identity is invalid")
	}
	seen := make(map[string]struct{}, len(req.Paths))
	out := make([]domain.Artifact, 0, len(req.Paths))
	for _, requested := range req.Paths {
		path, err := cleanRelative(requested)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[path]; ok {
			return nil, fmt.Errorf("artifact: duplicate allowlist path")
		}
		seen[path] = struct{}{}
		file, err := openRegularNoFollow(req.Worktree, path)
		if err != nil {
			return nil, fmt.Errorf("artifact: open allowlisted file: %w", err)
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("artifact: stat allowlisted file: %w", err)
		}
		if !info.Mode().IsRegular() {
			file.Close()
			return nil, fmt.Errorf("artifact: allowlisted path is not a regular file")
		}
		if info.Size() > maxArtifactBytes {
			file.Close()
			return nil, fmt.Errorf("artifact: allowlisted file exceeds %d byte limit", maxArtifactBytes)
		}
		data, err := io.ReadAll(io.LimitReader(file, maxArtifactBytes+1))
		file.Close()
		if err != nil {
			return nil, fmt.Errorf("artifact: read allowlisted file: %w", err)
		}
		if len(data) > maxArtifactBytes {
			return nil, fmt.Errorf("artifact: allowlisted file exceeds %d byte limit", maxArtifactBytes)
		}
		// Persist only the redacted representation, so the artifact archive does
		// not become a plaintext-secret retention path.
		redacted := []byte(domain.RedactKnownSecrets(string(data), req.Secrets))
		digest := sha256.Sum256(redacted)
		destination := filepath.Join(c.root, "artifacts", string(req.SessionID), filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return nil, fmt.Errorf("artifact: create archive dir: %w", err)
		}
		if err := os.WriteFile(destination, redacted, 0o600); err != nil {
			return nil, fmt.Errorf("artifact: write archive: %w", err)
		}
		preview := redacted
		if len(preview) > maxPreviewBytes {
			preview = preview[:maxPreviewBytes]
		}
		out = append(out, domain.Artifact{Name: path, PathOrURI: destination, SizeBytes: int64(len(redacted)), SHA256: fmt.Sprintf("%x", digest), Preview: string(preview)})
	}
	return out, nil
}

func safeSessionID(id domain.ID) bool {
	return id != "" && filepath.Base(string(id)) == string(id) && string(id) != "." && string(id) != ".."
}

func cleanRelative(path string) (string, error) {
	// Validate the CLEANED form, not the raw input: inputs like " /" are not
	// absolute but Clean collapses them to blank paths (fuzz regression).
	if filepath.IsAbs(path) {
		return "", fmt.Errorf("artifact: allowlist path must be a non-empty relative path")
	}
	clean := filepath.Clean(path)
	if strings.TrimSpace(clean) == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("artifact: allowlist path escapes worktree")
	}
	return filepath.ToSlash(clean), nil
}

// openRegularNoFollow resolves every component relative to an already-open
// worktree descriptor. O_NOFOLLOW makes a parent symlink swap fail atomically;
// retaining directory descriptors prevents a rename race from redirecting later
// resolution outside the worktree.
func openRegularNoFollow(worktree, path string) (*os.File, error) {
	root, err := os.Open(worktree)
	if err != nil {
		return nil, fmt.Errorf("artifact: open worktree: %w", err)
	}
	defer root.Close()
	info, err := root.Stat()
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("artifact: worktree is not a directory")
	}
	rootFD := int(root.Fd())
	dirFD := rootFD
	components := strings.Split(filepath.FromSlash(path), string(filepath.Separator))
	for i, component := range components {
		flags := syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW
		if i < len(components)-1 {
			flags |= syscall.O_DIRECTORY
		}
		fd, err := syscall.Openat(dirFD, component, flags, 0)
		if dirFD != rootFD {
			_ = syscall.Close(dirFD)
		}
		if err != nil {
			return nil, fmt.Errorf("artifact: open allowlisted file: %w", err)
		}
		if i == len(components)-1 {
			return os.NewFile(uintptr(fd), path), nil
		}
		dirFD = fd
	}
	return nil, fmt.Errorf("artifact: allowlist path is invalid")
}
