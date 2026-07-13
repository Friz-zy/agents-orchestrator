package domain

import "time"

type TaskKind string

const (
	TaskKindIntake  TaskKind = "intake"
	TaskKindEpic    TaskKind = "epic"
	TaskKindStory   TaskKind = "story"
	TaskKindTask    TaskKind = "task"
	TaskKindSubtask TaskKind = "subtask"
)

func (k TaskKind) Valid() bool {
	switch k {
	case TaskKindIntake, TaskKindEpic, TaskKindStory, TaskKindTask, TaskKindSubtask:
		return true
	}
	return false
}

type TaskStatus string

const (
	TaskStatusTriage   TaskStatus = "triage"
	TaskStatusBacklog  TaskStatus = "backlog"
	TaskStatusReady    TaskStatus = "ready"
	TaskStatusRunning  TaskStatus = "running"
	TaskStatusBlocked  TaskStatus = "blocked"
	TaskStatusReview   TaskStatus = "review"
	TaskStatusDone     TaskStatus = "done"
	TaskStatusCanceled TaskStatus = "canceled"
)

func (s TaskStatus) Valid() bool {
	switch s {
	case TaskStatusTriage, TaskStatusBacklog, TaskStatusReady, TaskStatusRunning,
		TaskStatusBlocked, TaskStatusReview, TaskStatusDone, TaskStatusCanceled:
		return true
	}
	return false
}

func (s TaskStatus) IsTerminal() bool {
	return s == TaskStatusDone || s == TaskStatusCanceled
}

var taskTransitions = map[TaskStatus][]TaskStatus{
	TaskStatusTriage:  {TaskStatusBacklog, TaskStatusReady, TaskStatusCanceled},
	TaskStatusBacklog: {TaskStatusReady, TaskStatusCanceled},
	TaskStatusReady:   {TaskStatusRunning, TaskStatusCanceled},
	TaskStatusRunning: {TaskStatusBlocked, TaskStatusReview, TaskStatusDone, TaskStatusCanceled},
	TaskStatusBlocked: {TaskStatusReady, TaskStatusRunning, TaskStatusCanceled},
	TaskStatusReview:  {TaskStatusRunning, TaskStatusDone, TaskStatusCanceled},
}

func (s TaskStatus) CanTransitionTo(target TaskStatus) bool {
	allowed, ok := taskTransitions[s]
	if !ok {
		return false
	}
	for _, t := range allowed {
		if t == target {
			return true
		}
	}
	return false
}

type TaskSource string

const (
	TaskSourceCLI     TaskSource = "cli"
	TaskSourceAPI     TaskSource = "api"
	TaskSourcePM      TaskSource = "pm"
	TaskSourceAgent   TaskSource = "agent"
	TaskSourceWebhook TaskSource = "webhook"
)

func (s TaskSource) Valid() bool {
	switch s {
	case TaskSourceCLI, TaskSourceAPI, TaskSourcePM, TaskSourceAgent, TaskSourceWebhook:
		return true
	}
	return false
}

type TaskPriority string

const (
	TaskPriorityCritical TaskPriority = "critical"
	TaskPriorityHigh     TaskPriority = "high"
	TaskPriorityMedium   TaskPriority = "medium"
	TaskPriorityLow      TaskPriority = "low"
)

func (p TaskPriority) Valid() bool {
	switch p {
	case TaskPriorityCritical, TaskPriorityHigh, TaskPriorityMedium, TaskPriorityLow:
		return true
	}
	return false
}

type Task struct {
	ID                 string     `json:"id"`
	ProjectID          *string    `json:"project_id,omitempty"`
	Kind               TaskKind   `json:"kind"`
	Title              string     `json:"title"`
	Description        string     `json:"description,omitempty"`
	AcceptanceCriteria string     `json:"acceptance_criteria,omitempty"`
	Status             TaskStatus `json:"status"`
	ParentID           *string    `json:"parent_id,omitempty"`
	Source             TaskSource `json:"source"`
	OriginText         string     `json:"origin_text,omitempty"`
	Priority           TaskPriority `json:"priority,omitempty"`
	Labels             []string   `json:"labels,omitempty"`
	Assignee           string     `json:"assignee,omitempty"`
	CreatedBy          string     `json:"created_by"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type TaskLinkType string

const (
	TaskLinkParent      TaskLinkType = "parent"
	TaskLinkDependsOn   TaskLinkType = "depends_on"
	TaskLinkRelated     TaskLinkType = "related"
	TaskLinkBlocks      TaskLinkType = "blocks"
	TaskLinkSpawnedFrom TaskLinkType = "spawned_from"
	TaskLinkDuplicates  TaskLinkType = "duplicates"
)

func (t TaskLinkType) Valid() bool {
	switch t {
	case TaskLinkParent, TaskLinkDependsOn, TaskLinkRelated, TaskLinkBlocks, TaskLinkSpawnedFrom, TaskLinkDuplicates:
		return true
	}
	return false
}

type TaskLink struct {
	ID         string       `json:"id"`
	FromTaskID string       `json:"from_task_id"`
	ToTaskID   string       `json:"to_task_id"`
	Type       TaskLinkType `json:"type"`
	CreatedBy  string       `json:"created_by"`
	CreatedAt  time.Time    `json:"created_at"`
}

type PlanStatus string

const (
	PlanStatusProposed   PlanStatus = "proposed"
	PlanStatusAccepted   PlanStatus = "accepted"
	PlanStatusRejected   PlanStatus = "rejected"
	PlanStatusSuperseded PlanStatus = "superseded"
)

func (p PlanStatus) Valid() bool {
	switch p {
	case PlanStatusProposed, PlanStatusAccepted, PlanStatusRejected, PlanStatusSuperseded:
		return true
	}
	return false
}

func (p PlanStatus) IsTerminal() bool {
	return p == PlanStatusRejected || p == PlanStatusSuperseded
}

var planTransitions = map[PlanStatus][]PlanStatus{
	PlanStatusProposed:   {PlanStatusAccepted, PlanStatusRejected, PlanStatusSuperseded},
	PlanStatusAccepted:   {PlanStatusSuperseded},
	PlanStatusRejected:   {PlanStatusSuperseded},
	PlanStatusSuperseded: {},
}

func (s PlanStatus) CanTransitionTo(target PlanStatus) bool {
	allowed, ok := planTransitions[s]
	if !ok {
		return false
	}
	for _, t := range allowed {
		if t == target {
			return true
		}
	}
	return false
}

type Plan struct {
	ID        string     `json:"id"`
	ProjectID *string    `json:"project_id,omitempty"`
	TaskID    string     `json:"task_id"`
	Status    PlanStatus `json:"status"`
	Items     []string   `json:"items,omitempty"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
}

type SessionMode string

const (
	SessionModeInteractive SessionMode = "interactive"
	SessionModeAutonomous  SessionMode = "autonomous"
)

func (m SessionMode) Valid() bool {
	switch m {
	case SessionModeInteractive, SessionModeAutonomous:
		return true
	}
	return false
}

type SessionStatus string

const (
	SessionStatusQueued          SessionStatus = "queued"
	SessionStatusStarting        SessionStatus = "starting"
	SessionStatusRunning         SessionStatus = "running"
	SessionStatusWaitingForInput SessionStatus = "waiting_for_input"
	SessionStatusSucceeded       SessionStatus = "succeeded"
	SessionStatusFailed          SessionStatus = "failed"
	SessionStatusCanceled        SessionStatus = "canceled"
	SessionStatusTimedOut        SessionStatus = "timed_out"
)

func (s SessionStatus) Valid() bool {
	switch s {
	case SessionStatusQueued, SessionStatusStarting, SessionStatusRunning, SessionStatusWaitingForInput,
		SessionStatusSucceeded, SessionStatusFailed, SessionStatusCanceled, SessionStatusTimedOut:
		return true
	}
	return false
}

func (s SessionStatus) IsTerminal() bool {
	return s == SessionStatusSucceeded || s == SessionStatusFailed ||
		s == SessionStatusCanceled || s == SessionStatusTimedOut
}

var sessionTransitions = map[SessionStatus][]SessionStatus{
	SessionStatusQueued:          {SessionStatusStarting},
	SessionStatusStarting:        {SessionStatusRunning},
	SessionStatusRunning:         {SessionStatusWaitingForInput, SessionStatusSucceeded, SessionStatusFailed, SessionStatusCanceled, SessionStatusTimedOut},
	SessionStatusWaitingForInput: {SessionStatusRunning, SessionStatusCanceled, SessionStatusTimedOut},
}

func (s SessionStatus) CanTransitionTo(target SessionStatus) bool {
	allowed, ok := sessionTransitions[s]
	if !ok {
		return false
	}
	for _, t := range allowed {
		if t == target {
			return true
		}
	}
	return false
}

type AgentSession struct {
	ID                        string        `json:"id"`
	ProjectID                 *string       `json:"project_id,omitempty"`
	TaskID                    string        `json:"task_id"`
	ParentSessionID           *string       `json:"parent_session_id,omitempty"`
	AgentProfileRef           string        `json:"agent_profile_ref"`
	RunnerRef                 string        `json:"runner_ref"`
	Mode                      SessionMode   `json:"mode"`
	Status                    SessionStatus `json:"status"`
	Command                   string        `json:"command"`
	CWD                       string        `json:"cwd,omitempty"`
	LogRef                    string        `json:"log_ref,omitempty"`
	TranscriptRef             string        `json:"transcript_ref,omitempty"`
	ExitCode                  *int          `json:"exit_code,omitempty"`
	StartedAt                 *time.Time    `json:"started_at,omitempty"`
	EndedAt                   *time.Time    `json:"ended_at,omitempty"`
	CreatedBy                 string        `json:"created_by"`
	CreatedAt                 time.Time     `json:"created_at"`
	EffectiveConfigSnapshotID string        `json:"effective_config_snapshot_id,omitempty"`
	WorktreeRef               string        `json:"worktree_ref,omitempty"`
	ResultRef                 string        `json:"result_ref,omitempty"`
	RunnerPhase               string        `json:"runner_phase,omitempty"`
	AgentActivity             string        `json:"agent_activity,omitempty"`
	StatusDetail              string        `json:"status_detail,omitempty"`
}

// AgentProfile is config-file-based for v1 (no DB persistence), per ADR-002 non-goals.
type AgentProfile struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	CommandTemplate string      `json:"command_template"`
	DefaultMode     SessionMode `json:"default_mode"`
	Permissions     []string    `json:"permissions,omitempty"`
	SecretRefs      []string    `json:"secret_refs,omitempty"`
}

type RunnerType string

const (
	RunnerTypeShell       RunnerType = "shell"
	RunnerTypeTmux        RunnerType = "tmux"
	RunnerTypeDocker      RunnerType = "docker"
	RunnerTypeScion       RunnerType = "scion"
	RunnerTypeKubernetes  RunnerType = "kubernetes"
)

func (r RunnerType) Valid() bool {
	switch r {
	case RunnerTypeShell, RunnerTypeTmux, RunnerTypeDocker, RunnerTypeScion, RunnerTypeKubernetes:
		return true
	}
	return false
}

type RunnerCapability string

const (
	RunnerCapabilityTTY       RunnerCapability = "tty"
	RunnerCapabilityLogs      RunnerCapability = "logs"
	RunnerCapabilityCancel    RunnerCapability = "cancel"
	RunnerCapabilityArtifacts RunnerCapability = "artifacts"
	RunnerCapabilityWorktree  RunnerCapability = "worktree"
)

// Runner is config-file-based for v1 (no DB persistence), per ADR-002 non-goals: "Runner registry concern; config files and --agent flag cover v1".
type Runner struct {
	ID           string     `json:"id"`
	Type         RunnerType `json:"type"`
	Capabilities []string   `json:"capabilities,omitempty"`
	Config       string     `json:"config,omitempty"`
}

type ApprovalStatus string

const (
	ApprovalStatusPending  ApprovalStatus = "pending"
	ApprovalStatusApproved ApprovalStatus = "approved"
	ApprovalStatusRejected ApprovalStatus = "rejected"
	ApprovalStatusFeedback ApprovalStatus = "feedback"
)

func (s ApprovalStatus) Valid() bool {
	switch s {
	case ApprovalStatusPending, ApprovalStatusApproved, ApprovalStatusRejected, ApprovalStatusFeedback:
		return true
	}
	return false
}

var approvalTransitions = map[ApprovalStatus][]ApprovalStatus{
	ApprovalStatusPending: {ApprovalStatusApproved, ApprovalStatusRejected, ApprovalStatusFeedback},
}

func (s ApprovalStatus) CanTransitionTo(target ApprovalStatus) bool {
	allowed, ok := approvalTransitions[s]
	if !ok {
		return false
	}
	for _, t := range allowed {
		if t == target {
			return true
		}
	}
	return false
}

func (s ApprovalStatus) IsTerminal() bool {
	return s == ApprovalStatusApproved || s == ApprovalStatusRejected || s == ApprovalStatusFeedback
}

type Approval struct {
	ID             string         `json:"id"`
	ProjectID      *string        `json:"project_id,omitempty"`
	TaskID         *string        `json:"task_id,omitempty"`
	SessionID      *string        `json:"session_id,omitempty"`
	Status         ApprovalStatus `json:"status"`
	Comment        string         `json:"comment,omitempty"`
	FeedbackInput  string         `json:"feedback_input,omitempty"`
	Actor          string         `json:"actor,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	DecidedAt      *time.Time     `json:"decided_at,omitempty"`
}

type ArtifactType string

const (
	ArtifactTypePatch      ArtifactType = "patch"
	ArtifactTypeReport     ArtifactType = "report"
	ArtifactTypeSummary    ArtifactType = "summary"
	ArtifactTypeTestReport ArtifactType = "test_report"
	ArtifactTypePR         ArtifactType = "pr"
	ArtifactTypeFile       ArtifactType = "file"
)

func (a ArtifactType) Valid() bool {
	switch a {
	case ArtifactTypePatch, ArtifactTypeReport, ArtifactTypeSummary, ArtifactTypeTestReport, ArtifactTypePR, ArtifactTypeFile:
		return true
	}
	return false
}

type Artifact struct {
	ID          string       `json:"id"`
	ProjectID   *string      `json:"project_id,omitempty"`
	TaskID      *string      `json:"task_id,omitempty"`
	SessionID   *string      `json:"session_id,omitempty"`
	Type        ArtifactType `json:"type"`
	Name        string       `json:"name"`
	PathOrURI   string       `json:"path_or_uri"`
	CreatedBy   string       `json:"created_by"`
	CreatedAt   time.Time    `json:"created_at"`
}

type EventType string

const (
	EventTaskCreated       EventType = "task.created"
	EventTaskStatusChanged EventType = "task.status_changed"
	EventTaskLinked        EventType = "task.linked"
	EventPlanProposed      EventType = "plan.proposed"
	EventPlanAccepted      EventType = "plan.accepted"
	EventSessionStarted    EventType = "session.started"
	EventSessionCompleted  EventType = "session.completed"
	EventSessionFailed     EventType = "session.failed"
	EventSessionChildReq   EventType = "session.child_requested"
	EventApprovalRequested EventType = "approval.requested"
	EventApprovalApproved  EventType = "approval.approved"
	EventApprovalRejected  EventType = "approval.rejected"
	EventArtifactCreated   EventType = "artifact.created"
	EventPlanRejected      EventType = "plan.rejected"
	EventPlanSuperseded    EventType = "plan.superseded"
	EventSessionTimedOut   EventType = "session.timed_out"
	EventSessionReconciled EventType = "session.reconciled"
	EventAgentRequested    EventType = "agent.action.requested"
	EventAgentApplied      EventType = "agent.action.applied"
	EventAgentRejected     EventType = "agent.action.rejected"
)

func (e EventType) Valid() bool {
	switch e {
	case EventTaskCreated, EventTaskStatusChanged, EventTaskLinked, EventPlanProposed, EventPlanAccepted,
		EventSessionStarted, EventSessionCompleted, EventSessionFailed, EventSessionChildReq,
		EventApprovalRequested, EventApprovalApproved, EventApprovalRejected, EventArtifactCreated,
		EventPlanRejected, EventPlanSuperseded, EventSessionTimedOut, EventSessionReconciled,
		EventAgentRequested, EventAgentApplied, EventAgentRejected:
		return true
	}
	return false
}

type ActorType string

const (
	ActorTypeUser        ActorType = "user"
	ActorTypeAgent       ActorType = "agent"
	ActorTypeSystem      ActorType = "system"
	ActorTypeIntegration ActorType = "integration"
)

func (a ActorType) Valid() bool {
	switch a {
	case ActorTypeUser, ActorTypeAgent, ActorTypeSystem, ActorTypeIntegration:
		return true
	}
	return false
}

type Event struct {
	ID          string     `json:"id"`
	ProjectID   *string    `json:"project_id,omitempty"`
	Type        EventType  `json:"type"`
	SubjectType string     `json:"subject_type"`
	SubjectID   string     `json:"subject_id"`
	ActorType   ActorType  `json:"actor_type"`
	ActorID     string     `json:"actor_id"`
	OccurredAt  time.Time  `json:"occurred_at"`
	Payload     string     `json:"payload,omitempty"`
	PrevHash    string     `json:"prev_hash,omitempty"`
}

type AuditRecord struct {
	ID         string    `json:"id"`
	ProjectID  *string   `json:"project_id,omitempty"`
	EventID    string    `json:"event_id"`
	Actor      string    `json:"actor"`
	Action     string    `json:"action"`
	Target     string    `json:"target"`
	Authority  string    `json:"authority"`
	Result     string    `json:"result"`
	RiskLevel  string    `json:"risk_level"`
	CreatedAt  time.Time `json:"created_at"`
}

type Secret struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	EncryptedValue []byte     `json:"-"`
	Nonce          []byte     `json:"-"`
	WorkspaceID    string     `json:"workspace_id"`
	ProjectID      *string    `json:"project_id,omitempty"`
	AllowedAgents  []string   `json:"allowed_agents,omitempty"`
	AllowedRunners []string   `json:"allowed_runners,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RotatedAt      *time.Time `json:"rotated_at,omitempty"`
}

type SecretMetadata struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	WorkspaceID    string     `json:"workspace_id"`
	ProjectID      *string    `json:"project_id,omitempty"`
	AllowedAgents  []string   `json:"allowed_agents,omitempty"`
	AllowedRunners []string   `json:"allowed_runners,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RotatedAt      *time.Time `json:"rotated_at,omitempty"`
}

type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ParentID    *string   `json:"parent_id,omitempty"`
	Description string    `json:"description,omitempty"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ResourceType string

const (
	ResourceTypeGitRepo    ResourceType = "git_repo"
	ResourceTypeMCPServer  ResourceType = "mcp_server"
	ResourceTypeLocalDir   ResourceType = "local_dir"
	ResourceTypeDataSource ResourceType = "data_source"
)

func (r ResourceType) Valid() bool {
	switch r {
	case ResourceTypeGitRepo, ResourceTypeMCPServer, ResourceTypeLocalDir, ResourceTypeDataSource:
		return true
	}
	return false
}

type ProjectResource struct {
	ID        string       `json:"id"`
	ProjectID string       `json:"project_id"`
	Type      ResourceType `json:"type"`
	Name      string       `json:"name"`
	URI       string       `json:"uri"`
	Config    string       `json:"config,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
}

type ConfigSourceType string

const (
	ConfigSourceTypeFile    ConfigSourceType = "file"
	ConfigSourceTypeInline  ConfigSourceType = "inline"
	ConfigSourceTypeEnvVar  ConfigSourceType = "env_var"
	ConfigSourceTypeDefault ConfigSourceType = "default"
)

func (t ConfigSourceType) Valid() bool {
	switch t {
	case ConfigSourceTypeFile, ConfigSourceTypeInline, ConfigSourceTypeEnvVar, ConfigSourceTypeDefault:
		return true
	}
	return false
}

type ConfigValidationStatus string

const (
	ConfigValidationStatusPending ConfigValidationStatus = "pending"
	ConfigValidationStatusValid   ConfigValidationStatus = "valid"
	ConfigValidationStatusInvalid ConfigValidationStatus = "invalid"
)

func (s ConfigValidationStatus) Valid() bool {
	switch s {
	case ConfigValidationStatusPending, ConfigValidationStatusValid, ConfigValidationStatusInvalid:
		return true
	}
	return false
}

type ConfigSource struct {
	ID               string               `json:"id"`
	ProjectID        string               `json:"project_id"`
	SourceType       ConfigSourceType     `json:"source_type"`
	SourcePath       string               `json:"source_path"`
	ContentHash      string               `json:"content_hash"`
	ValidationStatus ConfigValidationStatus `json:"validation_status"`
	CreatedAt        time.Time            `json:"created_at"`
}

type EffectiveConfigSnapshot struct {
	ID             string    `json:"id"`
	ProjectID      string    `json:"project_id"`
	SourceIDs      string    `json:"source_ids"`
	ResolvedConfig string    `json:"resolved_config"`
	CreatedAt      time.Time `json:"created_at"`
}

type StreamType string

const (
	StreamTypeStdout      StreamType = "stdout"
	StreamTypeStderr      StreamType = "stderr"
	StreamTypeStdin       StreamType = "stdin"
	StreamTypePTY         StreamType = "pty"
	StreamTypeProtocol    StreamType = "protocol"
	StreamTypeDiagnostics StreamType = "diagnostics"
)

func (t StreamType) Valid() bool {
	switch t {
	case StreamTypeStdout, StreamTypeStderr, StreamTypeStdin, StreamTypePTY, StreamTypeProtocol, StreamTypeDiagnostics:
		return true
	}
	return false
}

type StreamRecord struct {
	ID              string     `json:"id"`
	SessionID       string     `json:"session_id"`
	ProjectID       string     `json:"project_id,omitempty"`
	StreamType      StreamType `json:"stream_type"`
	Sequence        int        `json:"sequence"`
	Content         string     `json:"content"`
	Redacted        bool       `json:"redacted"`
	ByteOffsetStart *int       `json:"byte_offset_start,omitempty"`
	ByteOffsetEnd   *int       `json:"byte_offset_end,omitempty"`
	LogRef          string     `json:"log_ref,omitempty"`
	Timestamp       time.Time  `json:"timestamp"`
}

type CollectorType string

const (
	CollectorTypeProtocolResult    CollectorType = "protocol_structured_result"
	CollectorTypeDirectAPI         CollectorType = "direct_api"
	CollectorTypePrivateResultFile CollectorType = "private_result_file"
	CollectorTypeExitCode          CollectorType = "exit_code"
	CollectorTypeLegacyStdout      CollectorType = "legacy_stdout_marker"
)

func (t CollectorType) Valid() bool {
	switch t {
	case CollectorTypeProtocolResult, CollectorTypeDirectAPI, CollectorTypePrivateResultFile, CollectorTypeExitCode, CollectorTypeLegacyStdout:
		return true
	}
	return false
}

type SessionResult struct {
	ID            string        `json:"id"`
	SessionID     string        `json:"session_id"`
	ProjectID     string        `json:"project_id"`
	CollectorType CollectorType `json:"collector_type"`
	Status        string        `json:"status"`
	Summary       string        `json:"summary,omitempty"`
	ResultData    string        `json:"result_data,omitempty"`
	ExitCode      *int          `json:"exit_code,omitempty"`
	StartedAt     *time.Time    `json:"started_at,omitempty"`
	EndedAt       *time.Time    `json:"ended_at,omitempty"`
	CreatedAt     time.Time     `json:"created_at"`
}

type SessionInvocation struct {
	ID                        string    `json:"id"`
	SessionID                 string    `json:"session_id"`
	ProjectID                 string    `json:"project_id"`
	RunnerID                  string    `json:"runner_id"`
	HarnessVersion            string    `json:"harness_version"`
	CLIProfileRef             string    `json:"cli_profile_ref"`
	AgentProfileRef           string    `json:"agent_profile_ref"`
	EffectiveConfigSnapshotID string    `json:"effective_config_snapshot_id,omitempty"`
	WorktreePath              string    `json:"worktree_path,omitempty"`
	WorktreeRef               string    `json:"worktree_ref,omitempty"`
	ResourceID                string    `json:"resource_id,omitempty"`
	BaseRef                   string    `json:"base_ref,omitempty"`
	CleanupStatus             string    `json:"cleanup_status,omitempty"`
	GeneratedConfigRefs       string    `json:"generated_config_refs,omitempty"`
	GeneratedConfigHashes     string    `json:"generated_config_hashes,omitempty"`
	CreatedAt                 time.Time `json:"created_at"`
}

const MaxParentDepth = 10
