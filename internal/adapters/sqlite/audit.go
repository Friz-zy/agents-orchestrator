package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// genesisHash is the prev_hash of the first audit record (no predecessor).
// It is an empty string by convention; verification treats an empty chain and a
// first-record prev_hash of "" as consistent.
const genesisHash = ""

// hashPayload is the deterministic, secret-free canonical form of an audit
// record that is hashed. Field order is fixed so the hash is reproducible.
// The monotonic seq is intentionally excluded: order is implied by the
// AUTOINCREMENT sequence used to read the chain, and prev_hash binds each
// record to its predecessor. Plaintext secrets must never reach Detail.
type hashPayload struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
	PrevHash  string `json:"prev_hash"`
}

// computeHash returns hex(sha256(json(payload))) for deterministic chaining.
func computeHash(p hashPayload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("sqlite: encode audit hash payload: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// lastHash returns the hash of the most recent audit record (by seq), or
// genesisHash if the ledger is empty. Must run inside the appending transaction
// so the read-compute-write sequence is atomic under _txlock=immediate.
func lastHash(ctx context.Context, runner interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (string, error) {
	var h string
	err := runner.QueryRowContext(ctx, `SELECT hash FROM audit ORDER BY seq DESC LIMIT 1`).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return genesisHash, nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: read last audit hash: %w", err)
	}
	return h, nil
}

// AppendAudit appends an immutable, hash-chained audit record inside the
// transaction. It assigns the monotonic sequence (via AUTOINCREMENT), prev_hash
// and hash; the caller must not set Sequence. The returned event carries the
// assigned sequence.
//
// Insert-only is enforced at two levels: the application exposes no update or
// delete, and database triggers (audit_no_update / audit_no_delete) abort any
// such attempt (ADR-009 §Audit Integrity).
func (t *txn) AppendAudit(ctx context.Context, e domain.AuditEvent) (domain.AuditEvent, error) {
	prev, err := lastHash(ctx, t.db)
	if err != nil {
		return domain.AuditEvent{}, err
	}
	created := e.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	createdStr := created.Format(time.RFC3339Nano)
	payload := hashPayload{
		ID:        string(e.ID),
		ProjectID: string(e.ProjectID),
		Actor:     e.Actor,
		Action:    e.Action,
		Detail:    e.Detail,
		CreatedAt: createdStr,
		PrevHash:  prev,
	}
	if e.TaskID != nil {
		payload.TaskID = string(*e.TaskID)
	}
	if e.SessionID != nil {
		payload.SessionID = string(*e.SessionID)
	}
	hash, err := computeHash(payload)
	if err != nil {
		return domain.AuditEvent{}, err
	}
	var taskID, sessID any
	if e.TaskID != nil {
		taskID = string(*e.TaskID)
	}
	if e.SessionID != nil {
		sessID = string(*e.SessionID)
	}
	res, err := t.db.ExecContext(ctx, `
INSERT INTO audit (id, project_id, task_id, session_id, actor, action, detail, prev_hash, hash, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(e.ID), string(e.ProjectID), taskID, sessID, e.Actor, e.Action, e.Detail,
		prev, hash, createdStr)
	if err != nil {
		return domain.AuditEvent{}, fmt.Errorf("sqlite: append audit: %w", err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return domain.AuditEvent{}, fmt.Errorf("sqlite: audit sequence: %w", err)
	}
	out := e
	out.Sequence = seq
	out.CreatedAt = created
	return out, nil
}

// VerifyAudit recomputes the entire hash chain over the ledger in seq order and
// returns an error describing the first broken link, or nil if the chain is
// intact. This detects offline modification, deletion or reordering; it does
// NOT protect against an attacker with write access to the database file (that
// is the responsibility of filesystem/database access control — ADR-009).
func (s *Store) VerifyAudit(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT seq, id, project_id, task_id, session_id, actor, action, detail, created_at, prev_hash, hash
FROM audit ORDER BY seq ASC`)
	if err != nil {
		return fmt.Errorf("sqlite: read audit for verify: %w", err)
	}
	defer rows.Close()

	expectedPrev := genesisHash
	var seq int64
	for rows.Next() {
		var id, projectID, actor, action, detail, createdAt, prevHash, storedHash string
		var taskID, sessionID sql.NullString
		if err := rows.Scan(&seq, &id, &projectID, &taskID, &sessionID, &actor, &action,
			&detail, &createdAt, &prevHash, &storedHash); err != nil {
			return fmt.Errorf("sqlite: scan audit for verify: %w", err)
		}
		if prevHash != expectedPrev {
			return fmt.Errorf("sqlite: audit chain broken at seq %d: prev_hash mismatch (expected %q, got %q)",
				seq, short(expectedPrev), short(prevHash))
		}
		payload := hashPayload{
			ID:        id,
			ProjectID: projectID,
			Actor:     actor,
			Action:    action,
			Detail:    detail,
			CreatedAt: createdAt,
			PrevHash:  prevHash,
		}
		if taskID.Valid {
			payload.TaskID = taskID.String
		}
		if sessionID.Valid {
			payload.SessionID = sessionID.String
		}
		recomputed, err := computeHash(payload)
		if err != nil {
			return err
		}
		if recomputed != storedHash {
			return fmt.Errorf("sqlite: audit chain broken at seq %d: hash mismatch", seq)
		}
		expectedPrev = storedHash
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: audit verify rows: %w", err)
	}
	return nil
}

// short returns a truncated hash for diagnostics (never secret material).
func short(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12] + "…"
}

// ReadAudit returns the project's audit events in monotonic sequence order.
func (s *Store) ReadAudit(ctx context.Context, projectID domain.ID) ([]domain.AuditEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT seq, id, project_id, task_id, session_id, actor, action, detail, created_at
FROM audit WHERE project_id = ? ORDER BY seq ASC`, string(projectID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: read audit: %w", err)
	}
	defer rows.Close()
	var out []domain.AuditEvent
	for rows.Next() {
		var e domain.AuditEvent
		var taskID, sessID sql.NullString
		var createdAt string
		if err := rows.Scan(&e.Sequence, &e.ID, &e.ProjectID, &taskID, &sessID, &e.Actor,
			&e.Action, &e.Detail, &createdAt); err != nil {
			return nil, fmt.Errorf("sqlite: scan audit: %w", err)
		}
		if taskID.Valid && taskID.String != "" {
			tid := domain.ID(taskID.String)
			e.TaskID = &tid
		}
		if sessID.Valid && sessID.String != "" {
			sid := domain.ID(sessID.String)
			e.SessionID = &sid
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, e)
	}
	return out, rows.Err()
}
