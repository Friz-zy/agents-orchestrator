package logs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage/sqlite"
)

func setupArtifactStore(t *testing.T) (*sqlite.SQLiteStore, func()) {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		store.Close()
		t.Fatalf("migrate: %v", err)
	}
	return store, func() { store.Close() }
}

func createPrereqs(t *testing.T, store *sqlite.SQLiteStore, projectID, taskID, sessionID string) {
	t.Helper()
	now := time.Now()
	proj := &domain.Project{
		ID:        projectID,
		Name:      "test-project",
		CreatedBy: "test",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateProject(context.Background(), proj); err != nil {
		t.Fatalf("create project: %v", err)
	}
	tsk := &domain.Task{
		ID:        taskID,
		Kind:      domain.TaskKindTask,
		Title:     "test-task",
		Status:    domain.TaskStatusBacklog,
		Source:    domain.TaskSourceCLI,
		CreatedBy: "test",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateTask(context.Background(), tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	sess := &domain.AgentSession{
		ID:              sessionID,
		TaskID:          taskID,
		AgentProfileRef: "test-agent",
		RunnerRef:       "test-runner",
		Mode:            domain.SessionModeInteractive,
		Status:          domain.SessionStatusRunning,
		Command:         "test-command",
		CreatedBy:       "test",
		CreatedAt:       now,
	}
	if err := store.CreateSession(context.Background(), sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
}

func TestArtifactCollector_Collect(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-1", "task-1", "sess-1")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test-report.txt")
	err := os.WriteFile(filePath, []byte("report content"), 0644)
	if err != nil {
		t.Fatalf("write test file: %v", err)
	}

	c := NewArtifactCollector(store, "proj-1", "sess-1", "task-1", nil, 0, nil)
	ctx := context.Background()

	art, err := c.Collect(ctx, filePath, "report")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if art.Name != "test-report.txt" {
		t.Errorf("expected name 'test-report.txt', got %q", art.Name)
	}
	if art.PathOrURI != filePath {
		t.Errorf("expected path %q, got %q", filePath, art.PathOrURI)
	}
	if art.Type != "report" {
		t.Errorf("expected type 'report', got %q", art.Type)
	}

	retrieved, err := store.GetArtifact(ctx, art.ID)
	if err != nil {
		t.Fatalf("get artifact: %v", err)
	}
	if retrieved.ID != art.ID {
		t.Errorf("artifact ID mismatch")
	}
}

func TestArtifactCollector_SizeLimit(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-size", "task-size", "sess-size")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "big-file.txt")
	err := os.WriteFile(filePath, make([]byte, 2048), 0644)
	if err != nil {
		t.Fatalf("write test file: %v", err)
	}

	c := NewArtifactCollector(store, "proj-size", "sess-size", "task-size", nil, 1024, nil)
	ctx := context.Background()

	_, err = c.Collect(ctx, filePath, "file")
	if err == nil {
		t.Fatal("expected error for oversized artifact")
	}
	if !strings.Contains(err.Error(), "exceeds max size") {
		t.Errorf("expected size limit error, got: %v", err)
	}
}

func TestArtifactCollector_DefaultMaxSize(t *testing.T) {
	c := NewArtifactCollector(nil, "p", "s", "t", nil, -1, nil)
	if c.maxSize != 10*1024*1024 {
		t.Errorf("expected default maxSize 10MB, got %d", c.maxSize)
	}
}

func TestArtifactCollector_AllowList(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-al", "task-al", "sess-al")

	tmpDir := t.TempDir()

	allowedFile := filepath.Join(tmpDir, "allowed.txt")
	os.WriteFile(allowedFile, []byte("ok"), 0644)

	deniedFile := filepath.Join(tmpDir, "denied.log")
	os.WriteFile(deniedFile, []byte("nope"), 0644)

	c := NewArtifactCollector(store, "proj-al", "sess-al", "task-al", []string{"*.txt", "*.md"}, 0, nil)
	ctx := context.Background()

	_, err := c.Collect(ctx, allowedFile, "file")
	if err != nil {
		t.Fatalf("expected allowed file to pass: %v", err)
	}

	_, err = c.Collect(ctx, deniedFile, "file")
	if err == nil {
		t.Fatal("expected denied file to be rejected")
	}
	if !strings.Contains(err.Error(), "not in allowlist") {
		t.Errorf("expected allowlist error, got: %v", err)
	}
}

func TestArtifactCollector_EmptyAllowListAllowsAll(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-empty", "task-empty", "sess-empty")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "anything.xyz")
	os.WriteFile(filePath, []byte("data"), 0644)

	c := NewArtifactCollector(store, "proj-empty", "sess-empty", "task-empty", nil, 0, nil)
	ctx := context.Background()

	_, err := c.Collect(ctx, filePath, "file")
	if err != nil {
		t.Fatalf("expected empty allowlist to allow all: %v", err)
	}
}

func TestArtifactCollector_PathTraversal(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-trav", "task-trav", "sess-trav")

	baseDir := t.TempDir()
	allowedDir := filepath.Join(baseDir, "allowed")
	if err := os.MkdirAll(allowedDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// A legitimate path containing ".." that still resolves within baseDir.
	dotdotFile := filepath.Join(allowedDir, "my..file.txt")
	if err := os.WriteFile(dotdotFile, []byte("ok"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}

	c := NewArtifactCollector(store, "proj-trav", "sess-trav", "task-trav", nil, 0, nil)
	c.SetBaseDir(baseDir)
	ctx := context.Background()

	if _, err := c.Collect(ctx, dotdotFile, "file"); err != nil {
		t.Fatalf("expected in-base path with '..' to be allowed: %v", err)
	}

	// A path that resolves outside the base directory.
	escaping := filepath.Join(baseDir, "..", "..", "etc", "passwd")
	_, err := c.Collect(ctx, escaping, "file")
	if err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
	if !strings.Contains(err.Error(), "traversal") {
		t.Errorf("expected traversal error, got: %v", err)
	}
}

func TestArtifactCollector_NonExistentFile(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-ne", "task-ne", "sess-ne")

	c := NewArtifactCollector(store, "proj-ne", "sess-ne", "task-ne", nil, 0, nil)
	ctx := context.Background()

	_, err := c.Collect(ctx, "/nonexistent/file.txt", "file")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestArtifactCollector_DirectoryRelativeGlob(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-glob", "task-glob", "sess-glob")

	baseDir := t.TempDir()
	reportsDir := filepath.Join(baseDir, "reports")
	if err := os.MkdirAll(reportsDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	matched := filepath.Join(reportsDir, "summary.txt")
	os.WriteFile(matched, []byte("ok"), 0644)
	miss := filepath.Join(reportsDir, "summary.log")
	os.WriteFile(miss, []byte("nope"), 0644)

	c := NewArtifactCollector(store, "proj-glob", "sess-glob", "task-glob", []string{"reports/*.txt"}, 0, nil)
	c.SetBaseDir(baseDir)
	ctx := context.Background()

	if _, err := c.Collect(ctx, matched, "file"); err != nil {
		t.Fatalf("expected directory-relative glob to match: %v", err)
	}
	_, err := c.Collect(ctx, miss, "file")
	if err == nil {
		t.Fatal("expected non-matching glob to be rejected")
	}
}

func TestArtifactCollector_PreviewRedaction(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-prev", "task-prev", "sess-prev")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "preview.txt")
	content := "token=my-secret-123 and more text here that follows"
	if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}

	r := NewRedactor([]string{"my-secret-123"})
	c := NewArtifactCollector(store, "proj-prev", "sess-prev", "task-prev", nil, 0, r)
	ctx := context.Background()

	preview, err := c.Preview(ctx, filePath, len(content))
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if strings.Contains(preview, "my-secret-123") {
		t.Errorf("preview not redacted: %s", preview)
	}
	if !strings.Contains(preview, "[REDACTED]") {
		t.Errorf("expected redaction marker in preview: %s", preview)
	}
}

func TestArtifactCollector_PreviewMaxBytes(t *testing.T) {
	store, cleanup := setupArtifactStore(t)
	defer cleanup()

	createPrereqs(t, store, "proj-pmb", "task-pmb", "sess-pmb")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "preview.txt")
	content := "0123456789abcdef"
	os.WriteFile(filePath, []byte(content), 0644)

	c := NewArtifactCollector(store, "proj-pmb", "sess-pmb", "task-pmb", nil, 0, nil)
	ctx := context.Background()

	preview, err := c.Preview(ctx, filePath, 4)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview != "0123" {
		t.Errorf("expected first 4 bytes, got %q", preview)
	}
}
