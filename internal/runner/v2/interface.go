package v2

import (
	"context"
	"errors"
	"io"
	"time"
)

type SessionStatus struct {
	Phase    string
	Activity string
	Detail   string
}

// ReconcileResult is the outcome of reconciling a runner-managed session.
// Status is one of: running, completed, failed, unknown.
type ReconcileResult struct {
	Found    bool
	Status   string
	Phase    string
	Activity string
	Detail   string
}

// Reconcile status constants used by ReconcileResult.Status.
const (
	ReconcileStatusRunning   = "running"
	ReconcileStatusCompleted = "completed"
	ReconcileStatusFailed    = "failed"
	ReconcileStatusUnknown   = "unknown"
)

type Mount struct {
	Source   string
	Target   string
	ReadOnly bool
}

var ErrTTYNotSupported = errors.New("TTY not supported")

type RunnerType string

const (
	RunnerTypeShell      RunnerType = "shell"
	RunnerTypeTmux       RunnerType = "tmux"
	RunnerTypeDocker     RunnerType = "docker"
	RunnerTypeScion      RunnerType = "scion"
	RunnerTypeKubernetes RunnerType = "kubernetes"
)

// RunnerCapabilities describes what a runner supports.
// SupportsSecretsEnv, SupportsResultFile, SupportsToolInstall extend the 5-field ADR spec
// with plan extensions to support richer runner configurations.
type RunnerCapabilities struct {
	SupportsTTY         bool
	SupportsWorktree    bool
	SupportsPortForward bool
	SupportsReplay      bool
	SupportsSecretsEnv  bool
	SupportsResultFile  bool
	SupportsToolInstall bool
	SupportsLogs        bool
	SupportsCancel      bool
	SupportsAttach      bool
	MaxConcurrent       int
}

type StartRequest struct {
	SessionID string
	// Deprecated: RunID is a legacy runner-level identifier. Use SessionID instead.
	RunID string
	// Deprecated: StepID is a legacy workflow-step identifier.
	StepID string
	// Deprecated: WorkspaceID is a legacy workspace identifier. Use ProjectID instead.
	WorkspaceID string
	ProjectID   string
	Command     []string
	Image       string
	WorktreeRef string
	Env         map[string]string
	Mounts      []Mount
	Timeout     time.Duration
	CPULimit    string
	MemoryLimit string
	LogPath     string
	ResultPath  string
	Workdir     string
	// LogSink receives individual stdout/stderr lines before runner-owned log
	// persistence. A caller that supplies it is responsible for durable,
	// redacted storage; the shell runner does not retain a raw log file then.
	LogSink func(stream, line string) error
}

// StartRequestV2 is the post-Phase-3 request shape.
// Prefer this over StartRequest for new code.
type StartRequestV2 struct {
	SessionID   string
	ProjectID   string
	Command     []string
	Image       string
	WorktreeRef string
	Env         map[string]string
	ResultPath  string
	LogPath     string
	Workdir     string
}

type Session struct {
	ID          string
	RunnerType  RunnerType
	Status      SessionStatus
	PID         int
	ContainerID string
	PodName     string
	StartedAt   time.Time
	LogPath     string
}

type TTYConn interface {
	Read(p []byte) (n int, err error)
	Write(p []byte) (n int, err error)
	Resize(cols, rows uint16) error
	Close() error
}

type Runner interface {
	Type() RunnerType
	Capabilities() RunnerCapabilities
	Start(ctx context.Context, req *StartRequest) (*Session, error)
	// StartV2 launches a session with the v2 request shape.
	// Default implementation adapts StartRequestV2 to StartRequest.
	// Runners should implement this directly when possible.
	StartV2(ctx context.Context, req *StartRequestV2) (*Session, error)
	Status(ctx context.Context, sessionID string) (*SessionStatus, error)
	// Reconcile reconstructs the status of a session after a process restart.
	// It inspects in-memory state first, then falls back to persisted session
	// metadata (heartbeat, result file, PID, tmux session) on disk.
	Reconcile(ctx context.Context, sessionID string) (*ReconcileResult, error)
	Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error)
	Cancel(ctx context.Context, sessionID string, signal string) error
	Attach(ctx context.Context, sessionID string) (TTYConn, error)
	Cleanup(ctx context.Context, sessionID string) error
}

// StartWithV2 adapts a StartRequestV2 to a StartRequest and delegates to Start.
// Runners that do not implement StartV2 natively can use this as a fallback.
func StartWithV2(ctx context.Context, start Runner, req *StartRequestV2) (*Session, error) {
	v1 := &StartRequest{
		SessionID:   req.SessionID,
		ProjectID:   req.ProjectID,
		Command:     req.Command,
		Image:       req.Image,
		WorktreeRef: req.WorktreeRef,
		Env:         req.Env,
		LogPath:     req.LogPath,
		ResultPath:  req.ResultPath,
		Workdir:     req.Workdir,
	}
	return start.Start(ctx, v1)
}
