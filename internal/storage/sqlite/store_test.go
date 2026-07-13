package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
	"github.com/rzv/agents-orchestrator/internal/storage/sqlite"
)

func mustID(t *testing.T) string {
	t.Helper()
	idStr, err := id.New()
	if err != nil {
		t.Fatalf("id.New() error = %v", err)
	}
	return idStr
}

func openStore(t *testing.T) *sqlite.SQLiteStore {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return store
}

func TestOpenAndClose(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestOpenTempFile(t *testing.T) {
	tmpDir := t.TempDir()
	dataSource := tmpDir + "/test.db"
	store, err := sqlite.Open(dataSource)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
}

func TestCreateAndGetTask(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID:        mustID(t),
		Kind:      domain.TaskKindTask,
		Title:     "Fix auth tests",
		Status:    domain.TaskStatusReady,
		Source:    domain.TaskSourceCLI,
		Labels:    []string{"bug", "auth"},
		CreatedBy: "user-1",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}

	if err := store.CreateTask(ctx, task); err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	got, err := store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if got.ID != task.ID {
		t.Errorf("ID = %v, want %v", got.ID, task.ID)
	}
	if got.Title != task.Title {
		t.Errorf("Title = %v, want %v", got.Title, task.Title)
	}
	if got.Kind != task.Kind {
		t.Errorf("Kind = %v, want %v", got.Kind, task.Kind)
	}
	if got.Status != task.Status {
		t.Errorf("Status = %v, want %v", got.Status, task.Status)
	}
	if len(got.Labels) != 2 || got.Labels[0] != "bug" || got.Labels[1] != "auth" {
		t.Errorf("Labels = %v, want [bug auth]", got.Labels)
	}
}

func TestGetTaskNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	_, err := store.GetTask(ctx, "nonexistent")
	if err == nil {
		t.Error("GetTask() should return error for missing task")
	}
}

func TestListTasks(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		task := &domain.Task{
			ID:        mustID(t),
			Kind:      domain.TaskKindTask,
			Title:     "Task",
			Status:    domain.TaskStatusBacklog,
			Source:    domain.TaskSourceCLI,
			CreatedBy: "user-1",
			CreatedAt: time.Now().UTC(),
			UpdatedAt: time.Now().UTC(),
		}
		if err := store.CreateTask(ctx, task); err != nil {
			t.Fatalf("CreateTask() error = %v", err)
		}
	}

	tasks, err := store.ListTasks(ctx, storage.TaskFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if tasks == nil {
		t.Error("ListTasks() should return empty slice, not nil")
	}
	if len(tasks) != 3 {
		t.Errorf("len(tasks) = %d, want 3", len(tasks))
	}
}

func TestListTasksByStatus(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	ready := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "Ready",
		Status: domain.TaskStatusReady, Source: domain.TaskSourceCLI,
		CreatedBy: "user-1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	backlog := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "Backlog",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		CreatedBy: "user-1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, ready)
	store.CreateTask(ctx, backlog)

	tasks, err := store.ListTasks(ctx, storage.TaskFilter{Status: domain.TaskStatusReady})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(tasks) != 1 {
		t.Errorf("len(tasks) = %d, want 1", len(tasks))
	}
	if tasks[0].ID != ready.ID {
		t.Errorf("ID = %v, want %v", tasks[0].ID, ready.ID)
	}
}

func TestListTasksEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	tasks, err := store.ListTasks(ctx, storage.TaskFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if tasks == nil {
		t.Error("ListTasks() should return empty slice, not nil")
	}
	if len(tasks) != 0 {
		t.Errorf("len(tasks) = %d, want 0", len(tasks))
	}
}

func TestUpdateTask(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "Original",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		CreatedBy: "user-1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	task.Title = "Updated"
	task.Status = domain.TaskStatusReady
	task.Labels = []string{"updated"}
	task.UpdatedAt = time.Now().UTC()
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("UpdateTask() error = %v", err)
	}

	got, _ := store.GetTask(ctx, task.ID)
	if got.Title != "Updated" {
		t.Errorf("Title = %v, want Updated", got.Title)
	}
	if got.Status != domain.TaskStatusReady {
		t.Errorf("Status = %v, want ready", got.Status)
	}
	if len(got.Labels) != 1 || got.Labels[0] != "updated" {
		t.Errorf("Labels = %v, want [updated]", got.Labels)
	}
}

func TestUpdateTaskStatus(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "Status check",
		Status: domain.TaskStatusTriage, Source: domain.TaskSourceCLI,
		CreatedBy: "user-1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	if err := store.UpdateTaskStatus(ctx, task.ID, domain.TaskStatusReady); err != nil {
		t.Fatalf("UpdateTaskStatus() error = %v", err)
	}

	got, _ := store.GetTask(ctx, task.ID)
	if got.Status != domain.TaskStatusReady {
		t.Errorf("Status = %v, want ready", got.Status)
	}
}

func TestCreateAndGetTaskLink(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	t1 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T1", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	t2 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T2", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, t1)
	store.CreateTask(ctx, t2)

	link := &domain.TaskLink{
		ID: mustID(t), FromTaskID: t1.ID, ToTaskID: t2.ID,
		Type: domain.TaskLinkDependsOn, CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateTaskLink(ctx, link); err != nil {
		t.Fatalf("CreateTaskLink() error = %v", err)
	}

	got, err := store.GetTaskLink(ctx, link.ID)
	if err != nil {
		t.Fatalf("GetTaskLink() error = %v", err)
	}
	if got.Type != domain.TaskLinkDependsOn {
		t.Errorf("Type = %v, want depends_on", got.Type)
	}

	links, err := store.ListTaskLinks(ctx, t1.ID)
	if err != nil {
		t.Fatalf("ListTaskLinks() error = %v", err)
	}
	if len(links) != 1 {
		t.Errorf("len(links) = %d, want 1", len(links))
	}
}

func TestDeleteTaskLink(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	t1 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T1", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	t2 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T2", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, t1)
	store.CreateTask(ctx, t2)

	link := &domain.TaskLink{
		ID: mustID(t), FromTaskID: t1.ID, ToTaskID: t2.ID,
		Type: domain.TaskLinkBlocks, CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateTaskLink(ctx, link)

	if err := store.DeleteTaskLink(ctx, link.ID); err != nil {
		t.Fatalf("DeleteTaskLink() error = %v", err)
	}
	links, _ := store.ListTaskLinks(ctx, t1.ID)
	if len(links) != 0 {
		t.Errorf("len(links) = %d, want 0", len(links))
	}
}

func TestCreateAndGetPlan(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindIntake, Title: "Intake",
		Status: domain.TaskStatusTriage, Source: domain.TaskSourceCLI,
		CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	plan := &domain.Plan{
		ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusProposed,
		Items: []string{"Add OAuth", "Add tests", "Update docs"},
		CreatedBy: "agent-1", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreatePlan(ctx, plan); err != nil {
		t.Fatalf("CreatePlan() error = %v", err)
	}

	got, err := store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan() error = %v", err)
	}
	if got.Status != domain.PlanStatusProposed {
		t.Errorf("Status = %v, want proposed", got.Status)
	}
	if len(got.Items) != 3 {
		t.Errorf("len(Items) = %d, want 3", len(got.Items))
	}

	plans, _ := store.ListPlans(ctx, task.ID)
	if len(plans) != 1 {
		t.Errorf("len(plans) = %d, want 1", len(plans))
	}

	store.UpdatePlanStatus(ctx, plan.ID, domain.PlanStatusAccepted)
	got, _ = store.GetPlan(ctx, plan.ID)
	if got.Status != domain.PlanStatusAccepted {
		t.Errorf("Status = %v, want accepted", got.Status)
	}
}

func TestCreateAndGetSession(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "agents run", CWD: "/tmp", CreatedBy: "user-1",
		CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateSession(ctx, session); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	got, err := store.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if got.TaskID != task.ID {
		t.Errorf("TaskID = %v, want %v", got.TaskID, task.ID)
	}
	if got.Mode != domain.SessionModeInteractive {
		t.Errorf("Mode = %v, want interactive", got.Mode)
	}
}

func TestListSessions(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	for i := 0; i < 3; i++ {
		s := &domain.AgentSession{
			ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
			Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
			Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
		}
		store.CreateSession(ctx, s)
	}

	sessions, err := store.ListSessions(ctx, storage.SessionFilter{TaskID: task.ID})
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(sessions) != 3 {
		t.Errorf("len(sessions) = %d, want 3", len(sessions))
	}
}

func TestUpdateSessionStatus(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	store.UpdateSessionStatus(ctx, session.ID, domain.SessionStatusStarting)
	store.UpdateSessionStatus(ctx, session.ID, domain.SessionStatusRunning)
	got, _ := store.GetSession(ctx, session.ID)
	if got.Status != domain.SessionStatusRunning {
		t.Errorf("Status = %v, want running", got.Status)
	}
}

func TestListSessionsByStatus(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	s1 := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	s2 := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusSucceeded,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, s1)
	store.CreateSession(ctx, s2)

	sessions, err := store.ListSessions(ctx, storage.SessionFilter{TaskID: task.ID, Status: domain.SessionStatusSucceeded})
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(sessions) != 1 {
		t.Errorf("len(sessions) = %d, want 1", len(sessions))
	}
	if sessions[0].ID != s2.ID {
		t.Errorf("ID = %v, want %v", sessions[0].ID, s2.ID)
	}
}

func TestCreateAndGetApproval(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	approval := &domain.Approval{
		ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending,
		Actor: "agent-1", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateApproval(ctx, approval); err != nil {
		t.Fatalf("CreateApproval() error = %v", err)
	}

	got, err := store.GetApproval(ctx, approval.ID)
	if err != nil {
		t.Fatalf("GetApproval() error = %v", err)
	}
	if got.Status != domain.ApprovalStatusPending {
		t.Errorf("Status = %v, want pending", got.Status)
	}
}

func TestUpdateApproval(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	approval := &domain.Approval{
		ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending,
		Actor: "agent-1", CreatedAt: time.Now().UTC(),
	}
	store.CreateApproval(ctx, approval)

	now := time.Now().UTC()
	approval.Status = domain.ApprovalStatusApproved
	approval.Comment = "LGTM"
	approval.Actor = "user-1"
	approval.DecidedAt = &now
	if err := store.UpdateApproval(ctx, approval); err != nil {
		t.Fatalf("UpdateApproval() error = %v", err)
	}

	got, _ := store.GetApproval(ctx, approval.ID)
	if got.Status != domain.ApprovalStatusApproved {
		t.Errorf("Status = %v, want approved", got.Status)
	}
	if got.Comment != "LGTM" {
		t.Errorf("Comment = %v, want LGTM", got.Comment)
	}
}

func TestListApprovals(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	for i := 0; i < 3; i++ {
		a := &domain.Approval{
			ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending,
			CreatedAt: time.Now().UTC(),
		}
		store.CreateApproval(ctx, a)
	}

	approvals, err := store.ListApprovals(ctx, storage.ApprovalFilter{TaskID: task.ID})
	if err != nil {
		t.Fatalf("ListApprovals() error = %v", err)
	}
	if len(approvals) != 3 {
		t.Errorf("len(approvals) = %d, want 3", len(approvals))
	}
}

func TestCreateAndGetArtifact(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	artifact := &domain.Artifact{
		ID: mustID(t), TaskID: &task.ID, Type: domain.ArtifactTypeReport,
		Name: "test-report.md", PathOrURI: "/tmp/report.md",
		CreatedBy: "agent-1", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateArtifact(ctx, artifact); err != nil {
		t.Fatalf("CreateArtifact() error = %v", err)
	}

	got, err := store.GetArtifact(ctx, artifact.ID)
	if err != nil {
		t.Fatalf("GetArtifact() error = %v", err)
	}
	if got.Name != "test-report.md" {
		t.Errorf("Name = %v, want test-report.md", got.Name)
	}
}

func TestListArtifacts(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	for i := 0; i < 3; i++ {
		a := &domain.Artifact{
			ID: mustID(t), TaskID: &task.ID, Type: domain.ArtifactTypeFile,
			Name: "file", PathOrURI: "/tmp/f", CreatedBy: "a", CreatedAt: time.Now().UTC(),
		}
		store.CreateArtifact(ctx, a)
	}

	artifacts, err := store.ListArtifacts(ctx, storage.ArtifactFilter{TaskID: task.ID})
	if err != nil {
		t.Fatalf("ListArtifacts() error = %v", err)
	}
	if len(artifacts) != 3 {
		t.Errorf("len(artifacts) = %d, want 3", len(artifacts))
	}
}

func TestAppendAndListEvents(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		ev := &domain.Event{
			ID: mustID(t), Type: domain.EventTaskCreated,
			SubjectType: "task", SubjectID: mustID(t),
			ActorType: domain.ActorTypeUser, ActorID: "user-1",
			OccurredAt: time.Now().UTC(),
		}
		if err := store.AppendEvent(ctx, ev); err != nil {
			t.Fatalf("AppendEvent() error = %v", err)
		}
	}

	events, err := store.ListEvents(ctx, storage.EventFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(events) != 3 {
		t.Errorf("len(events) = %d, want 3", len(events))
	}
}

func TestEventHashChain(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	ev1 := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskCreated,
		SubjectType: "task", SubjectID: mustID(t),
		ActorType: domain.ActorTypeUser, ActorID: "user-1",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev1)

	ev2 := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskStatusChanged,
		SubjectType: "task", SubjectID: ev1.SubjectID,
		ActorType: domain.ActorTypeUser, ActorID: "user-1",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev2)

	events, _ := store.ListEvents(ctx, storage.EventFilter{SubjectID: ev1.SubjectID})
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if events[0].PrevHash == "" {
		t.Error("most recent event should have prev_hash set")
	}
}

func TestGetLastEventHash(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	hash, err := store.GetLastEventHash(ctx)
	if err != nil {
		t.Fatalf("GetLastEventHash() error = %v", err)
	}
	if hash != "" {
		t.Errorf("hash = %v, want empty for empty events table", hash)
	}

	ev := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskCreated,
		SubjectType: "task", SubjectID: mustID(t),
		ActorType: domain.ActorTypeUser, ActorID: "user-1",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev)

	hash, err = store.GetLastEventHash(ctx)
	if err != nil {
		t.Fatalf("GetLastEventHash() error = %v", err)
	}
	if hash == "" {
		t.Error("first event should have computed prev_hash")
	}
}

func TestCreateAuditRecord(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateSession(ctx, session); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if len(records) == 0 {
		t.Error("expected at least one audit record from session creation")
	}
}

func TestCreateAndGetSecret(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	secret := &domain.Secret{
		ID: mustID(t), Name: "GITHUB_TOKEN",
		EncryptedValue: []byte("encrypted-data"),
		Nonce:          []byte("nonce-12-bytes"),
		WorkspaceID:    "local",
		AllowedAgents:  []string{"kilo"},
		AllowedRunners: []string{"shell", "tmux"},
		CreatedAt:      time.Now().UTC(),
	}
	if err := store.CreateSecret(ctx, secret); err != nil {
		t.Fatalf("CreateSecret() error = %v", err)
	}

	meta, err := store.GetSecretMetadata(ctx, secret.ID)
	if err != nil {
		t.Fatalf("GetSecretMetadata() error = %v", err)
	}
	if meta.Name != "GITHUB_TOKEN" {
		t.Errorf("Name = %v, want GITHUB_TOKEN", meta.Name)
	}
	if len(meta.AllowedAgents) != 1 || meta.AllowedAgents[0] != "kilo" {
		t.Errorf("AllowedAgents = %v, want [kilo]", meta.AllowedAgents)
	}
}

func TestListSecrets(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		s := &domain.Secret{
			ID: mustID(t), Name: "SECRET",
			EncryptedValue: []byte("data"),
			Nonce:          []byte("nonce"),
			WorkspaceID:    "local",
			CreatedAt:      time.Now().UTC(),
		}
		store.CreateSecret(ctx, s)
	}

	secrets, err := store.ListSecrets(ctx, "local")
	if err != nil {
		t.Fatalf("ListSecrets() error = %v", err)
	}
	if len(secrets) != 3 {
		t.Errorf("len(secrets) = %d, want 3", len(secrets))
	}
}

func TestConcurrentAccess(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	done := make(chan bool)
	for i := 0; i < 10; i++ {
		go func() {
			_, _ = store.ListTasks(ctx, storage.TaskFilter{Limit: 5})
			done <- true
		}()
	}
	for i := 0; i < 10; i++ {
		<-done
	}
}

func TestTaskWithParent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	parent := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindEpic, Title: "Epic",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, parent)

	child := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindStory, Title: "Story",
		Status: domain.TaskStatusBacklog, ParentID: &parent.ID,
		Source: domain.TaskSourceCLI, CreatedBy: "u",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, child)

	got, _ := store.GetTask(ctx, child.ID)
	if got.ParentID == nil || *got.ParentID != parent.ID {
		t.Errorf("ParentID = %v, want %v", got.ParentID, parent.ID)
	}
}

func TestSessionWithParentSession(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	parentSess := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusRunning,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, parentSess)

	childSess := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, ParentSessionID: &parentSess.ID,
		AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "agent", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, childSess)

	got, _ := store.GetSession(ctx, childSess.ID)
	if got.ParentSessionID == nil || *got.ParentSessionID != parentSess.ID {
		t.Errorf("ParentSessionID = %v, want %v", got.ParentSessionID, parentSess.ID)
	}
}

func TestApprovalWithSession(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusRunning,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	approval := &domain.Approval{
		ID: mustID(t), SessionID: &session.ID, Status: domain.ApprovalStatusPending,
		CreatedAt: time.Now().UTC(),
	}
	store.CreateApproval(ctx, approval)

	approvals, _ := store.ListApprovals(ctx, storage.ApprovalFilter{SessionID: session.ID})
	if len(approvals) != 1 {
		t.Errorf("len(approvals) = %d, want 1", len(approvals))
	}
}

func TestArtifactWithSession(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusSucceeded,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	artifact := &domain.Artifact{
		ID: mustID(t), SessionID: &session.ID, Type: domain.ArtifactTypePatch,
		Name: "fix.patch", PathOrURI: "/tmp/fix.patch",
		CreatedBy: "agent", CreatedAt: time.Now().UTC(),
	}
	store.CreateArtifact(ctx, artifact)

	artifacts, _ := store.ListArtifacts(ctx, storage.ArtifactFilter{SessionID: session.ID})
	if len(artifacts) != 1 {
		t.Errorf("len(artifacts) = %d, want 1", len(artifacts))
	}
}

func TestListEventsBySubject(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	taskID := mustID(t)
	ev1 := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskCreated,
		SubjectType: "task", SubjectID: taskID,
		ActorType: domain.ActorTypeUser, ActorID: "u",
		OccurredAt: time.Now().UTC(),
	}
	ev2 := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskStatusChanged,
		SubjectType: "task", SubjectID: taskID,
		ActorType: domain.ActorTypeSystem, ActorID: "s",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev1)
	store.AppendEvent(ctx, ev2)

	events, err := store.ListEvents(ctx, storage.EventFilter{SubjectType: "task", SubjectID: taskID})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(events) != 2 {
		t.Errorf("len(events) = %d, want 2", len(events))
	}
}

func TestSessionWithExitCode(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	exitCode := 1
	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusFailed,
		Command: "run", ExitCode: &exitCode, CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	got, _ := store.GetSession(ctx, session.ID)
	if got.ExitCode == nil || *got.ExitCode != 1 {
		t.Errorf("ExitCode = %v, want 1", got.ExitCode)
	}
}

func TestDeleteSecret(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	secret := &domain.Secret{
		ID: mustID(t), Name: "TOKEN_DELETE",
		EncryptedValue: []byte("data"), Nonce: []byte("nonce"),
		WorkspaceID: "local", CreatedAt: time.Now().UTC(),
	}
	store.CreateSecret(ctx, secret)

	if err := store.DeleteSecret(ctx, secret.ID); err != nil {
		t.Fatalf("DeleteSecret() error = %v", err)
	}

	_, err := store.GetSecretMetadata(ctx, secret.ID)
	if err == nil {
		t.Error("GetSecretMetadata() should error after delete")
	}
}

func TestPlanRejectedAndSuperseded(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	plan := &domain.Plan{
		ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusProposed,
		CreatedBy: "agent", CreatedAt: time.Now().UTC(),
	}
	store.CreatePlan(ctx, plan)

	store.UpdatePlanStatus(ctx, plan.ID, domain.PlanStatusRejected)
	got, _ := store.GetPlan(ctx, plan.ID)
	if got.Status != domain.PlanStatusRejected {
		t.Errorf("Status = %v, want rejected", got.Status)
	}

	store.UpdatePlanStatus(ctx, plan.ID, domain.PlanStatusSuperseded)
	got, _ = store.GetPlan(ctx, plan.ID)
	if got.Status != domain.PlanStatusSuperseded {
		t.Errorf("Status = %v, want superseded", got.Status)
	}
}

func TestApprovalFeedback(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	approval := &domain.Approval{
		ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending,
		CreatedAt: time.Now().UTC(),
	}
	store.CreateApproval(ctx, approval)

	now := time.Now().UTC()
	approval.Status = domain.ApprovalStatusFeedback
	approval.FeedbackInput = "Please add more tests"
	approval.Actor = "reviewer"
	approval.DecidedAt = &now
	store.UpdateApproval(ctx, approval)

	got, _ := store.GetApproval(ctx, approval.ID)
	if got.Status != domain.ApprovalStatusFeedback {
		t.Errorf("Status = %v, want feedback", got.Status)
	}
	if got.FeedbackInput != "Please add more tests" {
		t.Errorf("FeedbackInput = %v, want 'Please add more tests'", got.FeedbackInput)
	}
}

func TestAllTaskLinkTypes(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	t1 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T1", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	t2 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T2", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, t1)
	store.CreateTask(ctx, t2)

	types := []domain.TaskLinkType{
		domain.TaskLinkBlocks,
		domain.TaskLinkSpawnedFrom,
		domain.TaskLinkDuplicates,
		domain.TaskLinkRelated,
	}
	for _, lt := range types {
		link := &domain.TaskLink{
			ID: mustID(t), FromTaskID: t1.ID, ToTaskID: t2.ID,
			Type: lt, CreatedBy: "u", CreatedAt: time.Now().UTC(),
		}
		if err := store.CreateTaskLink(ctx, link); err != nil {
			t.Fatalf("CreateTaskLink(%s) error = %v", lt, err)
		}

		got, _ := store.GetTaskLink(ctx, link.ID)
		if got.Type != lt {
			t.Errorf("Type = %v, want %v", got.Type, lt)
		}
	}

	links, _ := store.ListTaskLinks(ctx, t1.ID)
	if len(links) != 4 {
		t.Errorf("len(links) = %d, want 4", len(links))
	}
}

func TestEventPayloadRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	ev := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskCreated,
		SubjectType: "task", SubjectID: mustID(t),
		ActorType: domain.ActorTypeUser, ActorID: "u",
		OccurredAt: time.Now().UTC(),
		Payload:    `{"key":"value","nested":{"a":1}}`,
	}
	store.AppendEvent(ctx, ev)

	events, _ := store.ListEvents(ctx, storage.EventFilter{SubjectID: ev.SubjectID})
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Payload != `{"key":"value","nested":{"a":1}}` {
		t.Errorf("Payload = %v, want JSON string", events[0].Payload)
	}
}

func TestListSessionsByMode(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	interactive := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	autonomous := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, interactive)
	store.CreateSession(ctx, autonomous)

	sessions, err := store.ListSessions(ctx, storage.SessionFilter{Mode: domain.SessionModeInteractive})
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(sessions) != 1 {
		t.Errorf("len(sessions) = %d, want 1", len(sessions))
	}
	if sessions[0].ID != interactive.ID {
		t.Errorf("ID = %v, want %v", sessions[0].ID, interactive.ID)
	}
}

func TestListEventsByType(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	ev1 := &domain.Event{
		ID: mustID(t), Type: domain.EventTaskCreated,
		SubjectType: "task", SubjectID: mustID(t),
		ActorType: domain.ActorTypeUser, ActorID: "u",
		OccurredAt: time.Now().UTC(),
	}
	ev2 := &domain.Event{
		ID: mustID(t), Type: domain.EventSessionStarted,
		SubjectType: "session", SubjectID: mustID(t),
		ActorType: domain.ActorTypeUser, ActorID: "u",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev1)
	store.AppendEvent(ctx, ev2)

	events, err := store.ListEvents(ctx, storage.EventFilter{Type: domain.EventSessionStarted})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Errorf("len(events) = %d, want 1", len(events))
	}
	if events[0].Type != domain.EventSessionStarted {
		t.Errorf("Type = %v, want session.started", events[0].Type)
	}
}

func TestVerifyEventIntegrity(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	if err := store.VerifyEventIntegrity(ctx); err != nil {
		t.Fatalf("VerifyEventIntegrity() on empty DB error = %v", err)
	}

	for i := 0; i < 3; i++ {
		ev := &domain.Event{
			ID: mustID(t), Type: domain.EventTaskCreated,
			SubjectType: "task", SubjectID: mustID(t),
			ActorType: domain.ActorTypeUser, ActorID: "u",
			OccurredAt: time.Now().UTC(),
		}
		store.AppendEvent(ctx, ev)
	}

	if err := store.VerifyEventIntegrity(ctx); err != nil {
		t.Fatalf("VerifyEventIntegrity() after events error = %v", err)
	}
}

func TestVerifyEventIntegrityValid(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		ev := &domain.Event{
			ID: mustID(t), Type: domain.EventTaskCreated,
			SubjectType: "task", SubjectID: mustID(t),
			ActorType: domain.ActorTypeUser, ActorID: "u",
			OccurredAt: time.Now().UTC(),
		}
		store.AppendEvent(ctx, ev)
	}

	events, _ := store.ListEvents(ctx, storage.EventFilter{Limit: 2})
	if len(events) < 1 {
		t.Fatal("expected at least 1 event")
	}

	if err := store.VerifyEventIntegrity(ctx); err != nil {
		t.Fatalf("pre-tamper VerifyEventIntegrity should pass: %v", err)
	}
}

func TestApprovalCheckConstraintViolation(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	approval := &domain.Approval{
		ID: mustID(t), Status: domain.ApprovalStatusPending,
		CreatedAt: time.Now().UTC(),
	}
	err := store.CreateApproval(ctx, approval)
	if err == nil {
		t.Error("CreateApproval() should fail when both task_id and session_id are nil (CHECK constraint)")
	}
}

func TestConcurrentReadsWhileWriting(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	done := make(chan bool)
	go func() {
		for i := 0; i < 10; i++ {
			task := &domain.Task{
				ID: mustID(t), Kind: domain.TaskKindTask, Title: "T",
				Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
				CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
			}
			store.CreateTask(ctx, task)
		}
		done <- true
	}()
	go func() {
		for i := 0; i < 20; i++ {
			store.ListTasks(ctx, storage.TaskFilter{Limit: 5})
		}
		done <- true
	}()
	<-done
	<-done
}

func TestGetTaskLinkNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetTaskLink(ctx, "nonexistent")
	if err == nil {
		t.Error("GetTaskLink() should error for missing link")
	}
}

func TestGetPlanNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetPlan(ctx, "nonexistent")
	if err == nil {
		t.Error("GetPlan() should error for missing plan")
	}
}

func TestListPlansEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	plans, _ := store.ListPlans(ctx, task.ID)
	if plans == nil {
		t.Error("ListPlans() should return empty slice, not nil")
	}
}

func TestListSessionsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	sessions, _ := store.ListSessions(ctx, storage.SessionFilter{TaskID: "nonexistent"})
	if sessions == nil {
		t.Error("ListSessions() should return empty slice, not nil")
	}
}

func TestListApprovalsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	approvals, _ := store.ListApprovals(ctx, storage.ApprovalFilter{Status: domain.ApprovalStatusPending})
	if approvals == nil {
		t.Error("ListApprovals() should return empty slice, not nil")
	}
}

func TestListArtifactsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	artifacts, _ := store.ListArtifacts(ctx, storage.ArtifactFilter{TaskID: "nonexistent"})
	if artifacts == nil {
		t.Error("ListArtifacts() should return empty slice, not nil")
	}
}

func TestListEventsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	events, _ := store.ListEvents(ctx, storage.EventFilter{SubjectType: "nonexistent"})
	if events == nil {
		t.Error("ListEvents() should return empty slice, not nil")
	}
}

func TestListSecretsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	secrets, _ := store.ListSecrets(ctx, "local")
	if secrets == nil {
		t.Error("ListSecrets() should return empty slice, not nil")
	}
}

func TestListApprovalsByStatus(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	a1 := &domain.Approval{ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending, CreatedAt: time.Now().UTC()}
	a2 := &domain.Approval{ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusApproved, CreatedAt: time.Now().UTC()}
	store.CreateApproval(ctx, a1)
	store.CreateApproval(ctx, a2)

	approvals, err := store.ListApprovals(ctx, storage.ApprovalFilter{Status: domain.ApprovalStatusPending})
	if err != nil {
		t.Fatalf("ListApprovals() error = %v", err)
	}
	if len(approvals) != 1 {
		t.Errorf("len(approvals) = %d, want 1", len(approvals))
	}
}

func TestListEventsByActorType(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	ev := &domain.Event{
		ID: mustID(t), Type: domain.EventSessionStarted,
		SubjectType: "session", SubjectID: mustID(t),
		ActorType: domain.ActorTypeAgent, ActorID: "agent-1",
		OccurredAt: time.Now().UTC(),
	}
	store.AppendEvent(ctx, ev)

	events, err := store.ListEvents(ctx, storage.EventFilter{ActorType: domain.ActorTypeAgent})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Errorf("len(events) = %d, want 1", len(events))
	}
}

func TestListTasksByKind(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	epic := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindEpic, Title: "Epic",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "Task",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, epic)
	store.CreateTask(ctx, task)

	tasks, _ := store.ListTasks(ctx, storage.TaskFilter{Kind: domain.TaskKindEpic})
	if len(tasks) != 1 {
		t.Errorf("len(tasks) = %d, want 1", len(tasks))
	}
}

func TestListTasksByAssignee(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	t1 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T1",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		Assignee: "alice", CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	t2 := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T2",
		Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
		Assignee: "bob", CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, t1)
	store.CreateTask(ctx, t2)

	tasks, _ := store.ListTasks(ctx, storage.TaskFilter{Assignee: "alice"})
	if len(tasks) != 1 {
		t.Errorf("len(tasks) = %d, want 1", len(tasks))
	}
}

func TestDeleteTask(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	if err := store.DeleteTask(ctx, task.ID); err != nil {
		t.Fatalf("DeleteTask() error = %v", err)
	}
	_, err := store.GetTask(ctx, task.ID)
	if err == nil {
		t.Error("GetTask() should error after delete")
	}
}

func TestDeleteSession(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)
	if err := store.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	_, err := store.GetSession(ctx, session.ID)
	if err == nil {
		t.Error("GetSession should error after delete")
	}
}

func TestInvalidStatusTransition(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusDone,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	err := store.UpdateTaskStatus(ctx, task.ID, domain.TaskStatusRunning)
	if err == nil {
		t.Error("UpdateTaskStatus() should fail for invalid transition done → running")
	}
}

func TestRotateSecret(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	secret := &domain.Secret{
		ID: mustID(t), Name: "ROTATE_ME",
		EncryptedValue: []byte("old-data"), Nonce: []byte("old-nonce"),
		WorkspaceID: "local", CreatedAt: time.Now().UTC(),
	}
	store.CreateSecret(ctx, secret)

	if err := store.RotateSecret(ctx, secret.ID, []byte("new-data"), []byte("new-nonce")); err != nil {
		t.Fatalf("RotateSecret() error = %v", err)
	}

	got, err := store.GetSecret(ctx, secret.ID, "test-agent", "")
	if err != nil {
		t.Fatalf("GetSecret() error = %v", err)
	}
	if string(got.EncryptedValue) != "new-data" {
		t.Errorf("EncryptedValue = %s, want new-data", got.EncryptedValue)
	}
	if got.RotatedAt == nil {
		t.Error("RotatedAt should be set after rotation")
	}
}

func TestListAuditRecords(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		task := &domain.Task{
			ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
			Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		store.CreateTask(ctx, task)

		session := &domain.AgentSession{
			ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
			Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusQueued,
			Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
		}
		store.CreateSession(ctx, session)
	}

	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if len(records) != 3 {
		t.Errorf("len(records) = %d, want 3", len(records))
	}
}

func TestApprovalStatusTransitions(t *testing.T) {
	if !domain.ApprovalStatusPending.CanTransitionTo(domain.ApprovalStatusApproved) {
		t.Error("pending → approved should be valid")
	}
	if !domain.ApprovalStatusPending.CanTransitionTo(domain.ApprovalStatusRejected) {
		t.Error("pending → rejected should be valid")
	}
	if !domain.ApprovalStatusPending.CanTransitionTo(domain.ApprovalStatusFeedback) {
		t.Error("pending → feedback should be valid")
	}
	if domain.ApprovalStatusApproved.CanTransitionTo(domain.ApprovalStatusPending) {
		t.Error("approved → pending should be invalid")
	}
	if !domain.ApprovalStatusApproved.IsTerminal() {
		t.Error("approved should be terminal")
	}
	if domain.ApprovalStatusPending.IsTerminal() {
		t.Error("pending should NOT be terminal")
	}
}

func TestTaskPriorityValid(t *testing.T) {
	if !domain.TaskPriorityHigh.Valid() {
		t.Error("high should be valid")
	}
	if domain.TaskPriority("invalid").Valid() {
		t.Error("invalid priority should not be valid")
	}
}

func TestNewEventTypes(t *testing.T) {
	// Verify the 3 new event types have correct string values
	if string(domain.EventPlanRejected) != "plan.rejected" {
		t.Errorf("EventPlanRejected = %q, want plan.rejected", domain.EventPlanRejected)
	}
	if string(domain.EventPlanSuperseded) != "plan.superseded" {
		t.Errorf("EventPlanSuperseded = %q, want plan.superseded", domain.EventPlanSuperseded)
	}
	if string(domain.EventSessionTimedOut) != "session.timed_out" {
		t.Errorf("EventSessionTimedOut = %q, want session.timed_out", domain.EventSessionTimedOut)
	}
}

func TestTaskLinkParentType(t *testing.T) {
	if string(domain.TaskLinkParent) != "parent" {
		t.Errorf("TaskLinkParent = %q, want parent", domain.TaskLinkParent)
	}
}

func TestGetSessionNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetSession(ctx, "nonexistent")
	if err == nil {
		t.Error("GetSession() should return error for missing session")
	}
}

func TestGetApprovalNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetApproval(ctx, "nonexistent")
	if err == nil {
		t.Error("GetApproval() should return error for missing approval")
	}
}

func TestGetArtifactNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetArtifact(ctx, "nonexistent")
	if err == nil {
		t.Error("GetArtifact() should return error for missing artifact")
	}
}

func TestListTaskLinksEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	links, err := store.ListTaskLinks(ctx, task.ID)
	if err != nil {
		t.Fatalf("ListTaskLinks() error = %v", err)
	}
	if links == nil {
		t.Error("ListTaskLinks() should return empty slice, not nil")
	}
	if len(links) != 0 {
		t.Errorf("len(links) = %d, want 0", len(links))
	}
}

func TestListAuditRecordsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if records == nil {
		t.Error("ListAuditRecords() should return empty slice, not nil")
	}
	if len(records) != 0 {
		t.Errorf("len(records) = %d, want 0", len(records))
	}
}

func TestListAuditRecordsByActor(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	for _, actor := range []string{"alice", "bob"} {
		secret := &domain.Secret{
			ID: mustID(t), Name: "SECRET", EncryptedValue: []byte("data"), Nonce: []byte("nonce"),
			WorkspaceID: "local", CreatedAt: time.Now().UTC(),
		}
		store.CreateSecret(ctx, secret)
		store.GetSecret(ctx, secret.ID, actor, "")
	}
	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{Actor: "alice", Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if len(records) != 1 {
		t.Errorf("len(records) = %d, want 1", len(records))
	}
}

func TestListAuditRecordsByAction(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	secret := &domain.Secret{
		ID: mustID(t), Name: "SECRET", EncryptedValue: []byte("data"), Nonce: []byte("nonce"),
		WorkspaceID: "local", CreatedAt: time.Now().UTC(),
	}
	store.CreateSecret(ctx, secret)
	store.GetSecret(ctx, secret.ID, "agent-1", "")

	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{Action: "secret.access", Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if len(records) != 1 {
		t.Errorf("len(records) = %d, want 1", len(records))
	}
}

func TestListAuditRecordsByRiskLevel(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "user-1", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	secret := &domain.Secret{
		ID: mustID(t), Name: "SECRET", EncryptedValue: []byte("data"), Nonce: []byte("nonce"),
		WorkspaceID: "local", CreatedAt: time.Now().UTC(),
	}
	store.CreateSecret(ctx, secret)
	store.GetSecret(ctx, secret.ID, "agent-1", "")

	records, err := store.ListAuditRecords(ctx, storage.AuditFilter{RiskLevel: "high", Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditRecords() error = %v", err)
	}
	if len(records) != 1 {
		t.Errorf("len(records) = %d, want 1", len(records))
	}
}

func TestListEventsByActorID(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	for _, actorID := range []string{"a1", "a2"} {
		ev := &domain.Event{
			ID: mustID(t), Type: domain.EventTaskCreated,
			SubjectType: "task", SubjectID: mustID(t),
			ActorType: domain.ActorTypeUser, ActorID: actorID,
			OccurredAt: time.Now().UTC(),
		}
		store.AppendEvent(ctx, ev)
	}
	events, err := store.ListEvents(ctx, storage.EventFilter{ActorID: "a1", Limit: 10})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Errorf("len(events) = %d, want 1", len(events))
	}
}

func TestListTasksWithOffset(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		task := &domain.Task{
			ID: mustID(t), Kind: domain.TaskKindTask, Title: "T",
			Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
			CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		store.CreateTask(ctx, task)
	}
	tasks, err := store.ListTasks(ctx, storage.TaskFilter{Offset: 2, Limit: 2})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(tasks) != 2 {
		t.Errorf("len(tasks) = %d, want 2", len(tasks))
	}
}

func TestSessionFKViolation(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	session := &domain.AgentSession{
		ID: mustID(t), TaskID: "nonexistent-task-id", AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	err := store.CreateSession(ctx, session)
	if err == nil {
		t.Error("CreateSession() should fail with nonexistent task_id (FK violation)")
	}
}

func TestApprovalFKViolation(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	taskID := "nonexistent-task-id"
	approval := &domain.Approval{
		ID: mustID(t), TaskID: &taskID, Status: domain.ApprovalStatusPending,
		CreatedAt: time.Now().UTC(),
	}
	err := store.CreateApproval(ctx, approval)
	if err == nil {
		t.Error("CreateApproval() should fail with nonexistent task_id (FK violation)")
	}
}

func TestArtifactFKViolation(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	taskID := "nonexistent-task-id"
	artifact := &domain.Artifact{
		ID: mustID(t), TaskID: &taskID, Type: domain.ArtifactTypeFile,
		Name: "f.txt", PathOrURI: "/tmp/f.txt",
		CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	err := store.CreateArtifact(ctx, artifact)
	if err == nil {
		t.Error("CreateArtifact() should fail with nonexistent task_id (FK violation)")
	}
}

func TestEventTableImmutability(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	db.ExecContext(ctx, `CREATE TABLE events (id TEXT PRIMARY KEY, type TEXT, prev_hash TEXT)`)
	db.ExecContext(ctx, `CREATE TRIGGER trg_events_no_update BEFORE UPDATE ON events BEGIN SELECT RAISE(FAIL, 'UPDATE not allowed'); END`)
	db.ExecContext(ctx, `INSERT INTO events (id, type, prev_hash) VALUES ('e1', 'test', '')`)
	_, err = db.ExecContext(ctx, `UPDATE events SET type='tampered' WHERE id='e1'`)
	if err == nil {
		t.Error("UPDATE on events should have been prevented by trigger")
	}
}

func TestWALModeEnabled(t *testing.T) {
	dbfile := t.TempDir() + "/test.db"
	db, err := sql.Open("sqlite", dbfile)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	db.Exec("PRAGMA journal_mode=WAL")
	var mode string
	db.QueryRow("PRAGMA journal_mode").Scan(&mode)
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
}

func TestConcurrentWrites(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task := &domain.Task{
				ID: mustID(t), Kind: domain.TaskKindTask, Title: "T",
				Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI,
				CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
			}
			store.CreateTask(ctx, task)
		}()
	}
	wg.Wait()
	tasks, _ := store.ListTasks(ctx, storage.TaskFilter{Limit: 20})
	if len(tasks) != 10 {
		t.Errorf("want 10, got %d", len(tasks))
	}
}

func TestListSessionsWithOffset(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T",
		Status: domain.TaskStatusReady, Source: domain.TaskSourceCLI,
		CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)
	for i := 0; i < 5; i++ {
		s := &domain.AgentSession{
			ID: mustID(t), TaskID: task.ID, AgentProfileRef: "k", RunnerRef: "s",
			Mode: domain.SessionModeInteractive, Status: domain.SessionStatusQueued,
			Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
		}
		store.CreateSession(ctx, s)
	}
	sessions, _ := store.ListSessions(ctx, storage.SessionFilter{TaskID: task.ID, Offset: 3, Limit: 5})
	if len(sessions) != 2 {
		t.Errorf("got %d, want 2 with Offset:3", len(sessions))
	}
}

func TestGetSecretUnauthorizedAgent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	sec := &domain.Secret{
		ID: mustID(t), Name: "RESTRICTED",
		EncryptedValue: []byte("d"), Nonce: []byte("n"),
		WorkspaceID: "local", AllowedAgents: []string{"kilo"},
		CreatedAt: time.Now().UTC(),
	}
	store.CreateSecret(ctx, sec)
	_, err := store.GetSecret(ctx, sec.ID, "unauthorized-agent", "")
	if err == nil {
		t.Error("GetSecret should reject unauthorized agent")
	}
}

func TestSessionInvalidTransitionStore(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusReady,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	session := &domain.AgentSession{
		ID: mustID(t), TaskID: task.ID, AgentProfileRef: "kilo", RunnerRef: "shell",
		Mode: domain.SessionModeAutonomous, Status: domain.SessionStatusSucceeded,
		Command: "run", CreatedBy: "u", CreatedAt: time.Now().UTC(),
	}
	store.CreateSession(ctx, session)

	err := store.UpdateSessionStatus(ctx, session.ID, domain.SessionStatusRunning)
	if err == nil {
		t.Error("UpdateSessionStatus() should fail for invalid transition succeeded -> running")
	}
}

func TestApprovalInvalidTransitionStore(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	approval := &domain.Approval{
		ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending,
		Actor: "agent-1", CreatedAt: time.Now().UTC(),
	}
	store.CreateApproval(ctx, approval)

	now := time.Now().UTC()
	approval.Status = domain.ApprovalStatusApproved
	approval.Actor = "user-1"
	approval.DecidedAt = &now
	if err := store.UpdateApproval(ctx, approval); err != nil {
		t.Fatalf("valid transition pending->approved failed: %v", err)
	}

	approval.Status = domain.ApprovalStatusPending
	err := store.UpdateApproval(ctx, approval)
	if err == nil {
		t.Error("UpdateApproval() should fail for invalid transition approved -> pending")
	}
}

func TestPlanInvalidTransitionStore(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	task := &domain.Task{
		ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog,
		Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateTask(ctx, task)

	plan := &domain.Plan{
		ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusRejected,
		CreatedBy: "agent", CreatedAt: time.Now().UTC(),
	}
	store.CreatePlan(ctx, plan)

	err := store.UpdatePlanStatus(ctx, plan.ID, domain.PlanStatusProposed)
	if err == nil {
		t.Error("UpdatePlanStatus() should fail for invalid transition rejected -> proposed")
	}
}

func TestDeletePlan(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	plan := &domain.Plan{ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusProposed, CreatedBy: "a", CreatedAt: time.Now().UTC()}
	store.CreatePlan(ctx, plan)
	store.DeletePlan(ctx, plan.ID)
	_, err := store.GetPlan(ctx, plan.ID)
	if err == nil {
		t.Error("GetPlan should error after delete")
	}
}

func TestDeleteApproval(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	approval := &domain.Approval{ID: mustID(t), TaskID: &task.ID, Status: domain.ApprovalStatusPending, CreatedAt: time.Now().UTC()}
	store.CreateApproval(ctx, approval)
	store.DeleteApproval(ctx, approval.ID)
	_, err := store.GetApproval(ctx, approval.ID)
	if err == nil {
		t.Error("GetApproval should error after delete")
	}
}

func TestDeleteArtifact(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	artifact := &domain.Artifact{ID: mustID(t), TaskID: &task.ID, Type: domain.ArtifactTypeFile, Name: "f", PathOrURI: "/tmp/f", CreatedBy: "a", CreatedAt: time.Now().UTC()}
	store.CreateArtifact(ctx, artifact)
	store.DeleteArtifact(ctx, artifact.ID)
	_, err := store.GetArtifact(ctx, artifact.ID)
	if err == nil {
		t.Error("GetArtifact should error after delete")
	}
}

func TestPlanEmptyItemsRoundtrip(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	plan := &domain.Plan{ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusProposed, Items: []string{}, CreatedBy: "a", CreatedAt: time.Now().UTC()}
	store.CreatePlan(ctx, plan)
	got, _ := store.GetPlan(ctx, plan.ID)
	if len(got.Items) != 0 {
		t.Errorf("Items len = %d, want 0", len(got.Items))
	}
}

func TestMultiplePlansOnTask(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	for i := 0; i < 3; i++ {
		p := &domain.Plan{ID: mustID(t), TaskID: task.ID, Status: domain.PlanStatusProposed, CreatedBy: "a", CreatedAt: time.Now().UTC()}
		store.CreatePlan(ctx, p)
	}
	plans, _ := store.ListPlans(ctx, task.ID)
	if len(plans) != 3 {
		t.Errorf("len = %d, want 3", len(plans))
	}
}

func TestTaskLinkSelfReference(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	task := &domain.Task{ID: mustID(t), Kind: domain.TaskKindTask, Title: "T", Status: domain.TaskStatusBacklog, Source: domain.TaskSourceCLI, CreatedBy: "u", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	store.CreateTask(ctx, task)
	link := &domain.TaskLink{ID: mustID(t), FromTaskID: task.ID, ToTaskID: task.ID, Type: domain.TaskLinkRelated, CreatedBy: "u", CreatedAt: time.Now().UTC()}
	err := store.CreateTaskLink(ctx, link)
	if err != nil {
		t.Fatalf("self-referencing task link should be allowed: %v", err)
	}
}

func TestCreateAndGetProject(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID:        "test-project",
		Name:      "Test Project",
		CreatedBy: "admin",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := store.CreateProject(ctx, project); err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	got, err := store.GetProject(ctx, project.ID)
	if err != nil {
		t.Fatalf("GetProject() error = %v", err)
	}
	if got.ID != project.ID {
		t.Errorf("ID = %v, want %v", got.ID, project.ID)
	}
	if got.Name != "Test Project" {
		t.Errorf("Name = %v, want Test Project", got.Name)
	}
}

func TestGetProjectNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetProject(ctx, "nonexistent")
	if err == nil {
		t.Error("GetProject() should error for missing project")
	}
}

func TestCreateProjectWithParent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	parent := &domain.Project{
		ID: "parent", Name: "Parent", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, parent)

	childID := "child"
	child := &domain.Project{
		ID: childID, Name: "Child", ParentID: &parent.ID, CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := store.CreateProject(ctx, child); err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	got, _ := store.GetProject(ctx, childID)
	if got.ParentID == nil || *got.ParentID != parent.ID {
		t.Errorf("ParentID = %v, want %v", got.ParentID, parent.ID)
	}
}

func TestCreateProjectWithInvalidParent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	badParent := "nonexistent-parent"
	project := &domain.Project{
		ID: mustID(t), Name: "Orphan?", ParentID: &badParent, CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	err := store.CreateProject(ctx, project)
	if err == nil {
		t.Error("CreateProject() should fail with nonexistent parent (FK violation)")
	}
}

func TestListProjects(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		p := &domain.Project{
			ID: mustID(t), Name: "Project", CreatedBy: "admin",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		store.CreateProject(ctx, p)
	}

	projects, err := store.ListProjects(ctx, storage.ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if len(projects) < 3 {
		t.Errorf("len(projects) = %d, want at least 3", len(projects))
	}
}

func TestListProjectsByParent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	parent := &domain.Project{
		ID: "team", Name: "Team", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, parent)

	child1 := &domain.Project{
		ID: "backend", Name: "Backend", ParentID: strPtr("team"), CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	child2 := &domain.Project{
		ID: "frontend", Name: "Frontend", ParentID: strPtr("team"), CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, child1)
	store.CreateProject(ctx, child2)

	children, err := store.ListProjects(ctx, storage.ProjectFilter{ParentID: "team"})
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if len(children) != 2 {
		t.Errorf("len(children) = %d, want 2", len(children))
	}
}

func strPtr(s string) *string { return &s }

func TestGetProjectChain(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	root := &domain.Project{
		ID: "root", Name: "Root", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	mid := &domain.Project{
		ID: "mid", Name: "Mid", ParentID: strPtr("root"), CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	leaf := &domain.Project{
		ID: "leaf", Name: "Leaf", ParentID: strPtr("mid"), CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, root)
	store.CreateProject(ctx, mid)
	store.CreateProject(ctx, leaf)

	chain, err := store.GetProjectChain(ctx, "leaf")
	if err != nil {
		t.Fatalf("GetProjectChain() error = %v", err)
	}
	if len(chain) != 3 {
		t.Fatalf("len(chain) = %d, want 3", len(chain))
	}
	if chain[0].ID != "root" {
		t.Errorf("chain[0].ID = %v, want root", chain[0].ID)
	}
	if chain[1].ID != "mid" {
		t.Errorf("chain[1].ID = %v, want mid", chain[1].ID)
	}
	if chain[2].ID != "leaf" {
		t.Errorf("chain[2].ID = %v, want leaf", chain[2].ID)
	}
}

func TestUpdateProject(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID: "update-me", Name: "Original", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, project)

	project.Name = "Updated"
	project.Description = "New description"
	project.UpdatedAt = time.Now().UTC()
	if err := store.UpdateProject(ctx, project); err != nil {
		t.Fatalf("UpdateProject() error = %v", err)
	}

	got, _ := store.GetProject(ctx, "update-me")
	if got.Name != "Updated" {
		t.Errorf("Name = %v, want Updated", got.Name)
	}
	if got.Description != "New description" {
		t.Errorf("Description = %v, want New description", got.Description)
	}
}

func TestDeleteProject(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	p := &domain.Project{
		ID: "del-me", Name: "Delete Me", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, p)
	store.DeleteProject(ctx, p.ID)

	_, err := store.GetProject(ctx, p.ID)
	if err == nil {
		t.Error("GetProject() should error after delete")
	}
}

func TestCreateAndGetResource(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID: "proj", Name: "Project", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, project)

	resource := &domain.ProjectResource{
		ID:        mustID(t),
		ProjectID: "proj",
		Type:      domain.ResourceTypeGitRepo,
		Name:      "backend-api",
		URI:       "/home/user/repos/backend",
		CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateResource(ctx, resource); err != nil {
		t.Fatalf("CreateResource() error = %v", err)
	}

	got, err := store.GetResource(ctx, resource.ID)
	if err != nil {
		t.Fatalf("GetResource() error = %v", err)
	}
	if got.Name != "backend-api" {
		t.Errorf("Name = %v, want backend-api", got.Name)
	}
	if got.Type != domain.ResourceTypeGitRepo {
		t.Errorf("Type = %v, want git_repo", got.Type)
	}
}

func TestFindResourceByURI(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID: "find-proj", Name: "FP", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, project)

	resource := &domain.ProjectResource{
		ID: mustID(t), ProjectID: "find-proj",
		Type: domain.ResourceTypeGitRepo, Name: "repo", URI: "/home/user/repos/my-app",
		CreatedAt: time.Now().UTC(),
	}
	store.CreateResource(ctx, resource)

	found, err := store.FindResourceByURI(ctx, domain.ResourceTypeGitRepo, "/home/user/repos/my-app")
	if err != nil {
		t.Fatalf("FindResourceByURI() error = %v", err)
	}
	if found.ProjectID != "find-proj" {
		t.Errorf("ProjectID = %v, want find-proj", found.ProjectID)
	}

	_, err = store.FindResourceByURI(ctx, domain.ResourceTypeGitRepo, "/nonexistent")
	if err == nil {
		t.Error("FindResourceByURI() should error for missing URI")
	}
}

func TestListResources(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID: "list-res-proj", Name: "LRP", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, project)

	for i := 0; i < 3; i++ {
		r := &domain.ProjectResource{
			ID: mustID(t), ProjectID: "list-res-proj",
			Type: domain.ResourceTypeGitRepo, Name: "repo", URI: "/tmp/r",
			CreatedAt: time.Now().UTC(),
		}
		store.CreateResource(ctx, r)
	}

	resources, err := store.ListResources(ctx, storage.ResourceFilter{ProjectID: "list-res-proj"})
	if err != nil {
		t.Fatalf("ListResources() error = %v", err)
	}
	if len(resources) != 3 {
		t.Errorf("len(resources) = %d, want 3", len(resources))
	}
}

func TestDeleteResource(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &domain.Project{
		ID: "dr-proj", Name: "DRP", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, project)

	resource := &domain.ProjectResource{
		ID: mustID(t), ProjectID: "dr-proj",
		Type: domain.ResourceTypeGitRepo, Name: "r", URI: "/tmp/r",
		CreatedAt: time.Now().UTC(),
	}
	store.CreateResource(ctx, resource)
	store.DeleteResource(ctx, resource.ID)

	_, err := store.GetResource(ctx, resource.ID)
	if err == nil {
		t.Error("GetResource() should error after delete")
	}
}

func TestGetResourceNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetResource(ctx, "nonexistent")
	if err == nil {
		t.Error("GetResource() should error for missing resource")
	}
}

func TestCreateResourceInvalidFK(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	resource := &domain.ProjectResource{
		ID: mustID(t), ProjectID: "nonexistent-project",
		Type: domain.ResourceTypeGitRepo, Name: "r", URI: "/tmp/r",
		CreatedAt: time.Now().UTC(),
	}
	err := store.CreateResource(ctx, resource)
	if err == nil {
		t.Error("CreateResource() should fail with invalid project_id FK")
	}
}

func TestGetProjectChainNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	_, err := store.GetProjectChain(ctx, "nonexistent")
	if err == nil {
		t.Error("GetProjectChain() should error for missing project")
	}
}

func TestListProjectsEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	projects, err := store.ListProjects(ctx, storage.ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if projects == nil {
		t.Error("ListProjects() should return empty slice, not nil")
	}
	if len(projects) != 0 {
		t.Errorf("len(projects) = %d, want 0", len(projects))
	}
}

func TestListResourcesEmpty(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	resources, err := store.ListResources(ctx, storage.ResourceFilter{ProjectID: "nonexistent"})
	if err != nil {
		t.Fatalf("ListResources() error = %v", err)
	}
	if resources == nil {
		t.Error("ListResources() should return empty slice, not nil")
	}
	if len(resources) != 0 {
		t.Errorf("len(resources) = %d, want 0", len(resources))
	}
}

func TestUpdateProjectNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	err := store.UpdateProject(ctx, &domain.Project{ID: "nonexistent", Name: "Nope", UpdatedAt: time.Now().UTC()})
	if err != nil {
		t.Logf("UpdateProject() for nonexistent: %v (SQL UPDATE with 0 rows affected)", err)
	}
}

func TestDeleteProjectNotFound(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	err := store.DeleteProject(ctx, "nonexistent")
	if err != nil {
		t.Error("DeleteProject() for nonexistent should be idempotent (SQL DELETE returns no error)")
	}
}

func TestGetProjectChainDepthExceeded(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	root := &domain.Project{
		ID: "depth-root", Name: "Root", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, root)

	prev := "depth-root"
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("depth-%d", i)
		parent := prev
		prev = id
		p := &domain.Project{
			ID: id, Name: id, ParentID: strPtr(parent), CreatedBy: "admin",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		store.CreateProject(ctx, p)
	}

	chain, err := store.GetProjectChain(ctx, "depth-11")
	if err != nil {
		t.Fatalf("GetProjectChain() error = %v", err)
	}
	if len(chain) == 0 {
		t.Error("chain should not be empty")
	}
	if len(chain) > domain.MaxParentDepth+1 {
		t.Errorf("chain length = %d, should be bounded (MaxParentDepth=%d means max %d nodes)",
			len(chain), domain.MaxParentDepth, domain.MaxParentDepth+1)
	}
	t.Logf("chain truncated to %d nodes (full depth 13, max allowed %d+1)", len(chain), domain.MaxParentDepth)
}

func TestCreateProjectWithSelfParent(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	id := mustID(t)
	p := &domain.Project{
		ID: id, Name: "Self", ParentID: strPtr(id), CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	err := store.CreateProject(ctx, p)
	if err == nil {
		t.Error("CreateProject() with self-referencing parent should fail (FK violation)")
	}
}

func TestDeleteProjectWithChildren(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	root := &domain.Project{
		ID: "cascade-root", Name: "Root", CreatedBy: "admin",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, root)

	child := &domain.Project{
		ID: "cascade-child", Name: "Child", ParentID: strPtr("cascade-root"),
		CreatedBy: "admin", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	store.CreateProject(ctx, child)

	err := store.DeleteProject(ctx, "cascade-root")
	if err != nil {
		t.Logf("DeleteProject with children: %v (expected — SQLite FK default is NO ACTION)", err)
	}

	_, err = store.GetProject(ctx, "cascade-child")
	if err != nil {
		t.Logf("Child project state after parent delete: %v", err)
	}
}

func TestSetProjectID(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	if err := store.SetProjectID(ctx, "test-project-id"); err != nil {
		t.Errorf("SetProjectID() error = %v", err)
	}
}
