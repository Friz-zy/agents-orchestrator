package logs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type ArtifactCollector struct {
	store      storage.Store
	projectID  string
	sessionID  string
	taskID     string
	baseDir    string
	allowGlobs []string
	maxSize    int64
	redactor   *Redactor
}

func NewArtifactCollector(store storage.Store, projectID, sessionID, taskID string, allowGlobs []string, maxSize int64, redactor *Redactor) *ArtifactCollector {
	if maxSize <= 0 {
		maxSize = 10 * 1024 * 1024
	}
	return &ArtifactCollector{
		store:      store,
		projectID:  projectID,
		sessionID:  sessionID,
		taskID:     taskID,
		allowGlobs: allowGlobs,
		maxSize:    maxSize,
		redactor:   redactor,
	}
}

// SetBaseDir configures the base directory that collected artifact paths
// must remain within. When set, validatePath rejects any resolved path that
// escapes baseDir, and isAllowed matches globs against paths relative to it.
func (c *ArtifactCollector) SetBaseDir(dir string) {
	c.baseDir = dir
}

func (c *ArtifactCollector) Collect(ctx context.Context, path string, artifactType string) (*domain.Artifact, error) {
	if err := c.validatePath(path); err != nil {
		return nil, fmt.Errorf("validate path: %w", err)
	}

	if !c.isAllowed(path) {
		return nil, fmt.Errorf("artifact path not in allowlist: %s", path)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat: %w", err)
	}
	if info.Size() > c.maxSize {
		return nil, fmt.Errorf("artifact exceeds max size %d: %d", c.maxSize, info.Size())
	}

	id, _ := idpkg.New()
	art := &domain.Artifact{
		ID:        id,
		ProjectID: &c.projectID,
		TaskID:    &c.taskID,
		SessionID: &c.sessionID,
		Type:      domain.ArtifactType(artifactType),
		Name:      filepath.Base(path),
		PathOrURI: path,
		CreatedBy: "system",
		CreatedAt: time.Now(),
	}

	if err := c.store.CreateArtifact(ctx, art); err != nil {
		return nil, fmt.Errorf("create artifact: %w", err)
	}
	return art, nil
}

func (c *ArtifactCollector) validatePath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	if c.baseDir == "" {
		return nil
	}
	base, err := filepath.Abs(c.baseDir)
	if err != nil {
		return fmt.Errorf("resolve base dir: %w", err)
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return fmt.Errorf("path traversal: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path traversal: resolved path outside base directory: %s", abs)
	}
	return nil
}

func (c *ArtifactCollector) isAllowed(path string) bool {
	if len(c.allowGlobs) == 0 {
		return true
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	rel := path
	if c.baseDir != "" {
		if base, berr := filepath.Abs(c.baseDir); berr == nil {
			if r, rerr := filepath.Rel(base, abs); rerr == nil {
				rel = r
			}
		}
	}
	base := filepath.Base(path)
	for _, glob := range c.allowGlobs {
		if matched, _ := filepath.Match(glob, base); matched {
			return true
		}
		if matched, _ := filepath.Match(glob, rel); matched {
			return true
		}
	}
	return false
}

// Preview reads up to maxBytes from the artifact file at artifactPath and
// returns the content with the configured redactor applied. If no redactor
// is configured the raw content is returned unchanged.
func (c *ArtifactCollector) Preview(ctx context.Context, artifactPath string, maxBytes int) (string, error) {
	if err := c.validatePath(artifactPath); err != nil {
		return "", fmt.Errorf("validate path: %w", err)
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	f, err := os.Open(artifactPath)
	if err != nil {
		return "", fmt.Errorf("open artifact: %w", err)
	}
	defer f.Close()

	buf := make([]byte, maxBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", fmt.Errorf("read artifact: %w", err)
	}
	content := string(buf[:n])
	if c.redactor != nil {
		content = c.redactor.Redact(content)
	}
	return content, nil
}
