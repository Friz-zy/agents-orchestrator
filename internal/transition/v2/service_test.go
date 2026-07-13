package v2

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type mtStore struct {
	createTask           func(context.Context, *domain.Task) error
	getTask              func(context.Context, string) (*domain.Task, error)
	listTasks            func(context.Context, storage.TaskFilter) ([]*domain.Task, error)
	updateTask           func(context.Context, *domain.Task) error
	updateTaskStatus     func(context.Context, string, domain.TaskStatus) error
	deleteTask           func(context.Context, string) error
	createTaskLink       func(context.Context, *domain.TaskLink) error
	getTaskLink          func(context.Context, string) (*domain.TaskLink, error)
	listTaskLinks        func(context.Context, string) ([]*domain.TaskLink, error)
	deleteTaskLink       func(context.Context, string) error
	createPlan           func(context.Context, *domain.Plan) error
	getPlan              func(context.Context, string) (*domain.Plan, error)
	listPlans            func(context.Context, string) ([]*domain.Plan, error)
	updatePlanStatus     func(context.Context, string, domain.PlanStatus) error
	deletePlan           func(context.Context, string) error
	createSession        func(context.Context, *domain.AgentSession) error
	getSession           func(context.Context, string) (*domain.AgentSession, error)
	listSessions         func(context.Context, storage.SessionFilter) ([]*domain.AgentSession, error)
	updateSession        func(context.Context, *domain.AgentSession) error
	updateSessionStatus  func(context.Context, string, domain.SessionStatus) error
	deleteSession        func(context.Context, string) error
	createApproval       func(context.Context, *domain.Approval) error
	getApproval          func(context.Context, string) (*domain.Approval, error)
	listApprovals        func(context.Context, storage.ApprovalFilter) ([]*domain.Approval, error)
	updateApproval       func(context.Context, *domain.Approval) error
	deleteApproval       func(context.Context, string) error
	createArtifact       func(context.Context, *domain.Artifact) error
	getArtifact          func(context.Context, string) (*domain.Artifact, error)
	listArtifacts        func(context.Context, storage.ArtifactFilter) ([]*domain.Artifact, error)
	deleteArtifact       func(context.Context, string) error
	appendEvent          func(context.Context, *domain.Event) error
	listEvents           func(context.Context, storage.EventFilter) ([]*domain.Event, error)
	getLastEventHash     func(context.Context) (string, error)
	verifyEventIntegrity func(context.Context) error
	listAuditRecords     func(context.Context, storage.AuditFilter) ([]*domain.AuditRecord, error)
	createAuditRecord    func(context.Context, *domain.AuditRecord) error
	createSecret         func(context.Context, *domain.Secret) error
	getSecret            func(context.Context, string, string, string) (*domain.Secret, error)
	getSecretMetadata    func(context.Context, string) (*domain.SecretMetadata, error)
	listSecrets          func(context.Context, string) ([]*domain.SecretMetadata, error)
	rotateSecret         func(context.Context, string, []byte, []byte) error
	deleteSecret         func(context.Context, string) error
	createProject        func(context.Context, *domain.Project) error
	getProject           func(context.Context, string) (*domain.Project, error)
	listProjects         func(context.Context, storage.ProjectFilter) ([]*domain.Project, error)
	getProjectChain      func(context.Context, string) ([]*domain.Project, error)
	updateProject        func(context.Context, *domain.Project) error
	deleteProject        func(context.Context, string) error
	createResource       func(context.Context, *domain.ProjectResource) error
	getResource          func(context.Context, string) (*domain.ProjectResource, error)
	listResources        func(context.Context, storage.ResourceFilter) ([]*domain.ProjectResource, error)
	findResourceByURI    func(context.Context, domain.ResourceType, string) (*domain.ProjectResource, error)
	deleteResource       func(context.Context, string) error
	setProjectID         func(context.Context, string) error
	createConfigSource   func(context.Context, *domain.ConfigSource) error
	getConfigSource      func(context.Context, string) (*domain.ConfigSource, error)
	listConfigSources    func(context.Context, string) ([]*domain.ConfigSource, error)
	createConfigSnapshot  func(context.Context, *domain.EffectiveConfigSnapshot) error
	getConfigSnapshot    func(context.Context, string) (*domain.EffectiveConfigSnapshot, error)
	listConfigSnapshots  func(context.Context, string) ([]*domain.EffectiveConfigSnapshot, error)
	createSessionInvocation func(context.Context, *domain.SessionInvocation) error
	getSessionInvocation func(context.Context, string) (*domain.SessionInvocation, error)
	listSessionInvocations func(context.Context, string) ([]*domain.SessionInvocation, error)
	createSessionResult  func(context.Context, *domain.SessionResult) error
	getSessionResult     func(context.Context, string) (*domain.SessionResult, error)
	listSessionResults   func(context.Context, string) ([]*domain.SessionResult, error)
	createStreamRecord   func(context.Context, *domain.StreamRecord) error
	listStreamRecords    func(context.Context, string, int, int) ([]*domain.StreamRecord, error)
	migrate              func(context.Context) error
	close                func() error
}

func (m *mtStore) CreateTask(ctx context.Context, t *domain.Task) error {
	if m.createTask != nil {
		return m.createTask(ctx, t)
	}
	return errNotMocked("CreateTask")
}
func (m *mtStore) GetTask(ctx context.Context, id string) (*domain.Task, error) {
	if m.getTask != nil {
		return m.getTask(ctx, id)
	}
	return nil, errNotMocked("GetTask")
}
func (m *mtStore) ListTasks(ctx context.Context, f storage.TaskFilter) ([]*domain.Task, error) {
	if m.listTasks != nil {
		return m.listTasks(ctx, f)
	}
	return nil, errNotMocked("ListTasks")
}
func (m *mtStore) UpdateTask(ctx context.Context, t *domain.Task) error {
	if m.updateTask != nil {
		return m.updateTask(ctx, t)
	}
	return errNotMocked("UpdateTask")
}
func (m *mtStore) UpdateTaskStatus(ctx context.Context, id string, s domain.TaskStatus) error {
	if m.updateTaskStatus != nil {
		return m.updateTaskStatus(ctx, id, s)
	}
	return errNotMocked("UpdateTaskStatus")
}
func (m *mtStore) DeleteTask(ctx context.Context, id string) error {
	if m.deleteTask != nil {
		return m.deleteTask(ctx, id)
	}
	return errNotMocked("DeleteTask")
}
func (m *mtStore) CreateTaskLink(ctx context.Context, tl *domain.TaskLink) error {
	if m.createTaskLink != nil {
		return m.createTaskLink(ctx, tl)
	}
	return errNotMocked("CreateTaskLink")
}
func (m *mtStore) GetTaskLink(ctx context.Context, id string) (*domain.TaskLink, error) {
	if m.getTaskLink != nil {
		return m.getTaskLink(ctx, id)
	}
	return nil, errNotMocked("GetTaskLink")
}
func (m *mtStore) ListTaskLinks(ctx context.Context, id string) ([]*domain.TaskLink, error) {
	if m.listTaskLinks != nil {
		return m.listTaskLinks(ctx, id)
	}
	return nil, errNotMocked("ListTaskLinks")
}
func (m *mtStore) DeleteTaskLink(ctx context.Context, id string) error {
	if m.deleteTaskLink != nil {
		return m.deleteTaskLink(ctx, id)
	}
	return errNotMocked("DeleteTaskLink")
}
func (m *mtStore) CreatePlan(ctx context.Context, p *domain.Plan) error {
	if m.createPlan != nil {
		return m.createPlan(ctx, p)
	}
	return errNotMocked("CreatePlan")
}
func (m *mtStore) GetPlan(ctx context.Context, id string) (*domain.Plan, error) {
	if m.getPlan != nil {
		return m.getPlan(ctx, id)
	}
	return nil, errNotMocked("GetPlan")
}
func (m *mtStore) ListPlans(ctx context.Context, id string) ([]*domain.Plan, error) {
	if m.listPlans != nil {
		return m.listPlans(ctx, id)
	}
	return nil, errNotMocked("ListPlans")
}
func (m *mtStore) UpdatePlanStatus(ctx context.Context, id string, s domain.PlanStatus) error {
	if m.updatePlanStatus != nil {
		return m.updatePlanStatus(ctx, id, s)
	}
	return errNotMocked("UpdatePlanStatus")
}
func (m *mtStore) DeletePlan(ctx context.Context, id string) error {
	if m.deletePlan != nil {
		return m.deletePlan(ctx, id)
	}
	return errNotMocked("DeletePlan")
}
func (m *mtStore) CreateSession(ctx context.Context, s *domain.AgentSession) error {
	if m.createSession != nil {
		return m.createSession(ctx, s)
	}
	return errNotMocked("CreateSession")
}
func (m *mtStore) GetSession(ctx context.Context, id string) (*domain.AgentSession, error) {
	if m.getSession != nil {
		return m.getSession(ctx, id)
	}
	return nil, errNotMocked("GetSession")
}
func (m *mtStore) ListSessions(ctx context.Context, f storage.SessionFilter) ([]*domain.AgentSession, error) {
	if m.listSessions != nil {
		return m.listSessions(ctx, f)
	}
	return nil, errNotMocked("ListSessions")
}
func (m *mtStore) UpdateSession(ctx context.Context, s *domain.AgentSession) error {
	if m.updateSession != nil {
		return m.updateSession(ctx, s)
	}
	return errNotMocked("UpdateSession")
}
func (m *mtStore) UpdateSessionStatus(ctx context.Context, id string, s domain.SessionStatus) error {
	if m.updateSessionStatus != nil {
		return m.updateSessionStatus(ctx, id, s)
	}
	return errNotMocked("UpdateSessionStatus")
}
func (m *mtStore) DeleteSession(ctx context.Context, id string) error {
	if m.deleteSession != nil {
		return m.deleteSession(ctx, id)
	}
	return errNotMocked("DeleteSession")
}
func (m *mtStore) CreateApproval(ctx context.Context, a *domain.Approval) error {
	if m.createApproval != nil {
		return m.createApproval(ctx, a)
	}
	return errNotMocked("CreateApproval")
}
func (m *mtStore) GetApproval(ctx context.Context, id string) (*domain.Approval, error) {
	if m.getApproval != nil {
		return m.getApproval(ctx, id)
	}
	return nil, errNotMocked("GetApproval")
}
func (m *mtStore) ListApprovals(ctx context.Context, f storage.ApprovalFilter) ([]*domain.Approval, error) {
	if m.listApprovals != nil {
		return m.listApprovals(ctx, f)
	}
	return nil, errNotMocked("ListApprovals")
}
func (m *mtStore) UpdateApproval(ctx context.Context, a *domain.Approval) error {
	if m.updateApproval != nil {
		return m.updateApproval(ctx, a)
	}
	return errNotMocked("UpdateApproval")
}
func (m *mtStore) DeleteApproval(ctx context.Context, id string) error {
	if m.deleteApproval != nil {
		return m.deleteApproval(ctx, id)
	}
	return errNotMocked("DeleteApproval")
}
func (m *mtStore) CreateArtifact(ctx context.Context, a *domain.Artifact) error {
	if m.createArtifact != nil {
		return m.createArtifact(ctx, a)
	}
	return errNotMocked("CreateArtifact")
}
func (m *mtStore) GetArtifact(ctx context.Context, id string) (*domain.Artifact, error) {
	if m.getArtifact != nil {
		return m.getArtifact(ctx, id)
	}
	return nil, errNotMocked("GetArtifact")
}
func (m *mtStore) ListArtifacts(ctx context.Context, f storage.ArtifactFilter) ([]*domain.Artifact, error) {
	if m.listArtifacts != nil {
		return m.listArtifacts(ctx, f)
	}
	return nil, errNotMocked("ListArtifacts")
}
func (m *mtStore) DeleteArtifact(ctx context.Context, id string) error {
	if m.deleteArtifact != nil {
		return m.deleteArtifact(ctx, id)
	}
	return errNotMocked("DeleteArtifact")
}
func (m *mtStore) AppendEvent(ctx context.Context, e *domain.Event) error {
	if m.appendEvent != nil {
		return m.appendEvent(ctx, e)
	}
	return errNotMocked("AppendEvent")
}
func (m *mtStore) ListEvents(ctx context.Context, f storage.EventFilter) ([]*domain.Event, error) {
	if m.listEvents != nil {
		return m.listEvents(ctx, f)
	}
	return nil, errNotMocked("ListEvents")
}
func (m *mtStore) GetLastEventHash(ctx context.Context) (string, error) {
	if m.getLastEventHash != nil {
		return m.getLastEventHash(ctx)
	}
	return "", errNotMocked("GetLastEventHash")
}
func (m *mtStore) VerifyEventIntegrity(ctx context.Context) error {
	if m.verifyEventIntegrity != nil {
		return m.verifyEventIntegrity(ctx)
	}
	return errNotMocked("VerifyEventIntegrity")
}
func (m *mtStore) ListAuditRecords(ctx context.Context, f storage.AuditFilter) ([]*domain.AuditRecord, error) {
	if m.listAuditRecords != nil {
		return m.listAuditRecords(ctx, f)
	}
	return nil, errNotMocked("ListAuditRecords")
}
func (m *mtStore) CreateAuditRecord(ctx context.Context, r *domain.AuditRecord) error {
	if m.createAuditRecord != nil {
		return m.createAuditRecord(ctx, r)
	}
	return errNotMocked("CreateAuditRecord")
}
func (m *mtStore) CreateSecret(ctx context.Context, s *domain.Secret) error {
	if m.createSecret != nil {
		return m.createSecret(ctx, s)
	}
	return errNotMocked("CreateSecret")
}
func (m *mtStore) GetSecret(ctx context.Context, id string, a string, r string) (*domain.Secret, error) {
	if m.getSecret != nil {
		return m.getSecret(ctx, id, a, r)
	}
	return nil, errNotMocked("GetSecret")
}
func (m *mtStore) GetSecretMetadata(ctx context.Context, id string) (*domain.SecretMetadata, error) {
	if m.getSecretMetadata != nil {
		return m.getSecretMetadata(ctx, id)
	}
	return nil, errNotMocked("GetSecretMetadata")
}
func (m *mtStore) ListSecrets(ctx context.Context, workspaceID string) ([]*domain.SecretMetadata, error) {
	if m.listSecrets != nil {
		return m.listSecrets(ctx, workspaceID)
	}
	return nil, errNotMocked("ListSecrets")
}
func (m *mtStore) RotateSecret(ctx context.Context, id string, ev []byte, n []byte) error {
	if m.rotateSecret != nil {
		return m.rotateSecret(ctx, id, ev, n)
	}
	return errNotMocked("RotateSecret")
}
func (m *mtStore) DeleteSecret(ctx context.Context, id string) error {
	if m.deleteSecret != nil {
		return m.deleteSecret(ctx, id)
	}
	return errNotMocked("DeleteSecret")
}
func (m *mtStore) CreateProject(ctx context.Context, p *domain.Project) error {
	if m.createProject != nil {
		return m.createProject(ctx, p)
	}
	return errNotMocked("CreateProject")
}
func (m *mtStore) GetProject(ctx context.Context, id string) (*domain.Project, error) {
	if m.getProject != nil {
		return m.getProject(ctx, id)
	}
	return nil, errNotMocked("GetProject")
}
func (m *mtStore) ListProjects(ctx context.Context, f storage.ProjectFilter) ([]*domain.Project, error) {
	if m.listProjects != nil {
		return m.listProjects(ctx, f)
	}
	return nil, errNotMocked("ListProjects")
}
func (m *mtStore) GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error) {
	if m.getProjectChain != nil {
		return m.getProjectChain(ctx, id)
	}
	return nil, errNotMocked("GetProjectChain")
}
func (m *mtStore) UpdateProject(ctx context.Context, p *domain.Project) error {
	if m.updateProject != nil {
		return m.updateProject(ctx, p)
	}
	return errNotMocked("UpdateProject")
}
func (m *mtStore) DeleteProject(ctx context.Context, id string) error {
	if m.deleteProject != nil {
		return m.deleteProject(ctx, id)
	}
	return errNotMocked("DeleteProject")
}
func (m *mtStore) CreateResource(ctx context.Context, r *domain.ProjectResource) error {
	if m.createResource != nil {
		return m.createResource(ctx, r)
	}
	return errNotMocked("CreateResource")
}
func (m *mtStore) GetResource(ctx context.Context, id string) (*domain.ProjectResource, error) {
	if m.getResource != nil {
		return m.getResource(ctx, id)
	}
	return nil, errNotMocked("GetResource")
}
func (m *mtStore) ListResources(ctx context.Context, f storage.ResourceFilter) ([]*domain.ProjectResource, error) {
	if m.listResources != nil {
		return m.listResources(ctx, f)
	}
	return nil, errNotMocked("ListResources")
}
func (m *mtStore) FindResourceByURI(ctx context.Context, t domain.ResourceType, uri string) (*domain.ProjectResource, error) {
	if m.findResourceByURI != nil {
		return m.findResourceByURI(ctx, t, uri)
	}
	return nil, errNotMocked("FindResourceByURI")
}
func (m *mtStore) DeleteResource(ctx context.Context, id string) error {
	if m.deleteResource != nil {
		return m.deleteResource(ctx, id)
	}
	return errNotMocked("DeleteResource")
}
func (m *mtStore) SetProjectID(ctx context.Context, id string) error {
	if m.setProjectID != nil {
		return m.setProjectID(ctx, id)
	}
	return errNotMocked("SetProjectID")
}
func (m *mtStore) CreateConfigSource(ctx context.Context, s *domain.ConfigSource) error {
	if m.createConfigSource != nil {
		return m.createConfigSource(ctx, s)
	}
	return errNotMocked("CreateConfigSource")
}
func (m *mtStore) GetConfigSource(ctx context.Context, id string) (*domain.ConfigSource, error) {
	if m.getConfigSource != nil {
		return m.getConfigSource(ctx, id)
	}
	return nil, errNotMocked("GetConfigSource")
}
func (m *mtStore) ListConfigSources(ctx context.Context, id string) ([]*domain.ConfigSource, error) {
	if m.listConfigSources != nil {
		return m.listConfigSources(ctx, id)
	}
	return nil, errNotMocked("ListConfigSources")
}
func (m *mtStore) CreateConfigSnapshot(ctx context.Context, s *domain.EffectiveConfigSnapshot) error {
	if m.createConfigSnapshot != nil {
		return m.createConfigSnapshot(ctx, s)
	}
	return errNotMocked("CreateConfigSnapshot")
}
func (m *mtStore) GetConfigSnapshot(ctx context.Context, id string) (*domain.EffectiveConfigSnapshot, error) {
	if m.getConfigSnapshot != nil {
		return m.getConfigSnapshot(ctx, id)
	}
	return nil, errNotMocked("GetConfigSnapshot")
}
func (m *mtStore) ListConfigSnapshots(ctx context.Context, id string) ([]*domain.EffectiveConfigSnapshot, error) {
	if m.listConfigSnapshots != nil {
		return m.listConfigSnapshots(ctx, id)
	}
	return nil, errNotMocked("ListConfigSnapshots")
}
func (m *mtStore) CreateSessionInvocation(ctx context.Context, inv *domain.SessionInvocation) error {
	if m.createSessionInvocation != nil {
		return m.createSessionInvocation(ctx, inv)
	}
	return errNotMocked("CreateSessionInvocation")
}
func (m *mtStore) GetSessionInvocation(ctx context.Context, id string) (*domain.SessionInvocation, error) {
	if m.getSessionInvocation != nil {
		return m.getSessionInvocation(ctx, id)
	}
	return nil, errNotMocked("GetSessionInvocation")
}
func (m *mtStore) ListSessionInvocations(ctx context.Context, id string) ([]*domain.SessionInvocation, error) {
	if m.listSessionInvocations != nil {
		return m.listSessionInvocations(ctx, id)
	}
	return nil, errNotMocked("ListSessionInvocations")
}
func (m *mtStore) CreateSessionResult(ctx context.Context, r *domain.SessionResult) error {
	if m.createSessionResult != nil {
		return m.createSessionResult(ctx, r)
	}
	return errNotMocked("CreateSessionResult")
}
func (m *mtStore) GetSessionResult(ctx context.Context, id string) (*domain.SessionResult, error) {
	if m.getSessionResult != nil {
		return m.getSessionResult(ctx, id)
	}
	return nil, errNotMocked("GetSessionResult")
}
func (m *mtStore) ListSessionResults(ctx context.Context, id string) ([]*domain.SessionResult, error) {
	if m.listSessionResults != nil {
		return m.listSessionResults(ctx, id)
	}
	return nil, errNotMocked("ListSessionResults")
}
func (m *mtStore) CreateStreamRecord(ctx context.Context, r *domain.StreamRecord) error {
	if m.createStreamRecord != nil {
		return m.createStreamRecord(ctx, r)
	}
	return errNotMocked("CreateStreamRecord")
}
func (m *mtStore) ListStreamRecords(ctx context.Context, id string, limit, offset int) ([]*domain.StreamRecord, error) {
	if m.listStreamRecords != nil {
		return m.listStreamRecords(ctx, id, limit, offset)
	}
	return nil, errNotMocked("ListStreamRecords")
}
func (m *mtStore) Migrate(ctx context.Context) error {
	if m.migrate != nil {
		return m.migrate(ctx)
	}
	return errNotMocked("Migrate")
}
func (m *mtStore) Close() error {
	if m.close != nil {
		return m.close()
	}
	return errNotMocked("Close")
}

func errNotMocked(method string) error {
	return errors.New("unexpected call to " + method)
}

func strPtr(s string) *string { return &s }

func TestTransitionTaskValid(t *testing.T) {
	events := []*domain.Event{}

	store := &mtStore{
		getTask: func(_ context.Context, id string) (*domain.Task, error) {
			return &domain.Task{
				ID:      id,
				Title:   "Test Task",
				Status:  domain.TaskStatusReady,
				ProjectID: strPtr("proj-1"),
			}, nil
		},
		updateTaskStatus: func(_ context.Context, id string, status domain.TaskStatus) error {
			return nil
		},
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) {
			return "", nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionTask(context.Background(), "task-1", "user-1", domain.TaskStatusRunning)
	if err != nil {
		t.Fatalf("TransitionTask returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != domain.EventTaskStatusChanged {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventTaskStatusChanged)
	}
}

func TestTransitionTaskInvalidStatus(t *testing.T) {
	store := &mtStore{
		getTask: func(_ context.Context, id string) (*domain.Task, error) {
			return &domain.Task{
				ID:     id,
				Title:  "Test Task",
				Status: domain.TaskStatusDone,
			}, nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionTask(context.Background(), "task-1", "user-1", domain.TaskStatusRunning)
	if err == nil {
		t.Fatal("TransitionTask should fail for invalid transition")
	}
}

func TestTransitionTaskAgentCannotApproveDone(t *testing.T) {
	store := &mtStore{
		getTask: func(_ context.Context, id string) (*domain.Task, error) {
			return &domain.Task{
				ID:     id,
				Title:  "Test Task",
				Status: domain.TaskStatusRunning,
			}, nil
		},
		updateTaskStatus: func(_ context.Context, id string, status domain.TaskStatus) error {
			return nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionTask(context.Background(), "task-1", "agent", domain.TaskStatusDone)
	if err == nil {
		t.Fatal("TransitionTask should fail for agent transitioning to done")
	}
}

func TestTransitionTaskAgentCanTransitionToReview(t *testing.T) {
	events := []*domain.Event{}
	store := &mtStore{
		getTask: func(_ context.Context, id string) (*domain.Task, error) {
			return &domain.Task{
				ID:     id,
				Title:  "Test Task",
				Status: domain.TaskStatusRunning,
			}, nil
		},
		updateTaskStatus: func(_ context.Context, id string, status domain.TaskStatus) error {
			return nil
		},
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) {
			return "", nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionTask(context.Background(), "task-1", "agent", domain.TaskStatusReview)
	if err != nil {
		t.Fatalf("Agent should be able to transition to review: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
}

func TestTransitionSessionValid(t *testing.T) {
	events := []*domain.Event{}

	store := &mtStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:        id,
				Status:    domain.SessionStatusRunning,
				ProjectID: strPtr("proj-1"),
			}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			return nil
		},
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) {
			return "", nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionSession(context.Background(), "sess-1", "user-1", domain.SessionStatusSucceeded)
	if err != nil {
		t.Fatalf("TransitionSession returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != domain.EventSessionCompleted {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventSessionCompleted)
	}
}

func TestTransitionSessionAgentCannotSucceed(t *testing.T) {
	store := &mtStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				Status: domain.SessionStatusRunning,
			}, nil
		},
		updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
			return nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionSession(context.Background(), "sess-1", "agent", domain.SessionStatusSucceeded)
	if err == nil {
		t.Fatal("TransitionSession should fail for agent marking session succeeded")
	}
}

func TestTransitionSessionInvalidStatus(t *testing.T) {
	store := &mtStore{
		getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
			return &domain.AgentSession{
				ID:     id,
				Status: domain.SessionStatusSucceeded,
			}, nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.TransitionSession(context.Background(), "sess-1", "user-1", domain.SessionStatusRunning)
	if err == nil {
		t.Fatal("TransitionSession should fail for invalid transition")
	}
}

func TestTransitionSessionEventsByStatus(t *testing.T) {
	tests := []struct {
		target    domain.SessionStatus
		wantEvent domain.EventType
	}{
		{domain.SessionStatusRunning, domain.EventSessionStarted},
		{domain.SessionStatusSucceeded, domain.EventSessionCompleted},
		{domain.SessionStatusFailed, domain.EventSessionFailed},
		{domain.SessionStatusTimedOut, domain.EventSessionTimedOut},
		{domain.SessionStatusCanceled, domain.EventSessionStarted},
		{domain.SessionStatusWaitingForInput, domain.EventSessionStarted},
	}

	sourceFor := map[domain.SessionStatus]domain.SessionStatus{
		domain.SessionStatusRunning:         domain.SessionStatusStarting,
		domain.SessionStatusSucceeded:       domain.SessionStatusRunning,
		domain.SessionStatusFailed:          domain.SessionStatusRunning,
		domain.SessionStatusTimedOut:        domain.SessionStatusRunning,
		domain.SessionStatusCanceled:        domain.SessionStatusRunning,
		domain.SessionStatusWaitingForInput: domain.SessionStatusRunning,
	}

	for _, tt := range tests {
		t.Run(string(tt.target), func(t *testing.T) {
			events := []*domain.Event{}
			store := &mtStore{
				getSession: func(_ context.Context, id string) (*domain.AgentSession, error) {
					return &domain.AgentSession{ID: id, Status: sourceFor[tt.target]}, nil
				},
				updateSessionStatus: func(_ context.Context, id string, status domain.SessionStatus) error {
					return nil
				},
				appendEvent: func(_ context.Context, e *domain.Event) error {
					events = append(events, e)
					return nil
				},
				getLastEventHash: func(_ context.Context) (string, error) {
					return "", nil
				},
			}

			svc := NewTransitionService(store)
			err := svc.TransitionSession(context.Background(), "sess-1", "user-1", tt.target)
			if err != nil {
				t.Fatalf("TransitionSession returned error: %v", err)
			}
			if len(events) != 1 {
				t.Fatalf("expected 1 event, got %d", len(events))
			}
			if events[0].Type != tt.wantEvent {
				t.Errorf("event type = %s, want %s", events[0].Type, tt.wantEvent)
			}
		})
	}
}

func TestRequestApproval(t *testing.T) {
	events := []*domain.Event{}
	var savedApproval *domain.Approval

	store := &mtStore{
		createApproval: func(_ context.Context, a *domain.Approval) error {
			savedApproval = a
			return nil
		},
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) {
			return "", nil
		},
	}

	svc := NewTransitionService(store)
	approval, err := svc.RequestApproval(context.Background(), "task-1", "sess-1", "proj-1", "please review", "agent-1")
	if err != nil {
		t.Fatalf("RequestApproval returned error: %v", err)
	}
	if approval == nil {
		t.Fatal("approval is nil")
	}
	if approval.Status != domain.ApprovalStatusPending {
		t.Errorf("status = %s, want pending", approval.Status)
	}
	if savedApproval == nil {
		t.Fatal("CreateApproval was not called")
	}
	if *savedApproval.TaskID != "task-1" {
		t.Errorf("saved task_id = %q, want task-1", *savedApproval.TaskID)
	}
	if savedApproval.Actor != "agent-1" {
		t.Errorf("saved actor = %q, want agent-1", savedApproval.Actor)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != domain.EventApprovalRequested {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventApprovalRequested)
	}
}

func TestDecideApproval(t *testing.T) {
	events := []*domain.Event{}
	var updatedApproval *domain.Approval

	store := &mtStore{
		getApproval: func(_ context.Context, id string) (*domain.Approval, error) {
			return &domain.Approval{
				ID:        id,
				Status:    domain.ApprovalStatusPending,
				ProjectID: strPtr("proj-1"),
			}, nil
		},
		updateApproval: func(_ context.Context, a *domain.Approval) error {
			updatedApproval = a
			return nil
		},
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) {
			return "", nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.DecideApproval(context.Background(), "appr-1", "user-1", domain.ApprovalStatusApproved, "LGTM")
	if err != nil {
		t.Fatalf("DecideApproval returned error: %v", err)
	}
	if updatedApproval == nil {
		t.Fatal("UpdateApproval was not called")
	}
	if updatedApproval.Status != domain.ApprovalStatusApproved {
		t.Errorf("status = %s, want approved", updatedApproval.Status)
	}
	if updatedApproval.Actor != "user-1" {
		t.Errorf("actor = %q, want user-1", updatedApproval.Actor)
	}
	if updatedApproval.Comment != "LGTM" {
		t.Errorf("comment = %q, want LGTM", updatedApproval.Comment)
	}
	if updatedApproval.DecidedAt == nil {
		t.Error("DecidedAt should be set")
	} else if updatedApproval.DecidedAt.After(time.Now()) {
		t.Error("DecidedAt is in the future")
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != domain.EventApprovalApproved {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventApprovalApproved)
	}
}

func TestDecideApprovalAgentBlocked(t *testing.T) {
	store := &mtStore{
		getApproval: func(_ context.Context, id string) (*domain.Approval, error) {
			return &domain.Approval{
				ID:     id,
				Status: domain.ApprovalStatusPending,
			}, nil
		},
	}

	svc := NewTransitionService(store)
	err := svc.DecideApproval(context.Background(), "appr-1", "agent", domain.ApprovalStatusApproved, "LGTM")
	if err == nil {
		t.Fatal("DecideApproval should fail for agent actor")
	}
}

func TestDecideApprovalRejectedEvent(t *testing.T) {
	events := []*domain.Event{}
	store := &mtStore{
		getApproval: func(_ context.Context, id string) (*domain.Approval, error) {
			return &domain.Approval{ID: id, Status: domain.ApprovalStatusPending}, nil
		},
		updateApproval: func(_ context.Context, a *domain.Approval) error { return nil },
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	svc := NewTransitionService(store)
	err := svc.DecideApproval(context.Background(), "appr-1", "user-1", domain.ApprovalStatusRejected, "needs work")
	if err != nil {
		t.Fatalf("DecideApproval returned error: %v", err)
	}
	if events[0].Type != domain.EventApprovalRejected {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventApprovalRejected)
	}
}

func TestDecideApprovalFeedbackEvent(t *testing.T) {
	events := []*domain.Event{}
	store := &mtStore{
		getApproval: func(_ context.Context, id string) (*domain.Approval, error) {
			return &domain.Approval{ID: id, Status: domain.ApprovalStatusPending}, nil
		},
		updateApproval: func(_ context.Context, a *domain.Approval) error { return nil },
		appendEvent: func(_ context.Context, e *domain.Event) error {
			events = append(events, e)
			return nil
		},
		getLastEventHash: func(_ context.Context) (string, error) { return "", nil },
	}

	svc := NewTransitionService(store)
	err := svc.DecideApproval(context.Background(), "appr-1", "user-1", domain.ApprovalStatusFeedback, "try again")
	if err != nil {
		t.Fatalf("DecideApproval returned error: %v", err)
	}
	if events[0].Type != domain.EventApprovalRejected {
		t.Errorf("event type = %s, want %s", events[0].Type, domain.EventApprovalRejected)
	}
}

func TestRequestApprovalStoreError(t *testing.T) {
	store := &mtStore{
		createApproval: func(_ context.Context, a *domain.Approval) error {
			return errors.New("db error")
		},
	}

	svc := NewTransitionService(store)
	_, err := svc.RequestApproval(context.Background(), "task-1", "sess-1", "proj-1", "review", "agent-1")
	if err == nil {
		t.Fatal("RequestApproval should propagate store error")
	}
}
