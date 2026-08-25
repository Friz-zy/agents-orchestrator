package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// Compile-time interface checks: the Store and its tx handle satisfy the ports.
var (
	_ ports.Store = (*Store)(nil)
	_ ports.Tx    = (*txn)(nil)
)

// Store is the SQLite-backed ports.Store (ADR-009).
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the SQLite database at path and applies migrations.
// The connection uses WAL journaling, immediate transactions (so writers
// acquire the reserved lock upfront — required for the audit hash chain to be
// race-free under concurrency), a busy timeout, and enforced foreign keys.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := buildDSN(path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	// A modest pool is fine; _txlock=immediate serializes write transactions,
	// and reads use autocommit. Cap concurrency for the embedded single-node
	// case to keep lock contention bounded.
	db.SetMaxOpenConns(8)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: ping %s: %w", path, err)
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// buildDSN constructs the modernc.org/sqlite data-source name with pragmatic
// pragmas. Pragma values are URL-encoded where needed.
func buildDSN(path string) string {
	q := url.Values{}
	q.Add("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	return "file:" + path + "?" + q.Encode()
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB exposes the underlying *sql.DB for advanced/inspection use by tests.
func (s *Store) DB() *sql.DB { return s.db }

// Atomic runs fn inside a single database transaction. Because the connection
// uses _txlock=immediate, BEGIN acquires the reserved lock upfront: the
// read-last-hash → compute-hash → insert sequence in AppendAudit is safe under
// concurrency. If fn returns an error, both the state mutation and any appended
// audit event are rolled back (ADR-009 §Audit Integrity).
func (s *Store) Atomic(ctx context.Context, fn func(tx ports.Tx) error) error {
	dbtx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin tx: %w", err)
	}
	tx := &txn{db: dbtx}
	defer func() {
		if p := recover(); p != nil {
			_ = dbtx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = dbtx.Rollback()
		return err
	}
	if err := dbtx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit tx: %w", err)
	}
	return nil
}

// txn is the transactional handle bound to a *sql.Tx. It implements ports.Tx.
type txn struct {
	db *sql.Tx
}

// ---- Reader (non-tx on Store, tx-scoped on txn) ----

// GetProject loads a project by id.
func (s *Store) GetProject(ctx context.Context, id domain.ID) (domain.Project, error) {
	return getProjectRow(ctx, s.db, id)
}

// ListProjects returns all registered projects ordered by id.
func (s *Store) ListProjects(ctx context.Context) ([]domain.Project, error) {
	return listProjectRows(ctx, s.db)
}

// GetTask loads a task by id.
func (s *Store) GetTask(ctx context.Context, id domain.ID) (domain.Task, error) {
	return getTaskRow(ctx, s.db, id)
}

// GetSession loads a session by id.
func (s *Store) GetSession(ctx context.Context, id domain.ID) (domain.Session, error) {
	return getSessionRow(ctx, s.db, id)
}

// GetResource loads a resource by id.
func (s *Store) GetResource(ctx context.Context, id domain.ID) (domain.Resource, error) {
	return getResourceRow(ctx, s.db, id)
}

// ListResources returns all resources for a project.
func (s *Store) ListResources(ctx context.Context, projectID domain.ID) ([]domain.Resource, error) {
	return listResourcesQuery(ctx, s.db, projectID)
}

// GetSnapshot loads the execution snapshot for a session.
func (s *Store) GetSnapshot(ctx context.Context, sessionID domain.ID) (domain.ExecutionSnapshot, error) {
	return getSnapshotRow(ctx, s.db, sessionID)
}
func (s *Store) GetApproval(ctx context.Context, id domain.ID) (domain.Approval, error) {
	return getApprovalRow(ctx, s.db, id)
}
func (s *Store) GetPendingApprovalForSession(ctx context.Context, sessionID domain.ID) (domain.Approval, error) {
	return getPendingApprovalForSession(ctx, s.db, sessionID)
}
func (s *Store) ListApprovals(ctx context.Context, sessionID domain.ID) ([]domain.Approval, error) {
	return listApprovals(ctx, s.db, sessionID)
}
func (s *Store) ListArtifacts(ctx context.Context, sessionID domain.ID) ([]domain.Artifact, error) {
	return listArtifacts(ctx, s.db, sessionID)
}
func (s *Store) ListActiveSessions(ctx context.Context) ([]domain.Session, error) {
	return listActiveSessions(ctx, s.db)
}

// tx-scoped reads delegate to the same row helpers over the tx handle.
func (t *txn) GetProject(ctx context.Context, id domain.ID) (domain.Project, error) {
	return getProjectRow(ctx, t.db, id)
}
func (t *txn) ListProjects(ctx context.Context) ([]domain.Project, error) {
	return listProjectRows(ctx, t.db)
}
func (t *txn) GetTask(ctx context.Context, id domain.ID) (domain.Task, error) {
	return getTaskRow(ctx, t.db, id)
}
func (t *txn) GetSession(ctx context.Context, id domain.ID) (domain.Session, error) {
	return getSessionRow(ctx, t.db, id)
}
func (t *txn) GetResource(ctx context.Context, id domain.ID) (domain.Resource, error) {
	return getResourceRow(ctx, t.db, id)
}
func (t *txn) ListResources(ctx context.Context, projectID domain.ID) ([]domain.Resource, error) {
	return listResourcesQuery(ctx, t.db, projectID)
}
func (t *txn) GetSnapshot(ctx context.Context, sessionID domain.ID) (domain.ExecutionSnapshot, error) {
	return getSnapshotRow(ctx, t.db, sessionID)
}
func (t *txn) GetApproval(ctx context.Context, id domain.ID) (domain.Approval, error) {
	return getApprovalRow(ctx, t.db, id)
}
func (t *txn) GetPendingApprovalForSession(ctx context.Context, sessionID domain.ID) (domain.Approval, error) {
	return getPendingApprovalForSession(ctx, t.db, sessionID)
}
func (t *txn) ListApprovals(ctx context.Context, sessionID domain.ID) ([]domain.Approval, error) {
	return listApprovals(ctx, t.db, sessionID)
}
func (t *txn) ListArtifacts(ctx context.Context, sessionID domain.ID) ([]domain.Artifact, error) {
	return listArtifacts(ctx, t.db, sessionID)
}
func (t *txn) ListActiveSessions(ctx context.Context) ([]domain.Session, error) {
	return listActiveSessions(ctx, t.db)
}

// ---- StateWriter (tx-scoped) ----

func (t *txn) CreateProject(ctx context.Context, p domain.Project) error {
	_, err := t.db.ExecContext(ctx, `
INSERT INTO projects (id, name, description, created_by, created_at, updated_at, version)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(p.ID), p.Name, p.Description, p.CreatedBy,
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano), p.Version)
	if err != nil {
		return mapExecErr(err, "project")
	}
	return nil
}

func (t *txn) CreateResource(ctx context.Context, r domain.Resource) error {
	_, err := t.db.ExecContext(ctx, `
INSERT INTO resources (id, project_id, type, name, uri, created_at, version)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(r.ID), string(r.ProjectID), string(r.Type), r.Name, r.URI,
		r.CreatedAt.Format(time.RFC3339Nano), r.Version)
	if err != nil {
		return mapExecErr(err, "resource")
	}
	return nil
}

func (t *txn) CreateTask(ctx context.Context, task domain.Task) error {
	_, err := t.db.ExecContext(ctx, `
INSERT INTO tasks (id, project_id, title, description, status, created_by, created_at, updated_at, version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(task.ID), string(task.ProjectID), task.Title, task.Description,
		string(task.Status), task.CreatedBy,
		task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano), task.Version)
	if err != nil {
		return mapExecErr(err, "task")
	}
	return nil
}

// UpdateTaskStatus performs a compare-and-set update. It succeeds only when the
// stored version equals fromVersion, atomically advancing it; otherwise it
// returns ports.ErrVersionConflict (no lost update).
func (t *txn) UpdateTaskStatus(ctx context.Context, id domain.ID, fromVersion int, to domain.TaskStatus, now time.Time) error {
	res, err := t.db.ExecContext(ctx, `
UPDATE tasks SET status = ?, updated_at = ?, version = version + 1
WHERE id = ? AND version = ?`,
		string(to), now.Format(time.RFC3339Nano), string(id), fromVersion)
	if err != nil {
		return fmt.Errorf("sqlite: update task status: %w", err)
	}
	return checkCAS(ctx, t.db, res, "task", id)
}

func (t *txn) CreateSession(ctx context.Context, sess domain.Session) error {
	var pred any
	if sess.PredecessorID != nil {
		pred = string(*sess.PredecessorID)
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO sessions (id, task_id, project_id, runner_type, status, predecessor_id, created_by, created_at, updated_at, version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(sess.ID), string(sess.TaskID), string(sess.ProjectID), string(sess.RunnerType),
		string(sess.Status), pred, sess.CreatedBy,
		sess.CreatedAt.Format(time.RFC3339Nano), sess.UpdatedAt.Format(time.RFC3339Nano), sess.Version)
	if err != nil {
		return mapExecErr(err, "session")
	}
	return nil
}

// UpdateSessionStatus performs a compare-and-set update on session status.
func (t *txn) UpdateSessionStatus(ctx context.Context, id domain.ID, fromVersion int, to domain.SessionStatus, now time.Time) error {
	res, err := t.db.ExecContext(ctx, `
UPDATE sessions SET status = ?, updated_at = ?, version = version + 1
WHERE id = ? AND version = ?`,
		string(to), now.Format(time.RFC3339Nano), string(id), fromVersion)
	if err != nil {
		return fmt.Errorf("sqlite: update session status: %w", err)
	}
	return checkCAS(ctx, t.db, res, "session", id)
}

func (t *txn) SetSessionRuntime(ctx context.Context, id domain.ID, fromVersion int, runtime domain.SessionRuntime, now time.Time) error {
	res, err := t.db.ExecContext(ctx, `UPDATE sessions SET runtime_pid=?, runtime_pgid=?, runtime_identity=?, worktree_path=?, runtime_session=?, updated_at=?, version=version+1 WHERE id=? AND version=?`, runtime.PID, runtime.ProcessGroup, runtime.ProcessIdentity, runtime.WorktreePath, runtime.RunnerSession, now.Format(time.RFC3339Nano), string(id), fromVersion)
	if err != nil {
		return fmt.Errorf("sqlite: set session runtime: %w", err)
	}
	return checkCAS(ctx, t.db, res, "session", id)
}

func (t *txn) ClearSessionRuntime(ctx context.Context, id domain.ID, fromVersion int, now time.Time) error {
	res, err := t.db.ExecContext(ctx, `UPDATE sessions SET runtime_pid=0, runtime_pgid=0, runtime_identity='', worktree_path='', runtime_session='', updated_at=?, version=version+1 WHERE id=? AND version=?`, now.Format(time.RFC3339Nano), string(id), fromVersion)
	if err != nil {
		return fmt.Errorf("sqlite: clear session runtime: %w", err)
	}
	return checkCAS(ctx, t.db, res, "session", id)
}

func (t *txn) CreateSnapshot(ctx context.Context, snap domain.ExecutionSnapshot) error {
	refs, err := json.Marshal(snap.SecretRefs)
	if err != nil {
		return fmt.Errorf("sqlite: marshal secret refs: %w", err)
	}
	command, err := json.Marshal(snap.Command)
	if err != nil {
		return fmt.Errorf("sqlite: marshal command argv: %w", err)
	}
	env, err := json.Marshal(snap.Environment)
	if err != nil {
		return fmt.Errorf("sqlite: marshal environment names: %w", err)
	}
	artifacts, err := json.Marshal(snap.ArtifactPaths)
	if err != nil {
		return fmt.Errorf("sqlite: marshal artifact paths: %w", err)
	}
	toolMeta := "{}"
	if snap.ToolMetadata != nil {
		if err := validateToolMetadata(snap.ToolMetadata); err != nil {
			return fmt.Errorf("sqlite: %w", err)
		}
		b, err := json.Marshal(snap.ToolMetadata)
		if err != nil {
			return fmt.Errorf("sqlite: marshal tool metadata: %w", err)
		}
		toolMeta = string(b)
	}
	_, err = t.db.ExecContext(ctx, `
INSERT INTO snapshots (id, session_id, runner_type, resource_ref, secret_refs, command_argv, environment_names, base_ref, branch, policy_decision, artifact_paths, execution_mode, tool_metadata, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(snap.ID), string(snap.SessionID), string(snap.RunnerType),
		snap.ResourceRef, string(refs), string(command), string(env), snap.BaseRef, snap.Branch, snap.Policy, string(artifacts), string(snap.ExecutionMode), toolMeta, snap.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "snapshot")
	}
	return nil
}

func (t *txn) CreateApproval(ctx context.Context, a domain.Approval) error {
	var taskID, sessID, decidedAt any
	if a.TaskID != nil {
		taskID = string(*a.TaskID)
	}
	if a.SessionID != nil {
		sessID = string(*a.SessionID)
	}
	if a.DecidedAt != nil {
		decidedAt = a.DecidedAt.Format(time.RFC3339Nano)
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO approvals (id, task_id, session_id, status, actor, comment, created_at, decided_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		string(a.ID), taskID, sessID, string(a.Status), a.Actor, a.Comment,
		a.CreatedAt.Format(time.RFC3339Nano), decidedAt)
	if err != nil {
		return mapExecErr(err, "approval")
	}
	return nil
}

func (t *txn) UpdateApproval(ctx context.Context, id domain.ID, to domain.ApprovalStatus, actor, comment string, decidedAt time.Time) error {
	res, err := t.db.ExecContext(ctx, `UPDATE approvals SET status=?, actor=?, comment=?, decided_at=? WHERE id=? AND status='pending'`, string(to), actor, comment, decidedAt.Format(time.RFC3339Nano), string(id))
	if err != nil {
		return fmt.Errorf("sqlite: update approval: %w", err)
	}
	return checkCAS(ctx, t.db, res, "approval", id)
}

func (t *txn) CreateArtifact(ctx context.Context, a domain.Artifact) error {
	_, err := t.db.ExecContext(ctx, `INSERT INTO artifacts (id, session_id, name, path_or_uri, size_bytes, sha256, preview, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, string(a.ID), string(a.SessionID), a.Name, a.PathOrURI, a.SizeBytes, a.SHA256, a.Preview, a.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "artifact")
	}
	return nil
}

// checkCAS translates a CAS Exec result into a ports error. If zero rows were
// affected, it distinguishes "not found" from "stale version" by checking row
// existence so callers get ErrNotFound vs ErrVersionConflict appropriately.
func checkCAS(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, res sql.Result, entity string, id domain.ID) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: %s cas rows affected: %w", entity, err)
	}
	if n > 0 {
		return nil
	}
	// Distinguish not-found from stale-version.
	var dummy int
	switch err := q.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT 1 FROM %ss WHERE id = ?`, entity), string(id)).Scan(&dummy); {
	case errors.Is(err, sql.ErrNoRows):
		return ports.ErrNotFound
	case err != nil:
		return fmt.Errorf("sqlite: %s existence check: %w", entity, err)
	default:
		// Row exists but version did not match: a concurrent writer won.
		return ports.ErrVersionConflict
	}
}

// mapExecErr converts a driver error (e.g. UNIQUE/FK violation) into a clearer
// wrapped error without leaking secret material.
func mapExecErr(err error, entity string) error {
	return fmt.Errorf("sqlite: insert %s: %w", entity, err)
}

// ---- row helpers (shared by Store and txn) ----

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func getProjectRow(ctx context.Context, q queryer, id domain.ID) (domain.Project, error) {
	var p domain.Project
	var createdAt, updatedAt string
	err := q.QueryRowContext(ctx, `
SELECT id, name, description, created_by, created_at, updated_at, version
FROM projects WHERE id = ?`, string(id)).
		Scan(&p.ID, &p.Name, &p.Description, &p.CreatedBy, &createdAt, &updatedAt, &p.Version)
	if err != nil {
		return domain.Project{}, mapQueryErr(err, "project")
	}
	p.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return p, nil
}

func listProjectRows(ctx context.Context, q queryer) ([]domain.Project, error) {
	rows, err := q.QueryContext(ctx, `
SELECT id, name, description, created_by, created_at, updated_at, version
FROM projects ORDER BY id ASC`)
	if err != nil {
		return nil, mapQueryErr(err, "projects")
	}
	defer rows.Close()
	out := []domain.Project{}
	for rows.Next() {
		var p domain.Project
		var createdAt, updatedAt string
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.CreatedBy, &createdAt, &updatedAt, &p.Version); err != nil {
			return nil, mapQueryErr(err, "project")
		}
		p.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

func getTaskRow(ctx context.Context, q queryer, id domain.ID) (domain.Task, error) {
	var t domain.Task
	var createdAt, updatedAt string
	err := q.QueryRowContext(ctx, `
SELECT id, project_id, title, description, status, created_by, created_at, updated_at, version
FROM tasks WHERE id = ?`, string(id)).
		Scan(&t.ID, &t.ProjectID, &t.Title, &t.Description, &t.Status, &t.CreatedBy,
			&createdAt, &updatedAt, &t.Version)
	if err != nil {
		return domain.Task{}, mapQueryErr(err, "task")
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return t, nil
}

func getSessionRow(ctx context.Context, q queryer, id domain.ID) (domain.Session, error) {
	var s domain.Session
	var predecessor sql.NullString
	var createdAt, updatedAt string
	var pid, pgid int
	var identity, worktree, runnerSession string
	err := q.QueryRowContext(ctx, `
	  	SELECT id, task_id, project_id, runner_type, status, predecessor_id, created_by, created_at, updated_at, version, runtime_pid, runtime_pgid, runtime_identity, worktree_path, runtime_session
FROM sessions WHERE id = ?`, string(id)).
		Scan(&s.ID, &s.TaskID, &s.ProjectID, &s.RunnerType, &s.Status, &predecessor,
			&s.CreatedBy, &createdAt, &updatedAt, &s.Version, &pid, &pgid, &identity, &worktree, &runnerSession)
	if err != nil {
		return domain.Session{}, mapQueryErr(err, "session")
	}
	if predecessor.Valid && predecessor.String != "" {
		pid := domain.ID(predecessor.String)
		s.PredecessorID = &pid
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	if pid > 0 || pgid > 0 || worktree != "" || runnerSession != "" {
		s.Runtime = &domain.SessionRuntime{PID: pid, ProcessGroup: pgid, ProcessIdentity: identity, WorktreePath: worktree, RunnerSession: runnerSession}
	}
	return s, nil
}

func listActiveSessions(ctx context.Context, q queryer) ([]domain.Session, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM sessions WHERE status IN ('starting','running') ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list active sessions: %w", err)
	}
	defer rows.Close()
	var sessions []domain.Session
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan active session: %w", err)
		}
		s, err := getSessionRow(ctx, q, id)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

func getResourceRow(ctx context.Context, q queryer, id domain.ID) (domain.Resource, error) {
	var r domain.Resource
	var createdAt string
	err := q.QueryRowContext(ctx, `
SELECT id, project_id, type, name, uri, created_at, version
FROM resources WHERE id = ?`, string(id)).
		Scan(&r.ID, &r.ProjectID, &r.Type, &r.Name, &r.URI, &createdAt, &r.Version)
	if err != nil {
		return domain.Resource{}, mapQueryErr(err, "resource")
	}
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return r, nil
}

func listResourcesQuery(ctx context.Context, q queryer, projectID domain.ID) ([]domain.Resource, error) {
	rows, err := q.QueryContext(ctx, `
SELECT id, project_id, type, name, uri, created_at, version
FROM resources WHERE project_id = ? ORDER BY created_at ASC`, string(projectID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list resources: %w", err)
	}
	defer rows.Close()
	var out []domain.Resource
	for rows.Next() {
		var r domain.Resource
		var createdAt string
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.Type, &r.Name, &r.URI, &createdAt, &r.Version); err != nil {
			return nil, fmt.Errorf("sqlite: scan resource: %w", err)
		}
		r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

func getSnapshotRow(ctx context.Context, q queryer, sessionID domain.ID) (domain.ExecutionSnapshot, error) {
	var snap domain.ExecutionSnapshot
	var refs, command, environment, artifactPaths, executionMode, toolMetadata string
	var createdAt string
	err := q.QueryRowContext(ctx, `
SELECT id, session_id, runner_type, resource_ref, secret_refs, command_argv, environment_names, base_ref, branch, policy_decision, artifact_paths, execution_mode, tool_metadata, created_at
FROM snapshots WHERE session_id = ?`, string(sessionID)).
		Scan(&snap.ID, &snap.SessionID, &snap.RunnerType, &snap.ResourceRef, &refs, &command, &environment, &snap.BaseRef, &snap.Branch, &snap.Policy, &artifactPaths, &executionMode, &toolMetadata, &createdAt)
	if err != nil {
		return domain.ExecutionSnapshot{}, mapQueryErr(err, "snapshot")
	}
	// Legacy rows predate explicit modes; empty means isolated worktree.
	snap.ExecutionMode = domain.ExecutionMode(executionMode)
	if normalized, normErr := domain.NormalizeExecutionMode(snap.ExecutionMode); normErr == nil {
		snap.ExecutionMode = normalized
	}
	if strings.TrimSpace(toolMetadata) != "" {
		meta := map[string]string{}
		if err := json.Unmarshal([]byte(toolMetadata), &meta); err == nil {
			snap.ToolMetadata = meta
		}
	}
	if refs != "" {
		_ = json.Unmarshal([]byte(refs), &snap.SecretRefs)
	}
	_ = json.Unmarshal([]byte(command), &snap.Command)
	_ = json.Unmarshal([]byte(environment), &snap.Environment)
	_ = json.Unmarshal([]byte(artifactPaths), &snap.ArtifactPaths)
	snap.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return snap, nil
}

func getApprovalRow(ctx context.Context, q queryer, id domain.ID) (domain.Approval, error) {
	return scanApproval(q.QueryRowContext(ctx, `SELECT id, task_id, session_id, status, actor, comment, created_at, decided_at FROM approvals WHERE id=?`, string(id)))
}

func getPendingApprovalForSession(ctx context.Context, q queryer, sessionID domain.ID) (domain.Approval, error) {
	return scanApproval(q.QueryRowContext(ctx, `SELECT id, task_id, session_id, status, actor, comment, created_at, decided_at FROM approvals WHERE session_id=? AND status='pending' ORDER BY created_at DESC LIMIT 1`, string(sessionID)))
}

func scanApproval(row *sql.Row) (domain.Approval, error) {
	var a domain.Approval
	var taskID, sessionID, decidedAt sql.NullString
	var createdAt string
	if err := row.Scan(&a.ID, &taskID, &sessionID, &a.Status, &a.Actor, &a.Comment, &createdAt, &decidedAt); err != nil {
		return domain.Approval{}, mapQueryErr(err, "approval")
	}
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	if taskID.Valid {
		v := domain.ID(taskID.String)
		a.TaskID = &v
	}
	if sessionID.Valid {
		v := domain.ID(sessionID.String)
		a.SessionID = &v
	}
	if decidedAt.Valid {
		v, _ := time.Parse(time.RFC3339Nano, decidedAt.String)
		a.DecidedAt = &v
	}
	return a, nil
}

func listApprovals(ctx context.Context, q queryer, sessionID domain.ID) ([]domain.Approval, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM approvals WHERE session_id=? ORDER BY created_at`, string(sessionID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list approvals: %w", err)
	}
	defer rows.Close()
	var out []domain.Approval
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		a, err := getApprovalRow(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func listArtifacts(ctx context.Context, q queryer, sessionID domain.ID) ([]domain.Artifact, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, session_id, name, path_or_uri, size_bytes, sha256, preview, created_at FROM artifacts WHERE session_id=? ORDER BY created_at`, string(sessionID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list artifacts: %w", err)
	}
	defer rows.Close()
	var out []domain.Artifact
	for rows.Next() {
		var a domain.Artifact
		var createdAt string
		if err := rows.Scan(&a.ID, &a.SessionID, &a.Name, &a.PathOrURI, &a.SizeBytes, &a.SHA256, &a.Preview, &createdAt); err != nil {
			return nil, fmt.Errorf("sqlite: scan artifact: %w", err)
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, a)
	}
	return out, rows.Err()
}

// mapQueryErr converts a scan error into ports.ErrNotFound when appropriate.
func mapQueryErr(err error, entity string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ErrNotFound
	}
	return fmt.Errorf("sqlite: read %s: %w", entity, err)
}

// validateToolMetadata bounds the auxiliary tool facts persisted with a
// snapshot: small, non-secret key/value pairs only.
func validateToolMetadata(meta map[string]string) error {
	const maxEntries = 16
	const maxValueLen = 512
	if len(meta) > maxEntries {
		return fmt.Errorf("tool metadata exceeds %d entries", maxEntries)
	}
	for k, v := range meta {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "\x00") {
			return fmt.Errorf("tool metadata has an empty or NUL-bearing key")
		}
		if strings.ContainsRune(v, '\x00') || len(v) > maxValueLen {
			return fmt.Errorf("tool metadata value for %q is empty-bearing NUL or too long", k)
		}
	}
	return nil
}

// listRecentSessions returns up to limit newest sessions (any status), newest
// first, optionally scoped to one project. Empty projectID spans all projects.
func listRecentSessions(ctx context.Context, q queryer, projectID domain.ID, limit int) ([]domain.Session, error) {
	if limit <= 0 {
		limit = 1
	}
	var rows *sql.Rows
	var err error
	if projectID == "" {
		rows, err = q.QueryContext(ctx,
			`SELECT id FROM sessions ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT id FROM sessions WHERE project_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
			string(projectID), limit)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: list recent sessions: %w", err)
	}
	defer rows.Close()
	out := []domain.Session{}
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan session id: %w", err)
		}
		s, err := getSessionRow(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (s *Store) ListRecentSessions(ctx context.Context, projectID domain.ID, limit int) ([]domain.Session, error) {
	return listRecentSessions(ctx, s.db, projectID, limit)
}

func (t *txn) ListRecentSessions(ctx context.Context, projectID domain.ID, limit int) ([]domain.Session, error) {
	return listRecentSessions(ctx, t.db, projectID, limit)
}

// CreateHistoryBundle inserts the immutable handoff record. Updates and
// deletes are rejected by database triggers; this method is insert-only.
func (t *txn) CreateHistoryBundle(ctx context.Context, b domain.HistoryBundle) error {
	if err := domain.ValidateHistoryBundle(b); err != nil {
		return mapExecErr(fmt.Errorf("invalid history bundle: %w", err), "history bundle")
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO history_bundles (id, project_id, source_session_id, target_session_id, request_text, log_tail, log_tail_bytes, artifact_count, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(b.ID), string(b.ProjectID), string(b.SourceSessionID), string(b.TargetSessionID),
		b.RequestText, b.LogTail, b.LogTailBytes, b.ArtifactCount, b.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "history bundle")
	}
	return nil
}

func proxyKeyRow(ctx context.Context, q queryer, id string) (domain.ProxyClientKey, error) {
	var k domain.ProxyClientKey
	var projectScope, revokedAt sql.NullString
	err := q.QueryRowContext(ctx, `
SELECT id, principal, key_hash, prefix, aliases, COALESCE(project_scope,''), rate_per_min, budget_nano, role, status, created_at, COALESCE(revoked_at,'')
FROM proxy_client_keys WHERE id = ?`, id).
		Scan(&k.ID, &k.Principal, &k.KeyHash, &k.Prefix, &k.Aliases, &projectScope,
			&k.RatePerMin, &k.BudgetNano, &k.Role, &k.Status, &k.CreatedAt, &revokedAt)
	if err != nil {
		return domain.ProxyClientKey{}, mapQueryErr(err, "proxy client key")
	}
	k.ProjectScope = projectScope.String
	k.RevokedAt = revokedAt.String
	return k, nil
}

// GetProxyClientKey loads one gateway client credential record by id.
func (s *Store) GetProxyClientKey(ctx context.Context, id string) (domain.ProxyClientKey, error) {
	return proxyKeyRow(ctx, s.db, id)
}
func (t *txn) GetProxyClientKey(ctx context.Context, id string) (domain.ProxyClientKey, error) {
	return proxyKeyRow(ctx, t.db, id)
}

// GetProxyClientKeyByHash resolves the verifier hash to its record. Unknown
// hashes return ErrNotFound without distinguishing details.
func (s *Store) GetProxyClientKeyByHash(ctx context.Context, keyHash string) (domain.ProxyClientKey, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM proxy_client_keys WHERE key_hash = ?`, keyHash).Scan(&id)
	if err != nil {
		return domain.ProxyClientKey{}, mapQueryErr(err, "proxy client key")
	}
	return proxyKeyRow(ctx, s.db, id)
}

// ListProxyClientKeys returns every record ordered by creation time.
func (s *Store) ListProxyClientKeys(ctx context.Context) ([]domain.ProxyClientKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM proxy_client_keys ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list proxy keys: %w", err)
	}
	defer rows.Close()
	out := []domain.ProxyClientKey{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan proxy key: %w", err)
		}
		k, err := proxyKeyRow(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (t *txn) ListProxyClientKeys(ctx context.Context) ([]domain.ProxyClientKey, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT id FROM proxy_client_keys ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list proxy keys: %w", err)
	}
	defer rows.Close()
	out := []domain.ProxyClientKey{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan proxy key: %w", err)
		}
		k, err := proxyKeyRow(ctx, t.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// GetProxyClientKeyByHash resolves a verifier hash to its record within a
// transaction.
func (t *txn) GetProxyClientKeyByHash(ctx context.Context, keyHash string) (domain.ProxyClientKey, error) {
	var id string
	err := t.db.QueryRowContext(ctx, `SELECT id FROM proxy_client_keys WHERE key_hash = ?`, keyHash).Scan(&id)
	if err != nil {
		return domain.ProxyClientKey{}, mapQueryErr(err, "proxy client key")
	}
	return proxyKeyRow(ctx, t.db, id)
}

func (t *txn) CreateProxyClientKey(ctx context.Context, k domain.ProxyClientKey) error {
	if err := domain.ValidateProxyClientKey(k); err != nil {
		return mapExecErr(fmt.Errorf("invalid proxy client key: %w", err), "proxy client key")
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO proxy_client_keys (id, principal, key_hash, prefix, aliases, project_scope, rate_per_min, budget_nano, role, status, created_at, revoked_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Principal, k.KeyHash, k.Prefix, k.Aliases, k.ProjectScope,
		k.RatePerMin, k.BudgetNano, k.Role, k.Status, k.CreatedAt, k.RevokedAt)
	if err != nil {
		return mapExecErr(err, "proxy client key")
	}
	return nil
}

// SpentNano sums recorded usage cost for one principal. Unpriced attempts
// contribute zero until pricing lands (ADR-016 note in ROADMAP Phase 5.3).
func (s *Store) SpentNano(ctx context.Context, principal string) (int64, error) {
	var spent int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(cost_nano),0) FROM proxy_usage WHERE principal = ?`, principal).Scan(&spent)
	if err != nil {
		return 0, fmt.Errorf("sqlite: sum proxy usage: %w", err)
	}
	return spent, nil
}

func (t *txn) SpentNano(ctx context.Context, principal string) (int64, error) {
	var spent int64
	err := t.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(cost_nano),0) FROM proxy_usage WHERE principal = ?`, principal).Scan(&spent)
	if err != nil {
		return 0, fmt.Errorf("sqlite: sum proxy usage: %w", err)
	}
	return spent, nil
}

// RecordProxyUsage appends one accounting row. Validation mirrors the domain
// invariant set so nothing unpriced-and-unmarked or NUL-bearing persists.
func (t *txn) RecordProxyUsage(ctx context.Context, r domain.ProxyUsageRecord, createdAt time.Time) error {
	if err := domain.ValidateProxyUsageRecord(r); err != nil {
		return mapExecErr(fmt.Errorf("invalid proxy usage: %w", err), "proxy usage")
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO proxy_usage (correlation_id, principal, provider, model, alias, status, input_tokens, output_tokens, cached_tokens, latency_ms, cost_nano, cost_estimated, attempt, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.CorrelationID, r.ClientPrincipal, r.Provider, r.Model, r.Alias, r.Status,
		r.InputTokens, r.OutputTokens, r.CachedTokens, r.LatencyMillis,
		r.CostEstimateNano, boolToInt(r.CostEstimated), r.RetryAttempt,
		createdAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "proxy usage")
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// RevokeProxyClientKey flips an ACTIVE key to revoked; the update is a no-op
// CAS on status so double-revocation stays idempotent and audited once.
func (t *txn) RevokeProxyClientKey(ctx context.Context, id string, now time.Time) error {
	res, err := t.db.ExecContext(ctx, `
UPDATE proxy_client_keys SET status='revoked', revoked_at=? WHERE id=? AND status='active'`,
		now.Format(time.RFC3339Nano), id)
	if err != nil {
		return mapExecErr(err, "revoke proxy client key")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return mapExecErr(ports.ErrNotFound, "proxy client key")
	}
	return nil
}

// listUsageRows scans up to limit usage rows, newest first, optionally scoped
// to one principal (empty = all, for the administrator view).
func listUsageRows(ctx context.Context, q queryer, principal string, limit int) ([]domain.ProxyUsageRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if principal == "" {
		rows, err = q.QueryContext(ctx, `
SELECT correlation_id, principal, provider, model, alias, status, input_tokens, output_tokens,
       cached_tokens, latency_ms, cost_nano, cost_estimated, attempt, created_at
FROM proxy_usage ORDER BY seq DESC LIMIT ?`, limit)
	} else {
		rows, err = q.QueryContext(ctx, `
SELECT correlation_id, principal, provider, model, alias, status, input_tokens, output_tokens,
       cached_tokens, latency_ms, cost_nano, cost_estimated, attempt, created_at
FROM proxy_usage WHERE principal = ? ORDER BY seq DESC LIMIT ?`, principal, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: list proxy usage: %w", err)
	}
	defer rows.Close()
	out := []domain.ProxyUsageRecord{}
	for rows.Next() {
		var r domain.ProxyUsageRecord
		var estimated int
		var createdAt string
		if err := rows.Scan(&r.CorrelationID, &r.ClientPrincipal, &r.Provider, &r.Model,
			&r.Alias, &r.Status, &r.InputTokens, &r.OutputTokens, &r.CachedTokens,
			&r.LatencyMillis, &r.CostEstimateNano, &estimated, &r.RetryAttempt, &createdAt); err != nil {
			return nil, fmt.Errorf("sqlite: scan proxy usage: %w", err)
		}
		r.CostEstimated = estimated == 1
		r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListProxyUsage returns recent usage records; empty principal spans all.
func (s *Store) ListProxyUsage(ctx context.Context, principal string, limit int) ([]domain.ProxyUsageRecord, error) {
	return listUsageRows(ctx, s.db, principal, limit)
}

func (t *txn) ListProxyUsage(ctx context.Context, principal string, limit int) ([]domain.ProxyUsageRecord, error) {
	return listUsageRows(ctx, t.db, principal, limit)
}

// CreateProxyContentRecord stores one already-redacted content pair. The
// unique correlation id makes retries idempotent at the schema level.
// GetProxyContentRecord loads one retained pair by correlation id.
func (s *Store) GetProxyContentRecord(ctx context.Context, correlationID string) (domain.ProxyContentRecord, error) {
	var r domain.ProxyContentRecord
	var createdAt string
	err := s.db.QueryRowContext(ctx, `
SELECT correlation_id, principal, provider, model, COALESCE(alias,''), request_text, response_text, created_at
FROM proxy_records WHERE correlation_id = ?`, correlationID).
		Scan(&r.CorrelationID, &r.Principal, &r.Provider, &r.Model, &r.Alias,
			&r.RequestText, &r.ResponseText, &createdAt)
	if err != nil {
		return domain.ProxyContentRecord{}, mapQueryErr(err, "proxy content record")
	}
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return r, nil
}

// CreateProxyContentRecord stores one already-redacted content pair via a
// transaction; correlation id is unique so retries are idempotent.
func (s *Store) CreateProxyContentRecord(ctx context.Context, r domain.ProxyContentRecord, createdAt time.Time) error {
	return s.Atomic(ctx, func(tx ports.Tx) error {
		return tx.CreateProxyContentRecord(ctx, r, createdAt)
	})
}

func (t *txn) GetProxyContentRecord(ctx context.Context, correlationID string) (domain.ProxyContentRecord, error) {
	var r domain.ProxyContentRecord
	var createdAt string
	err := t.db.QueryRowContext(ctx, `
SELECT correlation_id, principal, provider, model, COALESCE(alias,''), request_text, response_text, created_at
FROM proxy_records WHERE correlation_id = ?`, correlationID).
		Scan(&r.CorrelationID, &r.Principal, &r.Provider, &r.Model, &r.Alias,
			&r.RequestText, &r.ResponseText, &createdAt)
	if err != nil {
		return domain.ProxyContentRecord{}, mapQueryErr(err, "proxy content record")
	}
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return r, nil
}

// CreateProxyContentRecord persists one already-redacted content pair inside
// the transaction.
func (t *txn) CreateProxyContentRecord(ctx context.Context, r domain.ProxyContentRecord, createdAt time.Time) error {
	if err := domain.ValidateProxyContentRecord(r); err != nil {
		return mapExecErr(fmt.Errorf("invalid proxy content record: %w", err), "proxy content record")
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO proxy_records (correlation_id, principal, provider, model, alias, request_text, response_text, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(correlation_id) DO NOTHING`,
		r.CorrelationID, r.Principal, r.Provider, r.Model, r.Alias,
		r.RequestText, r.ResponseText, createdAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "proxy content record")
	}
	return nil
}

// ReservedNano sums open reservations for a principal.
func reservedNanoRow(ctx context.Context, q queryer, principal string) (int64, error) {
	var sum int64
	err := q.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(amount_nano),0) FROM proxy_budget_reservations WHERE principal = ?`,
		principal).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("sqlite: sum reservations: %w", err)
	}
	return sum, nil
}

func (s *Store) ReservedNano(ctx context.Context, principal string) (int64, error) {
	return reservedNanoRow(ctx, s.db, principal)
}
func (t *txn) ReservedNano(ctx context.Context, principal string) (int64, error) {
	return reservedNanoRow(ctx, t.db, principal)
}

// CreateBudgetReservation opens one estimate inside the caller's transaction;
// combined with SpentNano under the same write lock this gives single-node
// atomicity for the budget gate.
func (t *txn) CreateBudgetReservation(ctx context.Context, correlationID, principal string, amountNano int64, createdAt time.Time) error {
	if amountNano < 0 {
		return mapExecErr(fmt.Errorf("negative reservation"), "budget reservation")
	}
	_, err := t.db.ExecContext(ctx, `
INSERT INTO proxy_budget_reservations (correlation_id, principal, amount_nano, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(correlation_id) DO NOTHING`,
		correlationID, principal, amountNano, createdAt.Format(time.RFC3339Nano))
	if err != nil {
		return mapExecErr(err, "budget reservation")
	}
	return nil
}

// DeleteBudgetReservation releases a reservation; missing rows are fine
// (idempotent confirm/release).
func (t *txn) DeleteBudgetReservation(ctx context.Context, correlationID string) error {
	if _, err := t.db.ExecContext(ctx,
		`DELETE FROM proxy_budget_reservations WHERE correlation_id = ?`, correlationID); err != nil {
		return mapExecErr(err, "delete budget reservation")
	}
	return nil
}

// listTaskRows returns up to limit newest tasks, newest first, optionally
// scoped to one project (UI/list parity).
func listTaskRows(ctx context.Context, q queryer, projectID domain.ID, limit int) ([]domain.Task, error) {
	if limit <= 0 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if projectID == "" {
		rows, err = q.QueryContext(ctx,
			`SELECT id FROM tasks ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT id FROM tasks WHERE project_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
			string(projectID), limit)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: list tasks: %w", err)
	}
	defer rows.Close()
	out := []domain.Task{}
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan task id: %w", err)
		}
		tk, err := getTaskRow(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, tk)
	}
	return out, rows.Err()
}

func (s *Store) ListTasks(ctx context.Context, projectID domain.ID, limit int) ([]domain.Task, error) {
	return listTaskRows(ctx, s.db, projectID, limit)
}
func (t *txn) ListTasks(ctx context.Context, projectID domain.ID, limit int) ([]domain.Task, error) {
	return listTaskRows(ctx, t.db, projectID, limit)
}

// listPendingApprovals returns open gates across all sessions, oldest first.
func listPendingApprovals(ctx context.Context, q queryer, limit int) ([]domain.Approval, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := q.QueryContext(ctx, `
SELECT id FROM approvals WHERE status = 'pending'
ORDER BY created_at ASC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list pending approvals: %w", err)
	}
	defer rows.Close()
	out := []domain.Approval{}
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan approval id: %w", err)
		}
		a, err := getApprovalRow(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListPendingApprovals(ctx context.Context, limit int) ([]domain.Approval, error) {
	return listPendingApprovals(ctx, s.db, limit)
}
func (t *txn) ListPendingApprovals(ctx context.Context, limit int) ([]domain.Approval, error) {
	return listPendingApprovals(ctx, t.db, limit)
}
