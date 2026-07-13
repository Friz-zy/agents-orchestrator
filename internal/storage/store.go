package storage

import (
	"context"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

type TaskFilter struct {
	Status   domain.TaskStatus
	Kind     domain.TaskKind
	Assignee string
	Limit    int
	Offset   int
}

type SessionFilter struct {
	TaskID string
	Status domain.SessionStatus
	Mode   domain.SessionMode
	Limit  int
	Offset int
}

type ApprovalFilter struct {
	TaskID    string
	SessionID string
	Status    domain.ApprovalStatus
	Limit     int
	Offset    int
}

type EventFilter struct {
	SubjectType string
	SubjectID   string
	Type        domain.EventType
	ActorType   domain.ActorType
	ActorID     string
	Limit       int
	Offset      int
}

type ArtifactFilter struct {
	TaskID    string
	SessionID string
	Limit     int
	Offset    int
}
type AuditFilter struct {
	Actor     string
	Action    string
	RiskLevel string
	Limit     int
	Offset    int
}

type ProjectFilter struct {
	ParentID string
	Limit    int
	Offset   int
}

type ResourceFilter struct {
	ProjectID string
	Type      domain.ResourceType
	Limit     int
	Offset    int
}

type Store interface {
	CreateTask(ctx context.Context, task *domain.Task) error
	GetTask(ctx context.Context, id string) (*domain.Task, error)
	ListTasks(ctx context.Context, filter TaskFilter) ([]*domain.Task, error)
	UpdateTask(ctx context.Context, task *domain.Task) error
	UpdateTaskStatus(ctx context.Context, id string, status domain.TaskStatus) error
	DeleteTask(ctx context.Context, id string) error

	CreateTaskLink(ctx context.Context, link *domain.TaskLink) error
	GetTaskLink(ctx context.Context, id string) (*domain.TaskLink, error)
	ListTaskLinks(ctx context.Context, taskID string) ([]*domain.TaskLink, error)
	DeleteTaskLink(ctx context.Context, id string) error

	CreatePlan(ctx context.Context, plan *domain.Plan) error
	GetPlan(ctx context.Context, id string) (*domain.Plan, error)
	ListPlans(ctx context.Context, taskID string) ([]*domain.Plan, error)
	UpdatePlanStatus(ctx context.Context, id string, status domain.PlanStatus) error
	DeletePlan(ctx context.Context, id string) error

	CreateSession(ctx context.Context, session *domain.AgentSession) error
	GetSession(ctx context.Context, id string) (*domain.AgentSession, error)
	ListSessions(ctx context.Context, filter SessionFilter) ([]*domain.AgentSession, error)
	UpdateSession(ctx context.Context, session *domain.AgentSession) error
	UpdateSessionStatus(ctx context.Context, id string, status domain.SessionStatus) error
	DeleteSession(ctx context.Context, id string) error

	CreateApproval(ctx context.Context, approval *domain.Approval) error
	GetApproval(ctx context.Context, id string) (*domain.Approval, error)
	ListApprovals(ctx context.Context, filter ApprovalFilter) ([]*domain.Approval, error)
	UpdateApproval(ctx context.Context, approval *domain.Approval) error
	DeleteApproval(ctx context.Context, id string) error

	CreateArtifact(ctx context.Context, artifact *domain.Artifact) error
	GetArtifact(ctx context.Context, id string) (*domain.Artifact, error)
	ListArtifacts(ctx context.Context, filter ArtifactFilter) ([]*domain.Artifact, error)
	DeleteArtifact(ctx context.Context, id string) error

	AppendEvent(ctx context.Context, event *domain.Event) error
	ListEvents(ctx context.Context, filter EventFilter) ([]*domain.Event, error)
	GetLastEventHash(ctx context.Context) (string, error)
	VerifyEventIntegrity(ctx context.Context) error

	ListAuditRecords(ctx context.Context, filter AuditFilter) ([]*domain.AuditRecord, error)
	CreateAuditRecord(ctx context.Context, record *domain.AuditRecord) error

	CreateSecret(ctx context.Context, secret *domain.Secret) error
	GetSecret(ctx context.Context, id string, callerAgent, callerRunner string) (*domain.Secret, error)
	GetSecretMetadata(ctx context.Context, id string) (*domain.SecretMetadata, error)
	ListSecrets(ctx context.Context, workspaceID string) ([]*domain.SecretMetadata, error)
	RotateSecret(ctx context.Context, id string, encryptedValue []byte, nonce []byte) error
	DeleteSecret(ctx context.Context, id string) error

	CreateProject(ctx context.Context, project *domain.Project) error
	GetProject(ctx context.Context, id string) (*domain.Project, error)
	ListProjects(ctx context.Context, filter ProjectFilter) ([]*domain.Project, error)
	GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error)
	UpdateProject(ctx context.Context, project *domain.Project) error
	DeleteProject(ctx context.Context, id string) error

	CreateResource(ctx context.Context, resource *domain.ProjectResource) error
	GetResource(ctx context.Context, id string) (*domain.ProjectResource, error)
	ListResources(ctx context.Context, filter ResourceFilter) ([]*domain.ProjectResource, error)
	FindResourceByURI(ctx context.Context, resourceType domain.ResourceType, uri string) (*domain.ProjectResource, error)
	DeleteResource(ctx context.Context, id string) error

	SetProjectID(ctx context.Context, projectID string) error

	CreateConfigSource(ctx context.Context, source *domain.ConfigSource) error
	GetConfigSource(ctx context.Context, id string) (*domain.ConfigSource, error)
	ListConfigSources(ctx context.Context, projectID string) ([]*domain.ConfigSource, error)

	CreateConfigSnapshot(ctx context.Context, snapshot *domain.EffectiveConfigSnapshot) error
	GetConfigSnapshot(ctx context.Context, id string) (*domain.EffectiveConfigSnapshot, error)
	ListConfigSnapshots(ctx context.Context, projectID string) ([]*domain.EffectiveConfigSnapshot, error)

	CreateSessionInvocation(ctx context.Context, inv *domain.SessionInvocation) error
	GetSessionInvocation(ctx context.Context, id string) (*domain.SessionInvocation, error)
	ListSessionInvocations(ctx context.Context, sessionID string) ([]*domain.SessionInvocation, error)

	CreateSessionResult(ctx context.Context, result *domain.SessionResult) error
	GetSessionResult(ctx context.Context, id string) (*domain.SessionResult, error)
	ListSessionResults(ctx context.Context, sessionID string) ([]*domain.SessionResult, error)

	CreateStreamRecord(ctx context.Context, record *domain.StreamRecord) error
	ListStreamRecords(ctx context.Context, sessionID string, limit, offset int) ([]*domain.StreamRecord, error)

	Migrate(ctx context.Context) error
	Close() error
}
