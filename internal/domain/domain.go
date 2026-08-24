// Package domain defines the v1 domain model: immutable types, state machines,
// and invariants (ADR-006, ADR-007). The domain layer has no filesystem, SQL,
// HTTP, or subprocess dependencies — it is pure transition and validation logic.
//
// Only the pure (non-filesystem) helpers of path/filepath are used here
// (IsAbs/Clean) to validate that a local resource URI is canonical-absolute.
// No path is ever read from disk inside this package.
//
// Model delta relative to superseded materials (ADR-007): Plan and TaskLink are
// removed; Task state backlog and Session state waiting_for_input are removed;
// Session states created and waiting_approval are introduced. This is a new
// v1 model with no migration or compatibility mapping.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ID is a typed identifier for all domain entities.
type ID string

// TaskStatus represents the lifecycle state of a durable work item.
type TaskStatus string

const (
	TaskStatusTriage   TaskStatus = "triage"
	TaskStatusReady    TaskStatus = "ready"
	TaskStatusRunning  TaskStatus = "running"
	TaskStatusReview   TaskStatus = "review"
	TaskStatusBlocked  TaskStatus = "blocked"
	TaskStatusDone     TaskStatus = "done"
	TaskStatusCanceled TaskStatus = "canceled"
)

// SessionStatus represents the lifecycle state of one execution attempt.
type SessionStatus string

const (
	SessionStatusCreated         SessionStatus = "created"
	SessionStatusWaitingApproval SessionStatus = "waiting_approval"
	SessionStatusQueued          SessionStatus = "queued"
	SessionStatusStarting        SessionStatus = "starting"
	SessionStatusRunning         SessionStatus = "running"
	SessionStatusSucceeded       SessionStatus = "succeeded"
	SessionStatusFailed          SessionStatus = "failed"
	SessionStatusTimedOut        SessionStatus = "timed_out"
	SessionStatusCanceled        SessionStatus = "canceled"
)

// ApprovalStatus represents a binding human decision gate.
type ApprovalStatus string

const (
	ApprovalStatusPending  ApprovalStatus = "pending"
	ApprovalStatusApproved ApprovalStatus = "approved"
	ApprovalStatusRejected ApprovalStatus = "rejected"
	ApprovalStatusFeedback ApprovalStatus = "feedback"
)

// RunnerType identifies a runner adapter. Phase 0 documents the contract;
// shell is the Phase-2 runner.
type RunnerType string

const (
	RunnerTypeShell     RunnerType = "shell"
	RunnerTypeTmux      RunnerType = "tmux"
	RunnerTypeContainer RunnerType = "container"
)

// Project is a namespace and resource/policy owner.
type Project struct {
	ID          ID
	Name        string
	Description string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     int // optimistic concurrency version
}

// ResourceType identifies the kind of resource attached to a project
// (ADR-005 concept, narrowed to the v1 contract). Phase 1 supports local and
// remote/git resources; non-git types are registered but not executed.
type ResourceType string

const (
	ResourceTypeLocalDir   ResourceType = "local_dir"
	ResourceTypeGitRepo    ResourceType = "git_repo"
	ResourceTypeMCP        ResourceType = "mcp_server"
	ResourceTypeDataSource ResourceType = "data_source"
)

// Resource is a project-owned reference whose URI is canonicalized at
// registration: an absolute local path or an explicit remote URI (ADR-009
// §Source Of Truth). Relative local paths are resolved by the application at
// registration time, never at execution time; this type stores only the
// canonical form.
type Resource struct {
	ID        ID
	ProjectID ID
	Type      ResourceType
	Name      string
	URI       string // canonical absolute local path or explicit remote URI
	CreatedAt time.Time
	Version   int
}

// Task is a durable user work item.
type Task struct {
	ID          ID
	ProjectID   ID
	Title       string
	Description string
	Status      TaskStatus
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     int
}

// Session is one execution attempt for a task.
type Session struct {
	ID            ID
	TaskID        ID
	ProjectID     ID
	RunnerType    RunnerType
	Status        SessionStatus
	PredecessorID *ID // set when this session is a retry of a prior attempt
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Version       int
	Runtime       *SessionRuntime
}

// SessionRuntime is private runner metadata persisted only to permit safe
// cancellation and restart reconciliation. It never contains environment values.
type SessionRuntime struct {
	PID          int
	ProcessGroup int
	// ProcessIdentity binds a runtime record to the process start identity, not
	// merely a recyclable PID. It is runner-private metadata, never argv/env.
	ProcessIdentity string
	WorktreePath    string
	// RunnerSession is a runner-private opaque handle, currently the tmux
	// session name. It contains neither argv nor environment values.
	RunnerSession string
}

// Approval is a binding gate for a task or session.
type Approval struct {
	ID        ID
	TaskID    *ID
	SessionID *ID
	Status    ApprovalStatus
	Actor     string
	Comment   string
	CreatedAt time.Time
	DecidedAt *time.Time
}

// ExecutionSnapshot is the immutable input and policy record for a session.
// Plaintext secrets never enter the snapshot; only SecretRef identifiers.
// ExecutionMode selects where a session's command runs (ADR-011).
//
//	isolated_worktree: a provisioned, owned git worktree below data_dir
//	                   (default; cleanup on completion/cancel).
//	current_worktree:  the canonical project resource directory itself. The
//	                   operator explicitly opts in per launch; no provisioning
//	                   and no cleanup ever touch that tree.
type ExecutionMode string

const (
	ExecutionModeIsolated ExecutionMode = "isolated_worktree"
	ExecutionModeCurrent  ExecutionMode = "current_worktree"
)

// NormalizeExecutionMode resolves the persisted/empty form to a concrete mode.
func NormalizeExecutionMode(m ExecutionMode) (ExecutionMode, error) {
	switch m {
	case "", ExecutionModeIsolated:
		return ExecutionModeIsolated, nil
	case ExecutionModeCurrent:
		return ExecutionModeCurrent, nil
	default:
		return "", fmt.Errorf("unknown execution mode %q", string(m))
	}
}

type ExecutionSnapshot struct {
	ID            ID
	SessionID     ID
	RunnerType    RunnerType
	SecretRefs    []SecretRef
	ResourceRef   string   // canonical absolute local path or explicit remote URI
	Command       []string // argv only; never a shell command string
	Environment   []string // explicit non-secret environment variable names only
	ArtifactPaths []string // explicit, relative artifact allowlist
	BaseRef       string
	Branch        string
	Policy        string
	ExecutionMode ExecutionMode     // empty means isolated_worktree (legacy rows)
	ToolMetadata  map[string]string // auxiliary tool facts (e.g. agentapi version/port); never secret material
	CreatedAt     time.Time
}

// HistoryBundle is an immutable, insert-only handoff record produced by
// `agents run --continue` (ADR-013). It carries only redacted, bounded source
// material: the successor request text and a bounded tail of the source
// session's already-redacted logs. Plaintext secrets, raw argv and raw
// environment are prohibited here by construction and by validation.
type HistoryBundle struct {
	ID              ID
	ProjectID       ID
	SourceSessionID ID
	TargetSessionID ID
	RequestText     string
	LogTail         string
	LogTailBytes    int
	ArtifactCount   int
	CreatedAt       time.Time
}

const (
	// MaxHistoryTailBytes is the hard cap for a bundle log tail regardless of
	// configuration.
	MaxHistoryTailBytes = 64 * 1024
	// DefaultHistoryTailBytes is the configured default tail size.
	DefaultHistoryTailBytes = 16 * 1024
)

// ValidateHistoryBundle enforces the redaction-adjacent bounds of ADR-013:
// non-empty identity fields, bounded tail size, and no NUL bytes anywhere
// user-visible. TargetSessionID is assigned at persist time and may be empty
// for a freshly built bundle; callers that persist MUST check it themselves.
func ValidateHistoryBundle(b HistoryBundle) error {
	if b.ID == "" || b.ProjectID == "" || b.SourceSessionID == "" {
		return ErrEmptyID
	}
	if strings.TrimSpace(b.RequestText) == "" {
		return errors.New("domain: history bundle request text is empty")
	}
	if len(b.LogTail) == 0 {
		return errors.New("domain: history bundle log tail is empty")
	}
	if len(b.LogTail) > MaxHistoryTailBytes || b.LogTailBytes > MaxHistoryTailBytes {
		return fmt.Errorf("domain: history bundle tail exceeds %d bytes", MaxHistoryTailBytes)
	}
	for _, s := range []string{b.RequestText, b.LogTail} {
		if strings.ContainsRune(s, '\x00') {
			return errors.New("domain: history bundle contains NUL")
		}
	}
	if b.LogTailBytes != len(b.LogTail) {
		return errors.New("domain: history bundle tail byte count mismatch")
	}
	return nil
}

// LogEntry is an immutable redacted log chunk. Offset is monotonic per session.
type LogEntry struct {
	SessionID ID
	Offset    int64
	Stream    string
	Data      string
}

// Artifact is metadata for a bounded, validated file reference.
type Artifact struct {
	ID        ID
	SessionID ID
	Name      string
	PathOrURI string
	SizeBytes int64
	SHA256    string
	Preview   string
	CreatedAt time.Time
}

// AuditEvent is an immutable security-relevant fact.
type AuditEvent struct {
	ID        ID
	ProjectID ID
	TaskID    *ID
	SessionID *ID
	Actor     string
	Action    string // e.g. "session.started", "approval.decided"
	Detail    string // redacted free-text context, never secrets
	Sequence  int64  // monotonic database sequence
	CreatedAt time.Time
}

// SecretRef is a reference only; resolved just before runner launch.
type SecretRef struct {
	ID    string // vault key identifier
	Scope string // project, session, etc.
}

// Error messages for invalid transitions.
var (
	errTaskInvalidTransition    = "invalid task transition: %s -> %s"
	errSessionInvalidTransition = "invalid session transition: %s -> %s"
)

// FormatTransitionError builds a descriptive error for an invalid transition.
func FormatTransitionError(entity, from, to string) error {
	return fmt.Errorf("invalid %s transition: %s -> %s", entity, from, to)
}
