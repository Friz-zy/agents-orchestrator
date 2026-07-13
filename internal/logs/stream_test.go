package logs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage/sqlite"
)

func setupStore(t *testing.T) (*sqlite.SQLiteStore, func()) {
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

func createProject(t *testing.T, store *sqlite.SQLiteStore, id, name string) {
	t.Helper()
	idVal, _ := idpkg.New()
	if id != "" {
		idVal = id
	}
	if name == "" {
		name = "test-project"
	}
	now := time.Now()
	proj := &domain.Project{
		ID:        idVal,
		Name:      name,
		CreatedBy: "test",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateProject(context.Background(), proj); err != nil {
		t.Fatalf("create project: %v", err)
	}
}

func createTask(t *testing.T, store *sqlite.SQLiteStore, id, title string) {
	t.Helper()
	idVal, _ := idpkg.New()
	if id != "" {
		idVal = id
	}
	if title == "" {
		title = "test-task"
	}
	now := time.Now()
	tsk := &domain.Task{
		ID:        idVal,
		Kind:      domain.TaskKindTask,
		Title:     title,
		Status:    domain.TaskStatusBacklog,
		Source:    domain.TaskSourceCLI,
		CreatedBy: "test",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateTask(context.Background(), tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
}

func createSession(t *testing.T, store *sqlite.SQLiteStore, id, taskID string) {
	t.Helper()
	idVal, _ := idpkg.New()
	if id != "" {
		idVal = id
	}
	now := time.Now()
	sess := &domain.AgentSession{
		ID:              idVal,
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

func TestStreamWriter_Write(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-1")
	createSession(t, store, "session-1", taskID)

	w := NewStreamWriter(store, "session-1", nil, false)
	ctx := context.Background()

	err := w.Write(ctx, domain.StreamTypeStdout, "line 1")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	err = w.Write(ctx, domain.StreamTypeStdout, "line 2")
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	records, err := store.ListStreamRecords(ctx, "session-1", 0, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(records))
	}
	if records[0].Sequence != 1 {
		t.Errorf("expected sequence 1, got %d", records[0].Sequence)
	}
	if records[1].Sequence != 2 {
		t.Errorf("expected sequence 2, got %d", records[1].Sequence)
	}
	if records[0].Content != "line 1" {
		t.Errorf("expected 'line 1', got %q", records[0].Content)
	}
}

func TestStreamWriter_SequenceOrdering(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-seq")
	createSession(t, store, "session-seq", taskID)

	w := NewStreamWriter(store, "session-seq", nil, false)
	ctx := context.Background()

	for i := 1; i <= 10; i++ {
		err := w.Write(ctx, domain.StreamTypeStderr, "msg")
		if err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}

	records, err := store.ListStreamRecords(ctx, "session-seq", 0, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(records) != 10 {
		t.Fatalf("expected 10 records, got %d", len(records))
	}
	for i, r := range records {
		expectedSeq := i + 1
		if r.Sequence != expectedSeq {
			t.Errorf("record %d: expected sequence %d, got %d", i, expectedSeq, r.Sequence)
		}
	}
}

func TestStreamWriter_StdinFiltering(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("stdin_recorded_when_enabled", func(t *testing.T) {
		taskID, _ := idpkg.New()
		createTask(t, store, taskID, "task-stdin-on")
		createSession(t, store, "session-stdin-on", taskID)

		w := NewStreamWriter(store, "session-stdin-on", nil, true)
		err := w.Write(ctx, domain.StreamTypeStdin, "stdin data")
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		records, _ := store.ListStreamRecords(ctx, "session-stdin-on", 0, 0)
		if len(records) != 1 {
			t.Fatalf("expected 1 record, got %d", len(records))
		}
		if records[0].StreamType != domain.StreamTypeStdin {
			t.Errorf("expected stdin type, got %s", records[0].StreamType)
		}
	})

	t.Run("stdin_filtered_when_disabled", func(t *testing.T) {
		taskID, _ := idpkg.New()
		createTask(t, store, taskID, "task-stdin-off")
		createSession(t, store, "session-stdin-off", taskID)

		w := NewStreamWriter(store, "session-stdin-off", nil, false)
		err := w.Write(ctx, domain.StreamTypeStdin, "stdin data")
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		records, _ := store.ListStreamRecords(ctx, "session-stdin-off", 0, 0)
		if len(records) != 0 {
			t.Fatalf("expected 0 records, got %d", len(records))
		}
	})

	t.Run("stdout_always_recorded", func(t *testing.T) {
		taskID, _ := idpkg.New()
		createTask(t, store, taskID, "task-stdout")
		createSession(t, store, "session-stdout-off", taskID)

		w := NewStreamWriter(store, "session-stdout-off", nil, false)
		err := w.Write(ctx, domain.StreamTypeStdout, "stdout data")
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		records, _ := store.ListStreamRecords(ctx, "session-stdout-off", 0, 0)
		if len(records) != 1 {
			t.Fatalf("expected 1 record, got %d", len(records))
		}
	})
}

func TestStreamWriter_Redaction(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-redact")
	createSession(t, store, "session-redact", taskID)

	r := NewRedactor([]string{"my-secret-123"})
	w := NewStreamWriter(store, "session-redact", r, false)
	ctx := context.Background()

	err := w.Write(ctx, domain.StreamTypeStdout, "using token my-secret-123 here")
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	records, _ := store.ListStreamRecords(ctx, "session-redact", 0, 0)
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if !records[0].Redacted {
		t.Error("expected redacted=true")
	}
	if strings.Contains(records[0].Content, "my-secret-123") {
		t.Error("secret not redacted from content")
	}
}

func TestStreamWriter_WriteReader(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-reader")
	createSession(t, store, "session-reader", taskID)

	w := NewStreamWriter(store, "session-reader", nil, false)
	ctx := context.Background()

	input := "line1\nline2\nline3\n"
	r := io.NopCloser(strings.NewReader(input))

	err := w.WriteReader(ctx, domain.StreamTypeStdout, r)
	if err != nil {
		t.Fatalf("writeReader: %v", err)
	}

	records, _ := store.ListStreamRecords(ctx, "session-reader", 0, 0)
	if len(records) != 3 {
		t.Fatalf("expected 3 records, got %d", len(records))
	}
}

func TestStreamWriter_RedactionOnWrite(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-redact2")
	createSession(t, store, "session-redact2", taskID)

	ctx := context.Background()

	r := NewRedactor([]string{"sk-abc123"})
	w := NewStreamWriter(store, "session-redact2", r, false)

	w.Write(ctx, domain.StreamTypeStdout, "API key: sk-abc123 used")
	w.Write(ctx, domain.StreamTypeStdout, "Bearer sk-abc123 auth")

	records, _ := store.ListStreamRecords(ctx, "session-redact2", 0, 0)
	for _, rec := range records {
		if strings.Contains(rec.Content, "sk-abc123") {
			t.Errorf("record contains unredacted secret: %s", rec.Content)
		}
	}
}

func TestStreamWriter_RawRetention(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-raw")
	createSession(t, store, "session-raw", taskID)

	rawPath := filepath.Join(t.TempDir(), "raw.log")
	r := NewRedactor([]string{"my-secret-123"})
	w := NewStreamWriter(store, "session-raw", r, false)
	w.SetRawLogPath(rawPath)
	w.SetRawRetention(true)
	defer w.Close()

	ctx := context.Background()
	if err := w.Write(ctx, domain.StreamTypeStdout, "using token my-secret-123 here"); err != nil {
		t.Fatalf("write: %v", err)
	}

	records, _ := store.ListStreamRecords(ctx, "session-raw", 0, 0)
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if !records[0].Redacted {
		t.Error("expected stored record to be redacted")
	}
	if strings.Contains(records[0].Content, "my-secret-123") {
		t.Error("stored record should not contain raw secret")
	}

	data, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatalf("read raw log: %v", err)
	}
	if !strings.Contains(string(data), "my-secret-123") {
		t.Errorf("raw log should contain unredacted content: %s", string(data))
	}
}

func TestStreamWriter_RawRetentionDisabled(t *testing.T) {
	store, cleanup := setupStore(t)
	defer cleanup()

	taskID, _ := idpkg.New()
	createTask(t, store, taskID, "task-rawoff")
	createSession(t, store, "session-rawoff", taskID)

	rawPath := filepath.Join(t.TempDir(), "raw.log")
	r := NewRedactor([]string{"my-secret-123"})
	w := NewStreamWriter(store, "session-rawoff", r, false)
	w.SetRawLogPath(rawPath)
	defer w.Close()

	ctx := context.Background()
	if err := w.Write(ctx, domain.StreamTypeStdout, "token my-secret-123"); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := os.Stat(rawPath); err == nil {
		t.Error("raw log should not be created when retention disabled")
	}
}

func TestSplitProtocolStream(t *testing.T) {
	records := []*domain.StreamRecord{
		{ID: "1", StreamType: domain.StreamTypeStdout, Content: "human out"},
		{ID: "2", StreamType: domain.StreamTypeProtocol, Content: "{\"event\":\"x\"}"},
		{ID: "3", StreamType: domain.StreamTypeStderr, Content: "human err"},
		{ID: "4", StreamType: domain.StreamTypeProtocol, Content: "{\"event\":\"y\"}"},
		{ID: "5", StreamType: domain.StreamTypePTY, Content: "pty"},
	}

	protocol, human := SplitProtocolStream(records)
	if len(protocol) != 2 {
		t.Fatalf("expected 2 protocol records, got %d", len(protocol))
	}
	if len(human) != 3 {
		t.Fatalf("expected 3 human records, got %d", len(human))
	}
	for _, r := range protocol {
		if r.StreamType != domain.StreamTypeProtocol {
			t.Errorf("protocol slice contains non-protocol type: %s", r.StreamType)
		}
	}
	for _, r := range human {
		if r.StreamType == domain.StreamTypeProtocol {
			t.Errorf("human slice contains protocol type")
		}
	}
}
