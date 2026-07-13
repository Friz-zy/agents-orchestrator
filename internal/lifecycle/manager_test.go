package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
	transv2 "github.com/rzv/agents-orchestrator/internal/transition/v2"
)

type mockStore struct {
	createTask            func(context.Context, *domain.Task) error
	getTask               func(context.Context, string) (*domain.Task, error)
	listTasks             func(context.Context, storage.TaskFilter) ([]*domain.Task, error)
	updateTask            func(context.Context, *domain.Task) error
	updateTaskStatus      func(context.Context, string, domain.TaskStatus) error
	deleteTask            func(context.Context, string) error
	createTaskLink        func(context.Context, *domain.TaskLink) error
	getTaskLink           func(context.Context, string) (*domain.TaskLink, error)
	listTaskLinks         func(context.Context, string) ([]*domain.TaskLink, error)
	deleteTaskLink        func(context.Context, string) error
	createPlan            func(context.Context, *domain.Plan) error
	getPlan               func(context.Context, string) (*domain.Plan, error)
	listPlans             func(context.Context, string) ([]*domain.Plan, error)
	updatePlanStatus      func(context.Context, string, domain.PlanStatus) error
	deletePlan            func(context.Context, string) error
	createSession         func(context.Context, *domain.AgentSession) error
	getSession            func(context.Context, string) (*domain.AgentSession, error)
	listSessions          func(context.Context, storage.SessionFilter) ([]*domain.AgentSession, error)
	updateSession         func(context.Context, *domain.AgentSession) error
	updateSessionStatus   func(context.Context, string, domain.SessionStatus) error
	deleteSession         func(context.Context, string) error
	createApproval        func(context.Context, *domain.Approval) error
	getApproval           func(context.Context, string) (*domain.Approval, error)
	listApprovals         func(context.Context, storage.ApprovalFilter) ([]*domain.Approval, error)
	updateApproval        func(context.Context, *domain.Approval) error
	deleteApproval        func(context.Context, string) error
	createArtifact        func(context.Context, *domain.Artifact) error
	getArtifact           func(context.Context, string) (*domain.Artifact, error)
	listArtifacts         func(context.Context, storage.ArtifactFilter) ([]*domain.Artifact, error)
	deleteArtifact        func(context.Context, string) error
	appendEvent           func(context.Context, *domain.Event) error
	listEvents            func(context.Context, storage.EventFilter) ([]*domain.Event, error)
	getLastEventHash      func(context.Context) (string, error)
	verifyEventIntegrity  func(context.Context) error
	listAuditRecords      func(context.Context, storage.AuditFilter) ([]*domain.AuditRecord, error)
	createAuditRecord     func(context.Context, *domain.AuditRecord) error
	createSecret          func(context.Context, *domain.Secret) error
	getSecret             func(context.Context, string, string, string) (*domain.Secret, error)
	getSecretMetadata     func(context.Context, string) (*domain.SecretMetadata, error)
	listSecrets           func(context.Context, string) ([]*domain.SecretMetadata, error)
	rotateSecret          func(context.Context, string, []byte, []byte) error
	deleteSecret          func(context.Context, string) error
	createProject         func(context.Context, *domain.Project) error
	getProject            func(context.Context, string) (*domain.Project, error)
	listProjects          func(context.Context, storage.ProjectFilter) ([]*domain.Project, error)
	getProjectChain       func(context.Context, string) ([]*domain.Project, error)
	updateProject         func(context.Context, *domain.Project) error
	deleteProject         func(context.Context, string) error
	createResource        func(context.Context, *domain.ProjectResource) error
	getResource           func(context.Context, string) (*domain.ProjectResource, error)
	listResources         func(context.Context, storage.ResourceFilter) ([]*domain.ProjectResource, error)
	findResourceByURI     func(context.Context, domain.ResourceType, string) (*domain.ProjectResource, error)
	deleteResource        func(context.Context, string) error
	setProjectID          func(context.Context, string) error
	createConfigSource    func(context.Context, *domain.ConfigSource) error
	getConfigSource       func(context.Context, string) (*domain.ConfigSource, error)
	listConfigSources     func(context.Context, string) ([]*domain.ConfigSource, error)
	createConfigSnapshot  func(context.Context, *domain.EffectiveConfigSnapshot) error
	getConfigSnapshot     func(context.Context, string) (*domain.EffectiveConfigSnapshot, error)
	listConfigSnapshots   func(context.Context, string) ([]*domain.EffectiveConfigSnapshot, error)
	createSessionInvocation func(context.Context, *domain.SessionInvocation) error
	getSessionInvocation  func(context.Context, string) (*domain.SessionInvocation, error)
	listSessionInvocations func(context.Context, string) ([]*domain.SessionInvocation, error)
	createSessionResult   func(context.Context, *domain.SessionResult) error
	getSessionResult      func(context.Context, string) (*domain.SessionResult, error)
	listSessionResults    func(context.Context, string) ([]*domain.SessionResult, error)
	createStreamRecord    func(context.Context, *domain.StreamRecord) error
	listStreamRecords     func(context.Context, string, int, int) ([]*domain.StreamRecord, error)
	migrate               func(context.Context) error
	close                 func() error
}

func (m *mockStore) CreateTask(ctx context.Context, t *domain.Task) error {
	if m.createTask != nil { return m.createTask(ctx, t) }; return errNotMocked("CreateTask")
}
func (m *mockStore) GetTask(ctx context.Context, id string) (*domain.Task, error) {
	if m.getTask != nil { return m.getTask(ctx, id) }; return nil, errNotMocked("GetTask")
}
func (m *mockStore) ListTasks(ctx context.Context, f storage.TaskFilter) ([]*domain.Task, error) {
	if m.listTasks != nil { return m.listTasks(ctx, f) }; return nil, errNotMocked("ListTasks")
}
func (m *mockStore) UpdateTask(ctx context.Context, t *domain.Task) error {
	if m.updateTask != nil { return m.updateTask(ctx, t) }; return errNotMocked("UpdateTask")
}
func (m *mockStore) UpdateTaskStatus(ctx context.Context, id string, s domain.TaskStatus) error {
	if m.updateTaskStatus != nil { return m.updateTaskStatus(ctx, id, s) }; return errNotMocked("UpdateTaskStatus")
}
func (m *mockStore) DeleteTask(ctx context.Context, id string) error {
	if m.deleteTask != nil { return m.deleteTask(ctx, id) }; return errNotMocked("DeleteTask")
}
func (m *mockStore) CreateTaskLink(ctx context.Context, tl *domain.TaskLink) error {
	if m.createTaskLink != nil { return m.createTaskLink(ctx, tl) }; return errNotMocked("CreateTaskLink")
}
func (m *mockStore) GetTaskLink(ctx context.Context, id string) (*domain.TaskLink, error) {
	if m.getTaskLink != nil { return m.getTaskLink(ctx, id) }; return nil, errNotMocked("GetTaskLink")
}
func (m *mockStore) ListTaskLinks(ctx context.Context, id string) ([]*domain.TaskLink, error) {
	if m.listTaskLinks != nil { return m.listTaskLinks(ctx, id) }; return nil, errNotMocked("ListTaskLinks")
}
func (m *mockStore) DeleteTaskLink(ctx context.Context, id string) error {
	if m.deleteTaskLink != nil { return m.deleteTaskLink(ctx, id) }; return errNotMocked("DeleteTaskLink")
}
func (m *mockStore) CreatePlan(ctx context.Context, p *domain.Plan) error {
	if m.createPlan != nil { return m.createPlan(ctx, p) }; return errNotMocked("CreatePlan")
}
func (m *mockStore) GetPlan(ctx context.Context, id string) (*domain.Plan, error) {
	if m.getPlan != nil { return m.getPlan(ctx, id) }; return nil, errNotMocked("GetPlan")
}
func (m *mockStore) ListPlans(ctx context.Context, id string) ([]*domain.Plan, error) {
	if m.listPlans != nil { return m.listPlans(ctx, id) }; return nil, errNotMocked("ListPlans")
}
func (m *mockStore) UpdatePlanStatus(ctx context.Context, id string, s domain.PlanStatus) error {
	if m.updatePlanStatus != nil { return m.updatePlanStatus(ctx, id, s) }; return errNotMocked("UpdatePlanStatus")
}
func (m *mockStore) DeletePlan(ctx context.Context, id string) error {
	if m.deletePlan != nil { return m.deletePlan(ctx, id) }; return errNotMocked("DeletePlan")
}
func (m *mockStore) CreateSession(ctx context.Context, s *domain.AgentSession) error {
	if m.createSession != nil { return m.createSession(ctx, s) }; return errNotMocked("CreateSession")
}
func (m *mockStore) GetSession(ctx context.Context, id string) (*domain.AgentSession, error) {
	if m.getSession != nil { return m.getSession(ctx, id) }; return nil, errNotMocked("GetSession")
}
func (m *mockStore) ListSessions(ctx context.Context, f storage.SessionFilter) ([]*domain.AgentSession, error) {
	if m.listSessions != nil { return m.listSessions(ctx, f) }; return nil, errNotMocked("ListSessions")
}
func (m *mockStore) UpdateSession(ctx context.Context, s *domain.AgentSession) error {
	if m.updateSession != nil { return m.updateSession(ctx, s) }; return errNotMocked("UpdateSession")
}
func (m *mockStore) UpdateSessionStatus(ctx context.Context, id string, s domain.SessionStatus) error {
	if m.updateSessionStatus != nil { return m.updateSessionStatus(ctx, id, s) }; return errNotMocked("UpdateSessionStatus")
}
func (m *mockStore) DeleteSession(ctx context.Context, id string) error {
	if m.deleteSession != nil { return m.deleteSession(ctx, id) }; return errNotMocked("DeleteSession")
}
func (m *mockStore) CreateApproval(ctx context.Context, a *domain.Approval) error {
	if m.createApproval != nil { return m.createApproval(ctx, a) }; return errNotMocked("CreateApproval")
}
func (m *mockStore) GetApproval(ctx context.Context, id string) (*domain.Approval, error) {
	if m.getApproval != nil { return m.getApproval(ctx, id) }; return nil, errNotMocked("GetApproval")
}
func (m *mockStore) ListApprovals(ctx context.Context, f storage.ApprovalFilter) ([]*domain.Approval, error) {
	if m.listApprovals != nil { return m.listApprovals(ctx, f) }; return nil, errNotMocked("ListApprovals")
}
func (m *mockStore) UpdateApproval(ctx context.Context, a *domain.Approval) error {
	if m.updateApproval != nil { return m.updateApproval(ctx, a) }; return errNotMocked("UpdateApproval")
}
func (m *mockStore) DeleteApproval(ctx context.Context, id string) error {
	if m.deleteApproval != nil { return m.deleteApproval(ctx, id) }; return errNotMocked("DeleteApproval")
}
func (m *mockStore) CreateArtifact(ctx context.Context, a *domain.Artifact) error {
	if m.createArtifact != nil { return m.createArtifact(ctx, a) }; return errNotMocked("CreateArtifact")
}
func (m *mockStore) GetArtifact(ctx context.Context, id string) (*domain.Artifact, error) {
	if m.getArtifact != nil { return m.getArtifact(ctx, id) }; return nil, errNotMocked("GetArtifact")
}
func (m *mockStore) ListArtifacts(ctx context.Context, f storage.ArtifactFilter) ([]*domain.Artifact, error) {
	if m.listArtifacts != nil { return m.listArtifacts(ctx, f) }; return nil, errNotMocked("ListArtifacts")
}
func (m *mockStore) DeleteArtifact(ctx context.Context, id string) error {
	if m.deleteArtifact != nil { return m.deleteArtifact(ctx, id) }; return errNotMocked("DeleteArtifact")
}
func (m *mockStore) AppendEvent(ctx context.Context, e *domain.Event) error {
	if m.appendEvent != nil { return m.appendEvent(ctx, e) }; return errNotMocked("AppendEvent")
}
func (m *mockStore) ListEvents(ctx context.Context, f storage.EventFilter) ([]*domain.Event, error) {
	if m.listEvents != nil { return m.listEvents(ctx, f) }; return nil, errNotMocked("ListEvents")
}
func (m *mockStore) GetLastEventHash(ctx context.Context) (string, error) {
	if m.getLastEventHash != nil { return m.getLastEventHash(ctx) }; return "", errNotMocked("GetLastEventHash")
}
func (m *mockStore) VerifyEventIntegrity(ctx context.Context) error {
	if m.verifyEventIntegrity != nil { return m.verifyEventIntegrity(ctx) }; return errNotMocked("VerifyEventIntegrity")
}
func (m *mockStore) ListAuditRecords(ctx context.Context, f storage.AuditFilter) ([]*domain.AuditRecord, error) {
	if m.listAuditRecords != nil { return m.listAuditRecords(ctx, f) }; return nil, errNotMocked("ListAuditRecords")
}
func (m *mockStore) CreateAuditRecord(ctx context.Context, r *domain.AuditRecord) error {
	if m.createAuditRecord != nil { return m.createAuditRecord(ctx, r) }; return errNotMocked("CreateAuditRecord")
}
func (m *mockStore) CreateSecret(ctx context.Context, s *domain.Secret) error {
	if m.createSecret != nil { return m.createSecret(ctx, s) }; return errNotMocked("CreateSecret")
}
func (m *mockStore) GetSecret(ctx context.Context, id, a, r string) (*domain.Secret, error) {
	if m.getSecret != nil { return m.getSecret(ctx, id, a, r) }; return nil, errNotMocked("GetSecret")
}
func (m *mockStore) GetSecretMetadata(ctx context.Context, id string) (*domain.SecretMetadata, error) {
	if m.getSecretMetadata != nil { return m.getSecretMetadata(ctx, id) }; return nil, errNotMocked("GetSecretMetadata")
}
func (m *mockStore) ListSecrets(ctx context.Context, wsID string) ([]*domain.SecretMetadata, error) {
	if m.listSecrets != nil { return m.listSecrets(ctx, wsID) }; return nil, errNotMocked("ListSecrets")
}
func (m *mockStore) RotateSecret(ctx context.Context, id string, ev, n []byte) error {
	if m.rotateSecret != nil { return m.rotateSecret(ctx, id, ev, n) }; return errNotMocked("RotateSecret")
}
func (m *mockStore) DeleteSecret(ctx context.Context, id string) error {
	if m.deleteSecret != nil { return m.deleteSecret(ctx, id) }; return errNotMocked("DeleteSecret")
}
func (m *mockStore) CreateProject(ctx context.Context, p *domain.Project) error {
	if m.createProject != nil { return m.createProject(ctx, p) }; return errNotMocked("CreateProject")
}
func (m *mockStore) GetProject(ctx context.Context, id string) (*domain.Project, error) {
	if m.getProject != nil { return m.getProject(ctx, id) }; return nil, errNotMocked("GetProject")
}
func (m *mockStore) ListProjects(ctx context.Context, f storage.ProjectFilter) ([]*domain.Project, error) {
	if m.listProjects != nil { return m.listProjects(ctx, f) }; return nil, errNotMocked("ListProjects")
}
func (m *mockStore) GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error) {
	if m.getProjectChain != nil { return m.getProjectChain(ctx, id) }; return nil, errNotMocked("GetProjectChain")
}
func (m *mockStore) UpdateProject(ctx context.Context, p *domain.Project) error {
	if m.updateProject != nil { return m.updateProject(ctx, p) }; return errNotMocked("UpdateProject")
}
func (m *mockStore) DeleteProject(ctx context.Context, id string) error {
	if m.deleteProject != nil { return m.deleteProject(ctx, id) }; return errNotMocked("DeleteProject")
}
func (m *mockStore) CreateResource(ctx context.Context, r *domain.ProjectResource) error {
	if m.createResource != nil { return m.createResource(ctx, r) }; return errNotMocked("CreateResource")
}
func (m *mockStore) GetResource(ctx context.Context, id string) (*domain.ProjectResource, error) {
	if m.getResource != nil { return m.getResource(ctx, id) }; return nil, errNotMocked("GetResource")
}
func (m *mockStore) ListResources(ctx context.Context, f storage.ResourceFilter) ([]*domain.ProjectResource, error) {
	if m.listResources != nil { return m.listResources(ctx, f) }; return nil, errNotMocked("ListResources")
}
func (m *mockStore) FindResourceByURI(ctx context.Context, t domain.ResourceType, uri string) (*domain.ProjectResource, error) {
	if m.findResourceByURI != nil { return m.findResourceByURI(ctx, t, uri) }; return nil, errNotMocked("FindResourceByURI")
}
func (m *mockStore) DeleteResource(ctx context.Context, id string) error {
	if m.deleteResource != nil { return m.deleteResource(ctx, id) }; return errNotMocked("DeleteResource")
}
func (m *mockStore) SetProjectID(ctx context.Context, id string) error {
	if m.setProjectID != nil { return m.setProjectID(ctx, id) }; return errNotMocked("SetProjectID")
}
func (m *mockStore) CreateConfigSource(ctx context.Context, s *domain.ConfigSource) error {
	if m.createConfigSource != nil { return m.createConfigSource(ctx, s) }; return errNotMocked("CreateConfigSource")
}
func (m *mockStore) GetConfigSource(ctx context.Context, id string) (*domain.ConfigSource, error) {
	if m.getConfigSource != nil { return m.getConfigSource(ctx, id) }; return nil, errNotMocked("GetConfigSource")
}
func (m *mockStore) ListConfigSources(ctx context.Context, id string) ([]*domain.ConfigSource, error) {
	if m.listConfigSources != nil { return m.listConfigSources(ctx, id) }; return nil, errNotMocked("ListConfigSources")
}
func (m *mockStore) CreateConfigSnapshot(ctx context.Context, s *domain.EffectiveConfigSnapshot) error {
	if m.createConfigSnapshot != nil { return m.createConfigSnapshot(ctx, s) }; return errNotMocked("CreateConfigSnapshot")
}
func (m *mockStore) GetConfigSnapshot(ctx context.Context, id string) (*domain.EffectiveConfigSnapshot, error) {
	if m.getConfigSnapshot != nil { return m.getConfigSnapshot(ctx, id) }; return nil, errNotMocked("GetConfigSnapshot")
}
func (m *mockStore) ListConfigSnapshots(ctx context.Context, id string) ([]*domain.EffectiveConfigSnapshot, error) {
	if m.listConfigSnapshots != nil { return m.listConfigSnapshots(ctx, id) }; return nil, errNotMocked("ListConfigSnapshots")
}
func (m *mockStore) CreateSessionInvocation(ctx context.Context, inv *domain.SessionInvocation) error {
	if m.createSessionInvocation != nil { return m.createSessionInvocation(ctx, inv) }; return errNotMocked("CreateSessionInvocation")
}
func (m *mockStore) GetSessionInvocation(ctx context.Context, id string) (*domain.SessionInvocation, error) {
	if m.getSessionInvocation != nil { return m.getSessionInvocation(ctx, id) }; return nil, errNotMocked("GetSessionInvocation")
}
func (m *mockStore) ListSessionInvocations(ctx context.Context, id string) ([]*domain.SessionInvocation, error) {
	if m.listSessionInvocations != nil { return m.listSessionInvocations(ctx, id) }; return nil, errNotMocked("ListSessionInvocations")
}
func (m *mockStore) CreateSessionResult(ctx context.Context, r *domain.SessionResult) error {
	if m.createSessionResult != nil { return m.createSessionResult(ctx, r) }; return errNotMocked("CreateSessionResult")
}
func (m *mockStore) GetSessionResult(ctx context.Context, id string) (*domain.SessionResult, error) {
	if m.getSessionResult != nil { return m.getSessionResult(ctx, id) }; return nil, errNotMocked("GetSessionResult")
}
func (m *mockStore) ListSessionResults(ctx context.Context, id string) ([]*domain.SessionResult, error) {
	if m.listSessionResults != nil { return m.listSessionResults(ctx, id) }; return nil, errNotMocked("ListSessionResults")
}
func (m *mockStore) CreateStreamRecord(ctx context.Context, r *domain.StreamRecord) error {
	if m.createStreamRecord != nil { return m.createStreamRecord(ctx, r) }; return errNotMocked("CreateStreamRecord")
}
func (m *mockStore) ListStreamRecords(ctx context.Context, id string, limit, offset int) ([]*domain.StreamRecord, error) {
	if m.listStreamRecords != nil { return m.listStreamRecords(ctx, id, limit, offset) }; return nil, errNotMocked("ListStreamRecords")
}
func (m *mockStore) Migrate(ctx context.Context) error {
	if m.migrate != nil { return m.migrate(ctx) }; return errNotMocked("Migrate")
}
func (m *mockStore) Close() error {
	if m.close != nil { return m.close() }; return errNotMocked("Close")
}

func errNotMocked(method string) error {
	return errors.New("unexpected call to " + method)
}

var testIDSeq int64

func genTestID() string {
	n := atomic.AddInt64(&testIDSeq, 1)
	return fmt.Sprintf("test-%d", n)
}

func newTestSession(status domain.SessionStatus) *domain.AgentSession {
	return &domain.AgentSession{
		ID:              genTestID(),
		TaskID:          "task-1",
		Status:          status,
		Mode:            domain.SessionModeAutonomous,
		AgentProfileRef: "agent-1",
		RunnerRef:       "runner-1",
		CreatedBy:       "user-1",
		CreatedAt:       time.Now(),
	}
}

func makeTrans(store storage.Store) *transv2.TransitionService {
	return transv2.NewTransitionService(store)
}

// Test 1: StartSession from queued
func TestStartSessionFromQueued(t *testing.T) {
	called := false
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				Status: domain.SessionStatusQueued,
			}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			if status != domain.SessionStatusStarting {
				t.Errorf("expected transition to starting, got %s", status)
			}
			called = true
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.StartSession(context.Background(), newTestSession(domain.SessionStatusQueued))
	if err != nil {
		t.Fatalf("StartSession returned error: %v", err)
	}
	if !called {
		t.Fatal("TransitionSession was not called")
	}
}

// Test: StartSession from non-queued is rejected
func TestStartSessionNotQueued(t *testing.T) {
	store := &mockStore{}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.StartSession(context.Background(), newTestSession(domain.SessionStatusRunning))
	if err == nil {
		t.Fatal("StartSession should fail for non-queued session")
	}
}

// Test 2: MarkRunning from starting
func TestMarkRunningFromStarting(t *testing.T) {
	startedAtSet := false
	var updatedSession *domain.AgentSession
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return newTestSession(domain.SessionStatusStarting), nil
		},
		updateSession: func(_ context.Context, s *domain.AgentSession) error {
			updatedSession = s
			if s.StartedAt != nil {
				startedAtSet = true
			}
			return nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkRunning(context.Background(), "sess-1", "runner-1")
	if err != nil {
		t.Fatalf("MarkRunning returned error: %v", err)
	}
	if !startedAtSet {
		t.Error("StartedAt was not set")
	}
	if updatedSession == nil {
		t.Fatal("UpdateSession was not called")
	}
	if updatedSession.Status != domain.SessionStatusRunning {
		t.Errorf("status = %s, want %s", updatedSession.Status, domain.SessionStatusRunning)
	}
}

// Test: MarkRunning from non-starting is rejected
func TestMarkRunningNotStarting(t *testing.T) {
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return newTestSession(domain.SessionStatusRunning), nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkRunning(context.Background(), "sess-1", "runner-1")
	if err == nil {
		t.Fatal("MarkRunning should fail for non-starting session")
	}
}

// Test 3: MarkCompleted exit 0 → succeeded, task → review (autonomous)
func TestMarkCompletedExitZeroAutonomous(t *testing.T) {
	taskReviewDone := false
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				TaskID: "task-1",
				Status: domain.SessionStatusRunning,
				Mode:   domain.SessionModeAutonomous,
			}, nil
		},
		updateSession: func(_ context.Context, s *domain.AgentSession) error {
			if s.Status != domain.SessionStatusSucceeded {
				t.Errorf("status = %s, want %s", s.Status, domain.SessionStatusSucceeded)
			}
			return nil
		},
		getTask: func(_ context.Context, id string) (*domain.Task, error) {
			return &domain.Task{ID: id, Status: domain.TaskStatusRunning}, nil
		},
		updateTaskStatus: func(_ context.Context, id string, status domain.TaskStatus) error {
			if status == domain.TaskStatusReview {
				taskReviewDone = true
			}
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkCompleted(context.Background(), "sess-1", 0)
	if err != nil {
		t.Fatalf("MarkCompleted returned error: %v", err)
	}
	if !taskReviewDone {
		t.Error("autonomous session succeeded but task was not transitioned to review")
	}
}

// Test 4: MarkCompleted exit 1 → failed
func TestMarkCompletedExitNonZero(t *testing.T) {
	var updatedSession *domain.AgentSession
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				TaskID: "task-1",
				Status: domain.SessionStatusRunning,
				Mode:   domain.SessionModeInteractive,
			}, nil
		},
		updateSession: func(_ context.Context, s *domain.AgentSession) error {
			updatedSession = s
			return nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkCompleted(context.Background(), "sess-1", 1)
	if err != nil {
		t.Fatalf("MarkCompleted returned error: %v", err)
	}
	if updatedSession == nil {
		t.Fatal("UpdateSession was not called")
	}
	if updatedSession.Status != domain.SessionStatusFailed {
		t.Errorf("status = %s, want %s", updatedSession.Status, domain.SessionStatusFailed)
	}
	if updatedSession.ExitCode == nil || *updatedSession.ExitCode != 1 {
		t.Error("exit code not set correctly")
	}
	if updatedSession.EndedAt == nil {
		t.Error("EndedAt was not set")
	}
}

// Test 5: MarkFailed, MarkTimedOut, Cancel
func TestMarkFailed(t *testing.T) {
	var updatedSession *domain.AgentSession
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{ID: id, Status: domain.SessionStatusRunning}, nil
		},
		updateSession: func(_ context.Context, s *domain.AgentSession) error {
			updatedSession = s
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkFailed(context.Background(), "sess-1", "something crashed")
	if err != nil {
		t.Fatalf("MarkFailed returned error: %v", err)
	}
	if updatedSession == nil {
		t.Fatal("UpdateSession was not called")
	}
	if updatedSession.Status != domain.SessionStatusFailed {
		t.Errorf("status = %s, want %s", updatedSession.Status, domain.SessionStatusFailed)
	}
	if updatedSession.StatusDetail != "something crashed" {
		t.Errorf("StatusDetail = %q, want %q", updatedSession.StatusDetail, "something crashed")
	}
	if updatedSession.RunnerPhase != "failed" {
		t.Errorf("RunnerPhase = %q, want failed", updatedSession.RunnerPhase)
	}
	if updatedSession.EndedAt == nil {
		t.Error("EndedAt was not set")
	}
}

func TestMarkTimedOut(t *testing.T) {
	transitioned := false
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{ID: id, Status: domain.SessionStatusRunning}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			if status == domain.SessionStatusTimedOut {
				transitioned = true
			}
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkTimedOut(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("MarkTimedOut returned error: %v", err)
	}
	if !transitioned {
		t.Error("session was not marked timed_out")
	}
}

func TestCancel(t *testing.T) {
	transitioned := false
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{ID: id, Status: domain.SessionStatusRunning}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			if status == domain.SessionStatusCanceled {
				transitioned = true
			}
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.Cancel(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("Cancel returned error: %v", err)
	}
	if !transitioned {
		t.Error("session was not canceled")
	}
}

// Test 6: Retry creates new session with parent_session_id set
func TestRetryCreatesNewSession(t *testing.T) {
	originalID := "sess-original-1"
	var createdSession *domain.AgentSession
	originalSession := &domain.AgentSession{
		ID:              originalID,
		TaskID:          "task-1",
		Status:          domain.SessionStatusFailed,
		Mode:            domain.SessionModeAutonomous,
		AgentProfileRef: "agent-1",
		RunnerRef:       "runner-1",
		CreatedBy:       "user-1",
		CreatedAt:       time.Now(),
		LogRef:          "logs/original",
		TranscriptRef:   "transcripts/original",
		ResultRef:       "results/original",
	}

	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			if id != originalID {
				t.Errorf("expected GetSession(%q), got %q", originalID, id)
			}
			return originalSession, nil
		},
		createSession: func(_ context.Context, s *domain.AgentSession) error {
			createdSession = s
			return nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	retrySession, err := mgr.Retry(context.Background(), originalID)
	if err != nil {
		t.Fatalf("Retry returned error: %v", err)
	}
	if createdSession == nil {
		t.Fatal("CreateSession was not called")
	}
	if createdSession.Status != domain.SessionStatusQueued {
		t.Errorf("retry status = %s, want queued", createdSession.Status)
	}
	if createdSession.ParentSessionID == nil || *createdSession.ParentSessionID != originalID {
		t.Errorf("retry parent_session_id = %v, want %s", createdSession.ParentSessionID, originalID)
	}
	if createdSession.ExitCode != nil {
		t.Error("retry exit code should be nil")
	}
	if createdSession.StartedAt != nil {
		t.Error("retry started_at should be nil")
	}
	if createdSession.EndedAt != nil {
		t.Error("retry ended_at should be nil")
	}
	if createdSession.LogRef != "" {
		t.Error("retry LogRef should be empty")
	}
	if createdSession.TranscriptRef != "" {
		t.Error("retry TranscriptRef should be empty")
	}
	if createdSession.ResultRef != "" {
		t.Error("retry ResultRef should be empty")
	}
	if retrySession.ID == originalID {
		t.Error("retry session should have a new ID")
	}
	if retrySession.ID == "" {
		t.Error("retry session ID should not be empty")
	}
}

// Test 7: Retry preserves original session untouched
func TestRetryPreservesOriginal(t *testing.T) {
	originalID := "sess-original-2"
	originalSession := &domain.AgentSession{
		ID:              originalID,
		TaskID:          "task-1",
		Status:          domain.SessionStatusFailed,
		Mode:            domain.SessionModeAutonomous,
		AgentProfileRef: "agent-1",
		RunnerRef:       "runner-1",
		CreatedBy:       "user-1",
		CreatedAt:       time.Now(),
		LogRef:          "logs/original",
		TranscriptRef:   "transcripts/original",
		ResultRef:       "results/original",
		ExitCode:        intPtr(1),
	}

	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return originalSession, nil
		},
		createSession: func(_ context.Context, s *domain.AgentSession) error {
			return nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	_, err := mgr.Retry(context.Background(), originalID)
	if err != nil {
		t.Fatalf("Retry returned error: %v", err)
	}
	if originalSession.Status != domain.SessionStatusFailed {
		t.Error("original session status was modified")
	}
	if originalSession.LogRef != "logs/original" {
		t.Error("original session LogRef was modified")
	}
	if originalSession.TranscriptRef != "transcripts/original" {
		t.Error("original session TranscriptRef was modified")
	}
}

// Test 8: ReconcileStaleSessions times out stale running sessions
func TestReconcileStaleSessions(t *testing.T) {
	staleTime := time.Now().Add(-3 * time.Hour)
	recentTime := time.Now().Add(-5 * time.Minute)
	reconciledIDs := map[string]bool{}

	store := &mockStore{
		listSessions: func(_ context.Context, _ storage.SessionFilter) ([]*domain.AgentSession, error) {
			return []*domain.AgentSession{
				{ID: "stale-running", Status: domain.SessionStatusRunning, StartedAt: &staleTime},
				{ID: "stale-starting", Status: domain.SessionStatusStarting, StartedAt: &staleTime},
				{ID: "fresh-running", Status: domain.SessionStatusRunning, StartedAt: &recentTime},
				{ID: "succeeded", Status: domain.SessionStatusSucceeded, StartedAt: &staleTime},
				{ID: "no-started-at", Status: domain.SessionStatusRunning},
			}, nil
		},
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				Status: domain.SessionStatusRunning,
			}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			if status == domain.SessionStatusTimedOut {
				reconciledIDs[id] = true
			}
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 10*time.Minute)
	ids, err := mgr.ReconcileStaleSessions(context.Background())
	if err != nil {
		t.Fatalf("ReconcileStaleSessions returned error: %v", err)
	}
	if !reconciledIDs["stale-running"] {
		t.Error("stale running session was not reconciled")
	}
	if !reconciledIDs["stale-starting"] {
		t.Error("stale starting session was not reconciled")
	}
	if reconciledIDs["fresh-running"] {
		t.Error("fresh running session was incorrectly reconciled")
	}
	if reconciledIDs["succeeded"] {
		t.Error("succeeded session was incorrectly reconciled")
	}
	if reconciledIDs["no-started-at"] {
		t.Error("session without StartedAt was incorrectly reconciled")
	}
	if len(ids) != 2 {
		t.Errorf("expected 2 reconciled sessions, got %d", len(ids))
	}
}

// Test 9: ReconcileRunnerState for fresh session — no change
func TestReconcileRunnerStateFresh(t *testing.T) {
	recentTime := time.Now().Add(-5 * time.Minute)
	session := &domain.AgentSession{
		ID:        "sess-fresh",
		Status:    domain.SessionStatusRunning,
		StartedAt: &recentTime,
	}

	mgr := NewSessionManager(nil, nil, 10*time.Minute)
	status, err := mgr.ReconcileRunnerState(context.Background(), session)
	if err != nil {
		t.Fatalf("ReconcileRunnerState returned error: %v", err)
	}
	if status != domain.SessionStatusRunning {
		t.Errorf("fresh session should remain running, got %s", status)
	}
}

// Test: ReconcileRunnerState for stale session — timed out
func TestReconcileRunnerStateStale(t *testing.T) {
	staleTime := time.Now().Add(-3 * time.Hour)
	transitionCalled := false
	session := &domain.AgentSession{
		ID:        "sess-stale",
		Status:    domain.SessionStatusRunning,
		StartedAt: &staleTime,
	}

	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return session, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			if status == domain.SessionStatusTimedOut {
				transitionCalled = true
			}
			return nil
		},
		appendEvent:      func(_ context.Context, _ *domain.Event) error { return nil },
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	mgr := NewSessionManager(store, makeTrans(store), 10*time.Minute)
	status, err := mgr.ReconcileRunnerState(context.Background(), session)
	if err != nil {
		t.Fatalf("ReconcileRunnerState returned error: %v", err)
	}
	if !transitionCalled {
		t.Error("stale session was not timed out")
	}
	if status != domain.SessionStatusTimedOut {
		t.Errorf("stale session should be timed out, got %s", status)
	}
}

// Test 10: Invalid transitions are rejected
func TestMarkCompletedFromTerminal(t *testing.T) {
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				TaskID: "task-1",
				Status: domain.SessionStatusSucceeded,
				Mode:   domain.SessionModeAutonomous,
			}, nil
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkCompleted(context.Background(), "sess-1", 0)
	if err == nil {
		t.Fatal("MarkCompleted should fail for terminal session")
	}
}

func TestStartSessionFailsOnGetError(t *testing.T) {
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return nil, errors.New("db error")
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	err := mgr.MarkRunning(context.Background(), "sess-1", "runner-1")
	if err == nil {
		t.Fatal("MarkRunning should fail on store error")
	}
}

func TestRetryFailsOnOriginalNotFound(t *testing.T) {
	store := &mockStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return nil, errors.New("not found")
		},
	}

	mgr := NewSessionManager(store, makeTrans(store), 0)
	_, err := mgr.Retry(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("Retry should fail on missing original session")
	}
}

func intPtr(i int) *int { return &i }
