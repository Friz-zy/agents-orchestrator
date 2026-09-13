// Package ports defines the interfaces consumed by the application layer
// (ADR-006). Ports belong to the application; adapters implement them.
// Dependencies point inward toward domain.
//
// Phase 1 implements the durable store ports (Reader, StateWriter, AuditWriter,
// AuditReader, Tx, Store) used by the project/task/session/audit use cases.
// The remaining interfaces (Runner, SecretVault, WorktreeProvisioner,
// LogStore) are Phase 2+ contract stubs; they carry no behavior beyond the
// type declaration so that the architecture boundary is explicit.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// Clock provides the current time. Abstracted so tests are deterministic.
type Clock interface {
	Now() time.Time
}

// IDGenerator produces typed domain identifiers.
type IDGenerator interface {
	New() (domain.ID, error)
}

// DataDirManager owns the secure data-directory layout (ADR-010).
// It creates the directory structure, the restrictive key file, and can read
// the generated configuration back.
type DataDirManager interface {
	// Ensure creates the data directory tree if it does not exist. It is
	// idempotent and must set restrictive permissions (0700 on directories).
	Ensure(ctx context.Context) error
	// EnsureKeyFile creates the restrictive key material file (0600) if it
	// does not exist and verifies permissions if it does.
	EnsureKeyFile() error
	// KeyPath returns the absolute path to the restrictive key file.
	KeyPath() string
	// ConfigPath returns the absolute path to the YAML config.
	ConfigPath() string
	// DBPath returns the absolute path to the SQLite database (Phase 1).
	DBPath() string
	// Root returns the absolute data directory root.
	Root() string
}

// ConfigWriter persists the generated YAML config and reads it back.
type ConfigWriter interface {
	WriteConfig(ctx context.Context, yaml []byte) error
	ReadConfig(ctx context.Context) ([]byte, error)
}

// PathCanonicalizer resolves a raw local path to its canonical absolute form at
// project registration (ADR-009: relative paths are resolved at registration,
// never at execution time). It is a port so the application does not touch the
// filesystem directly.
type PathCanonicalizer interface {
	// CanonicalLocalURI resolves raw to an absolute, cleaned local path.
	CanonicalLocalURI(raw string) (string, error)
}

// ExistingPathCanonicalizer is an optional extension used by launch discovery
// when a real directory must be resolved physically. Implementations that do
// not provide it retain the legacy lexical CanonicalLocalURI behavior.
type ExistingPathCanonicalizer interface {
	CanonicalExistingLocalURI(raw string) (string, error)
}

// Sentinel store errors. The application layer checks for these to produce
// explicit outcomes (e.g. a version conflict surfaced to the user).
var (
	// ErrNotFound is returned when an entity does not exist.
	ErrNotFound = errors.New("ports: not found")
	// ErrVersionConflict is returned by a CAS update when the row's current
	// version does not match the expected (fromVersion) value — proof that no
	// update was lost (ADR-009, plan 005 §5 Phase 1 exit criterion).
	ErrVersionConflict = errors.New("ports: version conflict")
	// ErrNotGitRepository distinguishes an ordinary non-Git workspace from an
	// inspector failure. Callers may explicitly opt into the managed local-dir
	// path only for this outcome.
	ErrNotGitRepository = errors.New("ports: not a git repository")
)

// Reader is the read surface, available both non-transactionally on Store and
// transactionally on Tx. Reads return ErrNotFound when the entity is absent.
type Reader interface {
	GetProject(ctx context.Context, id domain.ID) (domain.Project, error)
	ListProjects(ctx context.Context) ([]domain.Project, error)
	GetTask(ctx context.Context, id domain.ID) (domain.Task, error)
	GetSession(ctx context.Context, id domain.ID) (domain.Session, error)
	GetResource(ctx context.Context, id domain.ID) (domain.Resource, error)
	ListResources(ctx context.Context, projectID domain.ID) ([]domain.Resource, error)
	GetSnapshot(ctx context.Context, sessionID domain.ID) (domain.ExecutionSnapshot, error)
	GetApproval(ctx context.Context, id domain.ID) (domain.Approval, error)
	GetPendingApprovalForSession(ctx context.Context, sessionID domain.ID) (domain.Approval, error)
	ListApprovals(ctx context.Context, sessionID domain.ID) ([]domain.Approval, error)
	ListArtifacts(ctx context.Context, sessionID domain.ID) ([]domain.Artifact, error)
	ListActiveSessions(ctx context.Context) ([]domain.Session, error)
	// ListRecentSessions returns up to limit most-recently-created sessions,
	// newest first. When projectID is empty the listing spans all projects
	// (fast-run --continue global fallback).
	ListRecentSessions(ctx context.Context, projectID domain.ID, limit int) ([]domain.Session, error)
	// Proxy gateway client keys (Phase 5.2): only verifier hashes are stored.
	GetProxyClientKey(ctx context.Context, id string) (domain.ProxyClientKey, error)
	GetProxyClientKeyByHash(ctx context.Context, keyHash string) (domain.ProxyClientKey, error)
	ListProxyClientKeys(ctx context.Context) ([]domain.ProxyClientKey, error)
	// ListTasks returns up to limit most-recent tasks, newest first, optionally
	// scoped to one project (empty = all) — UI/list parity (Phase 5.x UI prep).
	ListTasks(ctx context.Context, projectID domain.ID, limit int) ([]domain.Task, error)
	// ListPendingApprovals returns open approval gates across all sessions.
	ListPendingApprovals(ctx context.Context, limit int) ([]domain.Approval, error)
	// SpentNano sums recorded usage cost for a principal (Phase 5.3 budgets).
	SpentNano(ctx context.Context, principal string) (int64, error)
	// ReservedNano sums open budget reservations for a principal so the
	// budget gate sees in-flight estimates atomically with recorded spend.
	ReservedNano(ctx context.Context, principal string) (int64, error)
	// Proxy usage/content views (Phase 5.4). Client scoping is enforced by
	// callers; the store only filters by principal when told to.
	ListProxyUsage(ctx context.Context, principal string, limit int) ([]domain.ProxyUsageRecord, error)
	CreateProxyContentRecord(ctx context.Context, r domain.ProxyContentRecord, createdAt time.Time) error
	GetProxyContentRecord(ctx context.Context, correlationID string) (domain.ProxyContentRecord, error)
}

// StateWriter mutates structured state. Update*Status methods use
// compare-and-set on fromVersion: they succeed only when the stored version
// equals fromVersion, atomically incrementing it; otherwise they return
// ErrVersionConflict. Mutations must run inside an Atomic transaction so the
// paired audit event commits or rolls back together (ADR-009 §Audit Integrity).
type StateWriter interface {
	CreateProject(ctx context.Context, p domain.Project) error
	CreateResource(ctx context.Context, r domain.Resource) error
	CreateTask(ctx context.Context, t domain.Task) error
	UpdateTaskStatus(ctx context.Context, id domain.ID, fromVersion int, to domain.TaskStatus, now time.Time) error
	CreateSession(ctx context.Context, s domain.Session) error
	UpdateSessionStatus(ctx context.Context, id domain.ID, fromVersion int, to domain.SessionStatus, now time.Time) error
	SetSessionRuntime(ctx context.Context, id domain.ID, fromVersion int, runtime domain.SessionRuntime, now time.Time) error
	ClearSessionRuntime(ctx context.Context, id domain.ID, fromVersion int, now time.Time) error
	CreateSnapshot(ctx context.Context, snap domain.ExecutionSnapshot) error
	CreateApproval(ctx context.Context, a domain.Approval) error
	UpdateApproval(ctx context.Context, id domain.ID, to domain.ApprovalStatus, actor, comment string, decidedAt time.Time) error
	CreateArtifact(ctx context.Context, a domain.Artifact) error
	// CreateHistoryBundle persists an immutable continuation handoff record
	// (ADR-013). Updates and deletes are rejected by database triggers.
	CreateHistoryBundle(ctx context.Context, b domain.HistoryBundle) error
	// CreateProxyClientKey stores a new gateway client credential record.
	CreateProxyClientKey(ctx context.Context, k domain.ProxyClientKey) error
	// RevokeProxyClientKey flips an active key to revoked with CAS semantics.
	RevokeProxyClientKey(ctx context.Context, id string, now time.Time) error
	// RecordProxyUsage appends one accounting row (append-only by convention).
	RecordProxyUsage(ctx context.Context, r domain.ProxyUsageRecord, createdAt time.Time) error
	// CreateBudgetReservation inserts one open estimate; the primary key makes
	// retries idempotent and enables exact release by correlation id.
	CreateBudgetReservation(ctx context.Context, correlationID, principal string, amountNano int64, createdAt time.Time) error
	// DeleteBudgetReservation releases a reservation (confirm or failure).
	DeleteBudgetReservation(ctx context.Context, correlationID string) error
	// CreateProxyContentRecord stores an already-redacted content pair when
	// operator-enabled retention demands it. Correlation id is unique.
	CreateProxyContentRecord(ctx context.Context, r domain.ProxyContentRecord, createdAt time.Time) error
}

// AuditWriter appends an immutable, hash-chained audit event inside the same
// transaction as the state mutation. It assigns the monotonic sequence and
// hash; the caller must not set them. The detail field must be redacted and
// must never contain secret material (ADR-008).
type AuditWriter interface {
	AppendAudit(ctx context.Context, e domain.AuditEvent) (domain.AuditEvent, error)
}

// AuditReader verifies and reads the append-only ledger (non-transactional).
type AuditReader interface {
	// VerifyAudit recomputes the hash chain over the whole ledger and returns a
	// non-nil error if any record was modified, removed or reordered offline.
	VerifyAudit(ctx context.Context) error
	// ReadAudit returns audit events for a project in monotonic sequence order.
	ReadAudit(ctx context.Context, projectID domain.ID) ([]domain.AuditEvent, error)
}

// Tx is the atomic transaction handle exposed inside Store.Atomic. Every read,
// mutation and audit append performed through it commits or rolls back as one
// unit (ADR-009: "state mutation and required audit event are one database
// transaction; failure rolls back both").
type Tx interface {
	Reader
	StateWriter
	AuditWriter
}

// Store is the authoritative SQLite-backed store (ADR-009). It owns both
// structured state and the append-only audit ledger. Reads are
// non-transactional; Atomic runs a function whose reads, mutations and audit
// appends commit together.
type Store interface {
	Reader
	AuditReader
	// Atomic runs fn inside a single database transaction, passing a Tx handle.
	// If fn returns an error the transaction is rolled back — both the state
	// mutation and any appended audit event are discarded.
	Atomic(ctx context.Context, fn func(tx Tx) error) error
	// Close releases the underlying database resources.
	Close() error
}

// Runner executes a session behind a runner port (ADR-008).
type Runner interface {
	Type() domain.RunnerType
	Run(ctx context.Context, request RunRequest) (RunResult, error)
	Cancel(ctx context.Context, runtime domain.SessionRuntime) error
	// IsRunning verifies the persisted process identity of a running session
	// during restart reconciliation.
	IsRunning(runtime domain.SessionRuntime) bool
}

// RunnerResolver returns the runner implementation for a session's runner
// type (ADR-014): profiles may select shell or tmux independently of the
// node default. Implementations must fail closed for unavailable types.
type RunnerResolver interface {
	RunnerFor(t domain.RunnerType) (Runner, error)
	// Default is the node-wide runner used when a launch does not name one.
	Default() Runner
}

// ContainerRuntimeContract exposes the effective, validated helper-runtime
// settings recorded with a container snapshot. It deliberately contains facts
// only; command construction remains private to the container adapter.
type ContainerRuntimeContract interface {
	Image() string
	NetworkMode() string
	UserNSMode() string
	AgentAPIPort() int
	AgentAPIHostPort() int
}

// ProfileRunnerResolver is an optional resolver extension for immutable
// per-profile runner settings such as container images. Existing resolvers
// remain valid and continue using RunnerFor.
type ProfileRunnerResolver interface {
	RunnerForProfile(profile string, runnerType domain.RunnerType) (Runner, error)
}

// ImageRunnerResolver is an optional immutable-snapshot extension. A retry may
// ask for the exact image recorded at the original launch; implementations
// must fail closed when that image is no longer materialized.
type ImageRunnerResolver interface {
	RunnerForImage(image string, runnerType domain.RunnerType) (Runner, error)
}

// TerminalAttacher is deliberately separate from Runner: only local tmux
// sessions expose a terminal and no HTTP/WebSocket transport exists in Phase 3.
type TerminalAttacher interface {
	Attach(ctx context.Context, runtime domain.SessionRuntime) error
}

// ApprovalAuthorizer reserves the authorization boundary for future multi-user
// transports. The Phase-3 local adapter accepts the configured local actor.
type ApprovalAuthorizer interface {
	AuthorizeApproval(ctx context.Context, actor string) error
}

type RunRequest struct {
	SessionID   domain.ID
	Argv        []string
	Dir         string
	Environment []string
	Timeout     time.Duration
	OnStarted   func(domain.SessionRuntime) error
	OnLog       func(stream string, data []byte) error
}

type RunResult struct {
	ExitCode int
	TimedOut bool
	Canceled bool
}

// ArtifactCollector archives only paths explicitly allowlisted in the immutable
// snapshot. Implementations must keep resolution inside the supplied worktree.
type ArtifactCollector interface {
	Collect(ctx context.Context, request ArtifactCollectRequest) ([]domain.Artifact, error)
}

type ArtifactCollectRequest struct {
	SessionID domain.ID
	Worktree  string
	Paths     []string
	Secrets   [][]byte // in-memory redaction material; never persisted by callers
}

// SecretVault stores encrypted secret values with versioned key identifiers
// (ADR-008). Phase 2 implements the vault.
type SecretVault interface {
	Put(ctx context.Context, ref domain.SecretRef, value []byte) error
	// ValidateNoSecretMaterial checks untrusted fields before they become
	// durable. It must not expose plaintext to the caller; Resolve remains the
	// only operation that returns a value for injection at spawn time.
	ValidateNoSecretMaterial(ctx context.Context, refs []domain.SecretRef, fields []string) error
	Resolve(ctx context.Context, ref domain.SecretRef) ([]byte, error)
	// List returns the stored secret references (scope and id only; never
	// values or key material). It backs administrative surfaces such as the
	// vault CLI.
	List(ctx context.Context) ([]domain.SecretRef, error)
}

// RunnerCompletion is implemented by runners that retain a safe terminal
// result after their supervisor exits. Tmux uses it during bootstrap
// reconciliation so a completed pane is not misclassified as a failed runner.
type RunnerCompletion interface {
	Completed(runtime domain.SessionRuntime) (RunResult, bool)
}

// WorkspaceInspector answers read-only questions about the operator's working
// directory for fast-run discovery (plans/006 Фаза 5). Implementations must
// treat repository-controlled output as untrusted and return only canonical
// absolute paths.
type WorkspaceInspector interface {
	// GitToplevel returns the canonical absolute root of the git repository
	// containing dir, or an error when dir is not inside a git work tree.
	GitToplevel(ctx context.Context, dir string) (string, error)
}

// WorktreeProvisioner provisions an isolated git worktree (ADR-006, ADR-008).
// Phase 2 implements the provisioner. It also validates operator-owned
// directories for current-worktree execution (ADR-011): validation must be
// symlink-safe and must never follow a swapped path component.
type WorktreeProvisioner interface {
	Provision(ctx context.Context, request WorktreeRequest) (string, error)
	Cleanup(ctx context.Context, path string) error
	// ValidateDir asserts that path is an existing, real directory usable as a
	// current-worktree execution root. Implementations fail closed on symlinks,
	// non-directories, or unreachable paths.
	ValidateDir(ctx context.Context, path string) error
}

type WorktreeRequest struct {
	Repository string
	BaseRef    string
	Branch     string
	SessionID  domain.ID
}

// LogStore persists redacted log chunks under data_dir (ADR-008).
// Phase 2 implements the streaming store.
type LogStore interface {
	Append(ctx context.Context, sessionID domain.ID, stream string, data []byte) error
	Read(ctx context.Context, sessionID domain.ID, after int64) ([]domain.LogEntry, error)
}
