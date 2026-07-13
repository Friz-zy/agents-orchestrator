package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

var _ storage.Store = (*SQLiteStore)(nil)

type SQLiteStore struct {
	db *sql.DB
	mu sync.RWMutex
}

func Open(dataSourceName string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", dataSourceName)
	if err != nil {
		return nil, fmt.Errorf("sqlite open: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("set WAL mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	store := &SQLiteStore{db: db}

	if err := store.VerifyEventIntegrity(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "warning: event integrity check failed: %v\n", err)
	}

	return store, nil
}

func (s *SQLiteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *SQLiteStore) Migrate(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("migrate: read migrations dir: %w", err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasSuffix(entry.Name(), ".sql") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	applied := make(map[string]bool)
	rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var version string
			if scanErr := rows.Scan(&version); scanErr == nil {
				applied[version] = true
			}
		}
	}

	for _, filename := range files {
		version := strings.TrimSuffix(filename, ".sql")
		if applied[version] {
			continue
		}

		content, err := fs.ReadFile(migrationFS, "migrations/"+filename)
		if err != nil {
			return fmt.Errorf("migrate: read %s: %w", filename, err)
		}

		statements := splitSQL(string(content))
		for _, stmt := range statements {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				preview := stmt
				if len(preview) > 80 {
					preview = preview[:80]
				}
				return fmt.Errorf("migrate %s: %w (sql: %s...)", version, err, preview)
			}
		}

		if _, err := s.db.ExecContext(ctx,
			`INSERT OR REPLACE INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
			version, formatTime(time.Now()),
		); err != nil {
			return fmt.Errorf("migrate: record %s: %w", version, err)
		}
	}

	triggers := []string{
		`CREATE TRIGGER IF NOT EXISTS trg_events_no_update BEFORE UPDATE ON events BEGIN SELECT RAISE(FAIL, 'UPDATE not allowed on events table'); END`,
		`CREATE TRIGGER IF NOT EXISTS trg_events_no_delete BEFORE DELETE ON events BEGIN SELECT RAISE(FAIL, 'DELETE not allowed on events table'); END`,
		`CREATE TRIGGER IF NOT EXISTS trg_audit_no_update BEFORE UPDATE ON audit_records BEGIN SELECT RAISE(FAIL, 'UPDATE not allowed on audit_records table'); END`,
		`CREATE TRIGGER IF NOT EXISTS trg_audit_no_delete BEFORE DELETE ON audit_records BEGIN SELECT RAISE(FAIL, 'DELETE not allowed on audit_records table'); END`,
	}
	for _, trigger := range triggers {
		if _, err := s.db.ExecContext(ctx, trigger); err != nil {
			return fmt.Errorf("migrate triggers: %w", err)
		}
	}
	return nil
}

func marshalLabels(labels []string) string {
	if len(labels) == 0 {
		return "[]"
	}
	b, err := json.Marshal(labels)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warn: marshal labels: %v\n", err)
		return "[]"
	}
	return string(b)
}

func unmarshalLabels(raw string) ([]string, bool) {
	if raw == "" || raw == "[]" {
		return nil, true
	}
	var labels []string
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		fmt.Fprintf(os.Stderr, "warn: unmarshal labels %q: %v\n", raw, err)
		return nil, false
	}
	return labels, true
}

func marshalItems(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warn: marshal items: %v\n", err)
		return "[]"
	}
	return string(b)
}

func unmarshalItems(raw string) ([]string, bool) {
	if raw == "" || raw == "[]" {
		return nil, true
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		fmt.Fprintf(os.Stderr, "warn: unmarshal items %q: %v\n", raw, err)
		return nil, false
	}
	return items, true
}

func marshalStringSlice(ss []string) string {
	if len(ss) == 0 {
		return "[]"
	}
	b, err := json.Marshal(ss)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warn: marshal string slice: %v\n", err)
		return "[]"
	}
	return string(b)
}

func unmarshalStringSlice(raw string) ([]string, bool) {
	if raw == "" || raw == "[]" {
		return nil, true
	}
	var ss []string
	if err := json.Unmarshal([]byte(raw), &ss); err != nil {
		fmt.Fprintf(os.Stderr, "warn: unmarshal string slice %q: %v\n", raw, err)
		return nil, false
	}
	return ss, true
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseTime(s string, context string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warn: parse time %q for %s: %v\n", s, context, err)
		return time.Time{}
	}
	return t
}

func nullString(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func nullStrIfEmpty(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullInt(i *int) sql.NullInt64 {
	if i == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*i), Valid: true}
}

func nullTime(t *time.Time) sql.NullString {
	if t == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: t.UTC().Format(time.RFC3339), Valid: true}
}

func scanTime(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func computeHash(eventID, eventType, subjectType, subjectID, actorType, actorID, occurredAt, payload, prevHash string) string {
	input := eventID + "\x00" + eventType + "\x00" + subjectType + "\x00" + subjectID + "\x00" + actorType + "\x00" + actorID + "\x00" + occurredAt + "\x00" + payload + "\x00" + prevHash
	h := sha256.Sum256([]byte(input))
	return fmt.Sprintf("%x", h)
}

func splitSQL(input string) []string {
	var stmts []string
	var current []rune
	inString := false
	for _, ch := range input {
		if ch == '\'' {
			inString = !inString
		}
		if ch == ';' && !inString {
			stmts = append(stmts, string(current))
			current = nil
			continue
		}
		current = append(current, ch)
	}
	if len(current) > 0 {
		stmts = append(stmts, string(current))
	}
	return stmts
}

func (s *SQLiteStore) CreateTask(ctx context.Context, task *domain.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !task.Kind.Valid() {
		return fmt.Errorf("invalid task kind: %s", task.Kind)
	}
	if !task.Status.Valid() {
		return fmt.Errorf("invalid task status: %s", task.Status)
	}
	if !task.Source.Valid() {
		return fmt.Errorf("invalid task source: %s", task.Source)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, kind, title, description, acceptance_criteria, status, parent_id, source, origin_text, priority, labels, assignee, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.ProjectID, string(task.Kind), task.Title, task.Description, task.AcceptanceCriteria,
		string(task.Status), task.ParentID, string(task.Source), task.OriginText,
		string(task.Priority), marshalLabels(task.Labels), task.Assignee,
		task.CreatedBy, formatTime(task.CreatedAt), formatTime(task.UpdatedAt),
	)
	return err
}

func (s *SQLiteStore) GetTask(ctx context.Context, id string) (*domain.Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, kind, title, description, acceptance_criteria, status, parent_id, source, origin_text, priority, labels, assignee, created_by, created_at, updated_at
		 FROM tasks WHERE id = ?`, id)

	var t domain.Task
	var projectID, labelsJSON sql.NullString
	var parentID, description, acceptanceCriteria, originText, priority, assignee sql.NullString
	var createdAt, updatedAt string

	err := row.Scan(&t.ID, &projectID, &t.Kind, &t.Title, &description, &acceptanceCriteria,
		&t.Status, &parentID, &t.Source, &originText, &priority, &labelsJSON, &assignee,
		&t.CreatedBy, &createdAt, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	if projectID.Valid {
		t.ProjectID = &projectID.String
	}

	if description.Valid {
		t.Description = description.String
	}
	if acceptanceCriteria.Valid {
		t.AcceptanceCriteria = acceptanceCriteria.String
	}
	if parentID.Valid {
		t.ParentID = &parentID.String
	}
	if originText.Valid {
		t.OriginText = originText.String
	}
	if priority.Valid {
		t.Priority = domain.TaskPriority(priority.String)
	}
	if assignee.Valid {
		t.Assignee = assignee.String
	}
	if labelsJSON.Valid {
		if labels, ok := unmarshalLabels(labelsJSON.String); ok {
			t.Labels = labels
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted labels JSON for task %s\n", t.ID)
		}
	}
	t.CreatedAt = parseTime(createdAt, "task.CreatedAt")
	t.UpdatedAt = parseTime(updatedAt, "task.UpdatedAt")
	return &t, nil
}

func (s *SQLiteStore) ListTasks(ctx context.Context, filter storage.TaskFilter) ([]*domain.Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, kind, title, description, acceptance_criteria, status, parent_id, source, origin_text, priority, labels, assignee, created_by, created_at, updated_at FROM tasks WHERE 1=1`
	var args []interface{}

	if filter.Status != "" {
		query += " AND status = ?"
		args = append(args, string(filter.Status))
	}
	if filter.Kind != "" {
		query += " AND kind = ?"
		args = append(args, string(filter.Kind))
	}
	if filter.Assignee != "" {
		query += " AND assignee = ?"
		args = append(args, filter.Assignee)
	}

	query += " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []*domain.Task
	for rows.Next() {
		var t domain.Task
		var projectID, labelsJSON sql.NullString
		var parentID, description, acceptanceCriteria, originText, priority, assignee sql.NullString
		var createdAt, updatedAt string

		err := rows.Scan(&t.ID, &projectID, &t.Kind, &t.Title, &description, &acceptanceCriteria,
			&t.Status, &parentID, &t.Source, &originText, &priority, &labelsJSON, &assignee,
			&t.CreatedBy, &createdAt, &updatedAt)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			t.ProjectID = &projectID.String
		}
		if description.Valid {
			t.Description = description.String
		}
		if acceptanceCriteria.Valid {
			t.AcceptanceCriteria = acceptanceCriteria.String
		}
		if parentID.Valid {
			t.ParentID = &parentID.String
		}
		if originText.Valid {
			t.OriginText = originText.String
		}
		if priority.Valid {
			t.Priority = domain.TaskPriority(priority.String)
		}
		if assignee.Valid {
			t.Assignee = assignee.String
		}
		if labelsJSON.Valid {
			if labels, ok := unmarshalLabels(labelsJSON.String); ok {
				t.Labels = labels
			} else {
				fmt.Fprintf(os.Stderr, "warn: corrupted labels JSON for task %s\n", t.ID)
			}
		}
		t.CreatedAt = parseTime(createdAt, "task.CreatedAt")
		t.UpdatedAt = parseTime(updatedAt, "task.UpdatedAt")
		tasks = append(tasks, &t)
	}
	if tasks == nil {
		tasks = []*domain.Task{}
	}
	return tasks, rows.Err()
}

func (s *SQLiteStore) UpdateTask(ctx context.Context, task *domain.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, task.ID).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if string(task.Status) != currentStatus {
		if !domain.TaskStatus(currentStatus).CanTransitionTo(task.Status) {
			return fmt.Errorf("invalid task status transition: %s -> %s", currentStatus, task.Status)
		}
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET kind=?, title=?, description=?, acceptance_criteria=?, status=?, parent_id=?, source=?, origin_text=?, priority=?, labels=?, assignee=?, updated_at=? WHERE id=? AND status=?`,
		string(task.Kind), task.Title, task.Description, task.AcceptanceCriteria,
		string(task.Status), task.ParentID, string(task.Source), task.OriginText,
		string(task.Priority), marshalLabels(task.Labels), task.Assignee,
		formatTime(task.UpdatedAt), task.ID, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for task %s", task.ID)
	}
	return nil
}

func (s *SQLiteStore) UpdateTaskStatus(ctx context.Context, id string, status domain.TaskStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, id).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if !domain.TaskStatus(currentStatus).CanTransitionTo(status) {
		return fmt.Errorf("invalid task status transition: %s -> %s", currentStatus, status)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ? AND status = ?`,
		string(status), formatTime(time.Now()), id, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for task %s", id)
	}
	return nil
}

func (s *SQLiteStore) DeleteTask(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateTaskLink(ctx context.Context, link *domain.TaskLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !link.Type.Valid() {
		return fmt.Errorf("invalid task link type: %s", link.Type)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO task_links (id, from_task_id, to_task_id, type, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		link.ID, link.FromTaskID, link.ToTaskID, string(link.Type),
		link.CreatedBy, formatTime(link.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetTaskLink(ctx context.Context, id string) (*domain.TaskLink, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, from_task_id, to_task_id, type, created_by, created_at FROM task_links WHERE id = ?`, id)

	var tl domain.TaskLink
	var createdAt string

	err := row.Scan(&tl.ID, &tl.FromTaskID, &tl.ToTaskID, &tl.Type, &tl.CreatedBy, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	tl.CreatedAt = parseTime(createdAt, "taskLink.CreatedAt")
	return &tl, nil
}

func (s *SQLiteStore) ListTaskLinks(ctx context.Context, taskID string) ([]*domain.TaskLink, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, from_task_id, to_task_id, type, created_by, created_at
		 FROM task_links WHERE from_task_id = ? OR to_task_id = ? ORDER BY created_at`, taskID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []*domain.TaskLink
	for rows.Next() {
		var tl domain.TaskLink
		var createdAt string
		if err := rows.Scan(&tl.ID, &tl.FromTaskID, &tl.ToTaskID, &tl.Type, &tl.CreatedBy, &createdAt); err != nil {
			return nil, err
		}
		tl.CreatedAt = parseTime(createdAt, "taskLink.CreatedAt")
		links = append(links, &tl)
	}
	if links == nil {
		links = []*domain.TaskLink{}
	}
	return links, rows.Err()
}

func (s *SQLiteStore) DeleteTaskLink(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.ExecContext(ctx, `DELETE FROM task_links WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreatePlan(ctx context.Context, plan *domain.Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !plan.Status.Valid() {
		return fmt.Errorf("invalid plan status: %s", plan.Status)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO plans (id, project_id, task_id, status, items, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		plan.ID, plan.ProjectID, plan.TaskID, string(plan.Status), marshalItems(plan.Items),
		plan.CreatedBy, formatTime(plan.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetPlan(ctx context.Context, id string) (*domain.Plan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, task_id, status, items, created_by, created_at FROM plans WHERE id = ?`, id)

	var plan domain.Plan
	var projectID, itemsJSON sql.NullString
	var createdAt string

	err := row.Scan(&plan.ID, &projectID, &plan.TaskID, &plan.Status, &itemsJSON, &plan.CreatedBy, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if projectID.Valid {
		plan.ProjectID = &projectID.String
	}
	if itemsJSON.Valid {
		if items, ok := unmarshalItems(itemsJSON.String); ok {
			plan.Items = items
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted items JSON for plan %s\n", plan.ID)
		}
	}
	plan.CreatedAt = parseTime(createdAt, "plan.CreatedAt")
	return &plan, nil
}

func (s *SQLiteStore) ListPlans(ctx context.Context, taskID string) ([]*domain.Plan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, task_id, status, items, created_by, created_at FROM plans WHERE task_id = ? ORDER BY created_at DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var plans []*domain.Plan
	for rows.Next() {
		var plan domain.Plan
		var projectID, itemsJSON sql.NullString
		var createdAt string
		if err := rows.Scan(&plan.ID, &projectID, &plan.TaskID, &plan.Status, &itemsJSON, &plan.CreatedBy, &createdAt); err != nil {
			return nil, err
		}
		if projectID.Valid {
			plan.ProjectID = &projectID.String
		}
		if itemsJSON.Valid {
			if items, ok := unmarshalItems(itemsJSON.String); ok {
				plan.Items = items
			} else {
				fmt.Fprintf(os.Stderr, "warn: corrupted items JSON for plan %s\n", plan.ID)
			}
		}
		plan.CreatedAt = parseTime(createdAt, "plan.CreatedAt")
		plans = append(plans, &plan)
	}
	if plans == nil {
		plans = []*domain.Plan{}
	}
	return plans, rows.Err()
}

func (s *SQLiteStore) UpdatePlanStatus(ctx context.Context, id string, status domain.PlanStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM plans WHERE id = ?`, id).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if !domain.PlanStatus(currentStatus).CanTransitionTo(status) {
		return fmt.Errorf("invalid plan status transition: %s -> %s", currentStatus, status)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE plans SET status = ? WHERE id = ? AND status = ?`,
		string(status), id, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for plan %s", id)
	}
	return nil
}

func (s *SQLiteStore) DeletePlan(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM plans WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateSession(ctx context.Context, session *domain.AgentSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if session.Mode != domain.SessionModeInteractive && session.Mode != domain.SessionModeAutonomous {
		return fmt.Errorf("invalid session mode: %s", session.Mode)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_sessions (id, project_id, task_id, parent_session_id, agent_profile_ref, runner_ref, mode, status, command, cwd, log_ref, transcript_ref, exit_code, started_at, ended_at, created_by, created_at, effective_config_snapshot_id, worktree_ref, result_ref, runner_phase, agent_activity, status_detail)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		session.ID, session.ProjectID, session.TaskID, session.ParentSessionID,
		session.AgentProfileRef, session.RunnerRef,
		string(session.Mode), string(session.Status),
		session.Command, session.CWD,
		session.LogRef, session.TranscriptRef,
		session.ExitCode,
		nullTime(session.StartedAt), nullTime(session.EndedAt),
		session.CreatedBy, formatTime(session.CreatedAt),
		nullStrIfEmpty(session.EffectiveConfigSnapshotID),
		nullStrIfEmpty(session.WorktreeRef),
		nullStrIfEmpty(session.ResultRef),
		nullStrIfEmpty(session.RunnerPhase),
		nullStrIfEmpty(session.AgentActivity),
		nullStrIfEmpty(session.StatusDetail),
	)
	if err == nil {
		if auditID, idErr := idpkg.New(); idErr == nil {
		auditRecord := &domain.AuditRecord{
			ID: auditID, Actor: session.CreatedBy, Action: "session.create",
				Target: session.ID, Authority: "system", Result: "allowed",
				RiskLevel: "low", CreatedAt: time.Now().UTC(),
			}
			if auditErr := s.createAuditRecord(ctx, auditRecord); auditErr != nil {
				fmt.Fprintf(os.Stderr, "warn: audit record creation failed: %v\n", auditErr)
			}
		} else {
			fmt.Fprintf(os.Stderr, "warn: audit record ID generation failed: %v\n", idErr)
		}
	}
	return err
}

func (s *SQLiteStore) GetSession(ctx context.Context, id string) (*domain.AgentSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, task_id, parent_session_id, agent_profile_ref, runner_ref, mode, status, command, cwd, log_ref, transcript_ref, exit_code, started_at, ended_at, created_by, created_at, effective_config_snapshot_id, worktree_ref, result_ref, runner_phase, agent_activity, status_detail
		 FROM agent_sessions WHERE id = ?`, id)

	var session domain.AgentSession
	var projectID, parentSessionID, cwd, logRef, transcriptRef sql.NullString
	var exitCode sql.NullInt64
	var startedAt, endedAt, createdAt sql.NullString
	var effectiveConfigSnapshotID, worktreeRef, resultRef, runnerPhase, agentActivity, statusDetail sql.NullString

	err := row.Scan(&session.ID, &projectID, &session.TaskID, &parentSessionID,
		&session.AgentProfileRef, &session.RunnerRef,
		&session.Mode, &session.Status,
		&session.Command, &cwd,
		&logRef, &transcriptRef,
		&exitCode, &startedAt, &endedAt,
		&session.CreatedBy, &createdAt,
		&effectiveConfigSnapshotID, &worktreeRef,
		&resultRef, &runnerPhase,
		&agentActivity, &statusDetail)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	if projectID.Valid {
		session.ProjectID = &projectID.String
	}
	if parentSessionID.Valid {
		session.ParentSessionID = &parentSessionID.String
	}
	if cwd.Valid {
		session.CWD = cwd.String
	}

	if logRef.Valid {
		session.LogRef = logRef.String
	}
	if transcriptRef.Valid {
		session.TranscriptRef = transcriptRef.String
	}
	if exitCode.Valid {
		code := int(exitCode.Int64)
		session.ExitCode = &code
	}
	if sT, err := scanTime(startedAt); err == nil {
		session.StartedAt = sT
	}
	if eT, err := scanTime(endedAt); err == nil {
		session.EndedAt = eT
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		session.CreatedAt = *t
	}
	if effectiveConfigSnapshotID.Valid {
		session.EffectiveConfigSnapshotID = effectiveConfigSnapshotID.String
	}
	if worktreeRef.Valid {
		session.WorktreeRef = worktreeRef.String
	}
	if resultRef.Valid {
		session.ResultRef = resultRef.String
	}
	if runnerPhase.Valid {
		session.RunnerPhase = runnerPhase.String
	}
	if agentActivity.Valid {
		session.AgentActivity = agentActivity.String
	}
	if statusDetail.Valid {
		session.StatusDetail = statusDetail.String
	}
	return &session, nil
}

func (s *SQLiteStore) ListSessions(ctx context.Context, filter storage.SessionFilter) ([]*domain.AgentSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, task_id, parent_session_id, agent_profile_ref, runner_ref, mode, status, command, cwd, log_ref, transcript_ref, exit_code, started_at, ended_at, created_by, created_at, effective_config_snapshot_id, worktree_ref, result_ref, runner_phase, agent_activity, status_detail FROM agent_sessions WHERE 1=1`
	var args []interface{}

	if filter.TaskID != "" {
		query += " AND task_id = ?"
		args = append(args, filter.TaskID)
	}
	if filter.Status != "" {
		query += " AND status = ?"
		args = append(args, string(filter.Status))
	}
	if filter.Mode != "" {
		query += " AND mode = ?"
		args = append(args, string(filter.Mode))
	}

	query += " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []*domain.AgentSession
	for rows.Next() {
		var session domain.AgentSession
		var projectID, parentSessionID, cwd, logRef, transcriptRef sql.NullString
		var exitCode sql.NullInt64
		var startedAt, endedAt, createdAt sql.NullString
		var effectiveConfigSnapshotID, worktreeRef, resultRef, runnerPhase, agentActivity, statusDetail sql.NullString

		err := rows.Scan(&session.ID, &projectID, &session.TaskID, &parentSessionID,
			&session.AgentProfileRef, &session.RunnerRef,
			&session.Mode, &session.Status,
			&session.Command, &cwd,
			&logRef, &transcriptRef,
			&exitCode, &startedAt, &endedAt,
			&session.CreatedBy, &createdAt,
			&effectiveConfigSnapshotID, &worktreeRef,
			&resultRef, &runnerPhase,
			&agentActivity, &statusDetail)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			session.ProjectID = &projectID.String
		}
		if parentSessionID.Valid {
			session.ParentSessionID = &parentSessionID.String
		}

		if cwd.Valid {
			session.CWD = cwd.String
		}
		if logRef.Valid {
			session.LogRef = logRef.String
		}
		if transcriptRef.Valid {
			session.TranscriptRef = transcriptRef.String
		}
		if exitCode.Valid {
			code := int(exitCode.Int64)
			session.ExitCode = &code
		}
		if sT, err := scanTime(startedAt); err == nil {
			session.StartedAt = sT
		}
		if eT, err := scanTime(endedAt); err == nil {
			session.EndedAt = eT
		}
		if t, err := scanTime(createdAt); err == nil && t != nil {
			session.CreatedAt = *t
		}
		if effectiveConfigSnapshotID.Valid {
			session.EffectiveConfigSnapshotID = effectiveConfigSnapshotID.String
		}
		if worktreeRef.Valid {
			session.WorktreeRef = worktreeRef.String
		}
		if resultRef.Valid {
			session.ResultRef = resultRef.String
		}
		if runnerPhase.Valid {
			session.RunnerPhase = runnerPhase.String
		}
		if agentActivity.Valid {
			session.AgentActivity = agentActivity.String
		}
		if statusDetail.Valid {
			session.StatusDetail = statusDetail.String
		}
		sessions = append(sessions, &session)
	}
	if sessions == nil {
		sessions = []*domain.AgentSession{}
	}
	return sessions, rows.Err()
}

func (s *SQLiteStore) UpdateSession(ctx context.Context, session *domain.AgentSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM agent_sessions WHERE id = ?`, session.ID).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if string(session.Status) != currentStatus {
		if !domain.SessionStatus(currentStatus).CanTransitionTo(session.Status) {
			return fmt.Errorf("invalid session status transition: %s -> %s", currentStatus, session.Status)
		}
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE agent_sessions SET task_id=?, parent_session_id=?, agent_profile_ref=?, runner_ref=?, mode=?, status=?, command=?, cwd=?, log_ref=?, transcript_ref=?, exit_code=?, started_at=?, ended_at=?, effective_config_snapshot_id=?, worktree_ref=?, result_ref=?, runner_phase=?, agent_activity=?, status_detail=? WHERE id=? AND status=?`,
		session.TaskID, session.ParentSessionID,
		session.AgentProfileRef, session.RunnerRef,
		string(session.Mode), string(session.Status),
		session.Command, session.CWD,
		session.LogRef, session.TranscriptRef,
		session.ExitCode,
		nullTime(session.StartedAt), nullTime(session.EndedAt),
		nullStrIfEmpty(session.EffectiveConfigSnapshotID),
		nullStrIfEmpty(session.WorktreeRef),
		nullStrIfEmpty(session.ResultRef),
		nullStrIfEmpty(session.RunnerPhase),
		nullStrIfEmpty(session.AgentActivity),
		nullStrIfEmpty(session.StatusDetail),
		session.ID, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for session %s", session.ID)
	}
	return nil
}

func (s *SQLiteStore) UpdateSessionStatus(ctx context.Context, id string, status domain.SessionStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM agent_sessions WHERE id = ?`, id).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if !domain.SessionStatus(currentStatus).CanTransitionTo(status) {
		return fmt.Errorf("invalid session status transition: %s -> %s", currentStatus, status)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE agent_sessions SET status = ? WHERE id = ? AND status = ?`,
		string(status), id, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for session %s", id)
	}
	return nil
}

func (s *SQLiteStore) DeleteSession(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM agent_sessions WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateApproval(ctx context.Context, approval *domain.Approval) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !approval.Status.Valid() {
		return fmt.Errorf("invalid approval status: %s", approval.Status)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO approvals (id, project_id, task_id, session_id, status, comment, feedback_input, actor, created_at, decided_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		approval.ID, approval.ProjectID, approval.TaskID, approval.SessionID,
		string(approval.Status), approval.Comment, approval.FeedbackInput,
		approval.Actor,
		formatTime(approval.CreatedAt), nullTime(approval.DecidedAt),
	)
	return err
}

func (s *SQLiteStore) GetApproval(ctx context.Context, id string) (*domain.Approval, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, task_id, session_id, status, comment, feedback_input, actor, created_at, decided_at
		 FROM approvals WHERE id = ?`, id)

	var a domain.Approval
	var projectID, taskID, sessionID, comment, feedbackInput, actor sql.NullString
	var createdAt, decidedAt sql.NullString

	err := row.Scan(&a.ID, &projectID, &taskID, &sessionID, &a.Status, &comment, &feedbackInput, &actor, &createdAt, &decidedAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if projectID.Valid {
		a.ProjectID = &projectID.String
	}
	if taskID.Valid {
		a.TaskID = &taskID.String
	}
	if sessionID.Valid {
		a.SessionID = &sessionID.String
	}
	if comment.Valid {
		a.Comment = comment.String
	}
	if feedbackInput.Valid {
		a.FeedbackInput = feedbackInput.String
	}
	if actor.Valid {
		a.Actor = actor.String
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		a.CreatedAt = *t
	}
	if dT, err := scanTime(decidedAt); err == nil {
		a.DecidedAt = dT
	}
	return &a, nil
}

func (s *SQLiteStore) ListApprovals(ctx context.Context, filter storage.ApprovalFilter) ([]*domain.Approval, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, task_id, session_id, status, comment, feedback_input, actor, created_at, decided_at FROM approvals WHERE 1=1`
	var args []interface{}

	if filter.TaskID != "" {
		query += " AND task_id = ?"
		args = append(args, filter.TaskID)
	}
	if filter.SessionID != "" {
		query += " AND session_id = ?"
		args = append(args, filter.SessionID)
	}
	if filter.Status != "" {
		query += " AND status = ?"
		args = append(args, string(filter.Status))
	}

	query += " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var approvals []*domain.Approval
	for rows.Next() {
		var a domain.Approval
		var projectID, taskID, sessionID, comment, feedbackInput, actor sql.NullString
		var createdAt, decidedAt sql.NullString

		err := rows.Scan(&a.ID, &projectID, &taskID, &sessionID, &a.Status, &comment, &feedbackInput, &actor, &createdAt, &decidedAt)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			a.ProjectID = &projectID.String
		}
		if taskID.Valid {
			a.TaskID = &taskID.String
		}
		if sessionID.Valid {
			a.SessionID = &sessionID.String
		}
		if comment.Valid {
			a.Comment = comment.String
		}
		if feedbackInput.Valid {
			a.FeedbackInput = feedbackInput.String
		}
		if actor.Valid {
			a.Actor = actor.String
		}
		if t, err := scanTime(createdAt); err == nil && t != nil {
			a.CreatedAt = *t
		}
		if dT, err := scanTime(decidedAt); err == nil {
			a.DecidedAt = dT
		}
		approvals = append(approvals, &a)
	}
	if approvals == nil {
		approvals = []*domain.Approval{}
	}
	return approvals, rows.Err()
}

func (s *SQLiteStore) UpdateApproval(ctx context.Context, approval *domain.Approval) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentStatus string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM approvals WHERE id = ?`, approval.ID).Scan(&currentStatus)
	if err != nil {
		return err
	}
	if !domain.ApprovalStatus(currentStatus).CanTransitionTo(approval.Status) {
		return fmt.Errorf("invalid approval status transition: %s -> %s", currentStatus, approval.Status)
	}

	result, err := s.db.ExecContext(ctx,
		`UPDATE approvals SET status=?, comment=?, feedback_input=?, actor=?, decided_at=? WHERE id=? AND status=?`,
		string(approval.Status), approval.Comment, approval.FeedbackInput,
		approval.Actor, nullTime(approval.DecidedAt), approval.ID, currentStatus,
	)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("concurrent modification or invalid transition for approval %s", approval.ID)
	}
	if approval.Status.IsTerminal() {
		action := "approval." + string(approval.Status)
		riskLevel := "low"
		if approval.Status == domain.ApprovalStatusRejected {
			riskLevel = "medium"
		}
		if auditID, idErr := idpkg.New(); idErr == nil {
			auditRecord := &domain.AuditRecord{
				ID: auditID, Actor: approval.Actor, Action: action,
				Target: approval.ID, Authority: "system", Result: "allowed",
				RiskLevel: riskLevel, CreatedAt: time.Now().UTC(),
			}
			if auditErr := s.createAuditRecord(ctx, auditRecord); auditErr != nil {
				fmt.Fprintf(os.Stderr, "warn: audit record creation failed: %v\n", auditErr)
			}
		} else {
			fmt.Fprintf(os.Stderr, "warn: audit record ID generation failed: %v\n", idErr)
		}
	}
	return nil
}

func (s *SQLiteStore) DeleteApproval(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM approvals WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateArtifact(ctx context.Context, artifact *domain.Artifact) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !artifact.Type.Valid() {
		return fmt.Errorf("invalid artifact type: %s", artifact.Type)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO artifacts (id, project_id, task_id, session_id, type, name, path_or_uri, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.ProjectID, artifact.TaskID, artifact.SessionID,
		string(artifact.Type), artifact.Name, artifact.PathOrURI,
		artifact.CreatedBy, formatTime(artifact.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetArtifact(ctx context.Context, id string) (*domain.Artifact, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, task_id, session_id, type, name, path_or_uri, created_by, created_at
		 FROM artifacts WHERE id = ?`, id)

	var a domain.Artifact
	var projectID, taskID, sessionID sql.NullString
	var createdAt sql.NullString

	err := row.Scan(&a.ID, &projectID, &taskID, &sessionID, &a.Type, &a.Name, &a.PathOrURI, &a.CreatedBy, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if projectID.Valid {
		a.ProjectID = &projectID.String
	}
	if taskID.Valid {
		a.TaskID = &taskID.String
	}
	if sessionID.Valid {
		a.SessionID = &sessionID.String
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		a.CreatedAt = *t
	}
	return &a, nil
}

func (s *SQLiteStore) ListArtifacts(ctx context.Context, filter storage.ArtifactFilter) ([]*domain.Artifact, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, task_id, session_id, type, name, path_or_uri, created_by, created_at FROM artifacts WHERE 1=1`
	var args []interface{}

	if filter.TaskID != "" {
		query += " AND task_id = ?"
		args = append(args, filter.TaskID)
	}
	if filter.SessionID != "" {
		query += " AND session_id = ?"
		args = append(args, filter.SessionID)
	}

	query += " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artifacts []*domain.Artifact
	for rows.Next() {
		var a domain.Artifact
		var projectID, taskID, sessionID sql.NullString
		var createdAt sql.NullString

		err := rows.Scan(&a.ID, &projectID, &taskID, &sessionID, &a.Type, &a.Name, &a.PathOrURI, &a.CreatedBy, &createdAt)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			a.ProjectID = &projectID.String
		}
		if taskID.Valid {
			a.TaskID = &taskID.String
		}
		if sessionID.Valid {
			a.SessionID = &sessionID.String
		}
		if t, err := scanTime(createdAt); err == nil && t != nil {
			a.CreatedAt = *t
		}
		artifacts = append(artifacts, &a)
	}
	if artifacts == nil {
		artifacts = []*domain.Artifact{}
	}
	return artifacts, rows.Err()
}

func (s *SQLiteStore) DeleteArtifact(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM artifacts WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) AppendEvent(ctx context.Context, event *domain.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !event.Type.Valid() {
		return fmt.Errorf("invalid event type: %s", event.Type)
	}
	if !event.ActorType.Valid() {
		return fmt.Errorf("invalid actor type: %s", event.ActorType)
	}

	prevHash, err := s.getLastEventHashLocked(ctx)
	if err != nil {
		return fmt.Errorf("append event: get last hash: %w", err)
	}
	event.PrevHash = computeHash(event.ID, string(event.Type), event.SubjectType, event.SubjectID, string(event.ActorType), event.ActorID, formatTime(event.OccurredAt), event.Payload, prevHash)

	var execErr error
	_, execErr = s.db.ExecContext(ctx,
		`INSERT INTO events (id, project_id, type, subject_type, subject_id, actor_type, actor_id, occurred_at, payload, prev_hash)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID, nil, string(event.Type), event.SubjectType, event.SubjectID,
		string(event.ActorType), event.ActorID,
		formatTime(event.OccurredAt), event.Payload, event.PrevHash,
	)
	return execErr
}

func (s *SQLiteStore) getLastEventHashLocked(ctx context.Context) (string, error) {
	var prevHash sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT prev_hash FROM events ORDER BY occurred_at DESC, rowid DESC LIMIT 1`,
	).Scan(&prevHash)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if prevHash.Valid {
		return prevHash.String, nil
	}
	return "", nil
}

func (s *SQLiteStore) ListEvents(ctx context.Context, filter storage.EventFilter) ([]*domain.Event, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, type, subject_type, subject_id, actor_type, actor_id, occurred_at, payload, prev_hash FROM events WHERE 1=1`
	var args []interface{}

	if filter.SubjectType != "" {
		query += " AND subject_type = ?"
		args = append(args, filter.SubjectType)
	}
	if filter.SubjectID != "" {
		query += " AND subject_id = ?"
		args = append(args, filter.SubjectID)
	}
	if filter.Type != "" {
		query += " AND type = ?"
		args = append(args, string(filter.Type))
	}
	if filter.ActorType != "" {
		query += " AND actor_type = ?"
		args = append(args, string(filter.ActorType))
	}
	if filter.ActorID != "" {
		query += " AND actor_id = ?"
		args = append(args, filter.ActorID)
	}

	query += " ORDER BY occurred_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []*domain.Event
	for rows.Next() {
		var ev domain.Event
		var projectID, payload, prevHash sql.NullString
		var occurredAt string

		err := rows.Scan(&ev.ID, &projectID, &ev.Type, &ev.SubjectType, &ev.SubjectID,
			&ev.ActorType, &ev.ActorID,
			&occurredAt, &payload, &prevHash)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			ev.ProjectID = &projectID.String
		}
		if payload.Valid {
			ev.Payload = payload.String
		}
		if prevHash.Valid {
			ev.PrevHash = prevHash.String
		}
		ev.OccurredAt = parseTime(occurredAt, "event.OccurredAt")
		events = append(events, &ev)
	}
	if events == nil {
		events = []*domain.Event{}
	}
	return events, rows.Err()
}

func (s *SQLiteStore) GetLastEventHash(ctx context.Context) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getLastEventHashLocked(ctx)
}

func (s *SQLiteStore) VerifyEventIntegrity(ctx context.Context) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, type, subject_type, subject_id, actor_type, actor_id, occurred_at, payload, prev_hash FROM events ORDER BY occurred_at ASC, rowid ASC`)
	if err != nil {
		return fmt.Errorf("verify event integrity: query events: %w", err)
	}
	defer rows.Close()

	var prevHash string
	for rows.Next() {
		var id, evType, subjectType, subjectID, actorType, actorID, occurredAt, payload string
		var storedPrevHash sql.NullString
		if err := rows.Scan(&id, &evType, &subjectType, &subjectID, &actorType, &actorID, &occurredAt, &payload, &storedPrevHash); err != nil {
			return fmt.Errorf("verify event integrity: scan: %w", err)
		}
		expectedHash := computeHash(id, evType, subjectType, subjectID, actorType, actorID, occurredAt, payload, prevHash)
		stored := ""
		if storedPrevHash.Valid {
			stored = storedPrevHash.String
		}
		if stored != expectedHash {
			return fmt.Errorf("event integrity check failed at event %s: stored hash %s != computed hash %s", id, stored, expectedHash)
		}
		prevHash = expectedHash
	}
	return rows.Err()
}

func (s *SQLiteStore) CreateAuditRecord(ctx context.Context, record *domain.AuditRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createAuditRecord(ctx, record)
}

func (s *SQLiteStore) createAuditRecord(ctx context.Context, record *domain.AuditRecord) error {
	var eventID interface{}
	if record.EventID == "" {
		eventID = nil
	} else {
		eventID = record.EventID
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_records (id, project_id, event_id, actor, action, target, authority, result, risk_level, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, nil, eventID, record.Actor, record.Action,
		record.Target, record.Authority, record.Result, record.RiskLevel,
		formatTime(record.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) ListAuditRecords(ctx context.Context, filter storage.AuditFilter) ([]*domain.AuditRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, event_id, actor, action, target, authority, result, risk_level, created_at FROM audit_records WHERE 1=1`
	var args []interface{}

	if filter.Actor != "" {
		query += " AND actor = ?"
		args = append(args, filter.Actor)
	}
	if filter.Action != "" {
		query += " AND action = ?"
		args = append(args, filter.Action)
	}
	if filter.RiskLevel != "" {
		query += " AND risk_level = ?"
		args = append(args, filter.RiskLevel)
	}

	query += " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []*domain.AuditRecord
	for rows.Next() {
		var r domain.AuditRecord
		var projectID, eventID sql.NullString
		var createdAt string
		if err := rows.Scan(&r.ID, &projectID, &eventID, &r.Actor, &r.Action, &r.Target, &r.Authority, &r.Result, &r.RiskLevel, &createdAt); err != nil {
			return nil, err
		}
		if projectID.Valid {
			r.ProjectID = &projectID.String
		}
		if eventID.Valid {
			r.EventID = eventID.String
		}
		r.CreatedAt = parseTime(createdAt, "auditRecord.CreatedAt")
		records = append(records, &r)
	}
	if records == nil {
		records = []*domain.AuditRecord{}
	}
	return records, rows.Err()
}

func (s *SQLiteStore) CreateSecret(ctx context.Context, secret *domain.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO secrets (id, name, encrypted_value, nonce, workspace_id, project_id, allowed_agents, allowed_runners, created_at, rotated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		secret.ID, secret.Name,
		secret.EncryptedValue, secret.Nonce,
		secret.WorkspaceID, secret.ProjectID,
		marshalStringSlice(secret.AllowedAgents), marshalStringSlice(secret.AllowedRunners),
		formatTime(secret.CreatedAt), nullTime(secret.RotatedAt),
	)
	return err
}

func (s *SQLiteStore) GetSecretMetadata(ctx context.Context, id string) (*domain.SecretMetadata, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, workspace_id, project_id, allowed_agents, allowed_runners, created_at, rotated_at
		 FROM secrets WHERE id = ?`, id)

	var sm domain.SecretMetadata
	var projectID, allowedAgentsJSON, allowedRunnersJSON sql.NullString
	var createdAt, rotatedAt sql.NullString

	err := row.Scan(&sm.ID, &sm.Name, &sm.WorkspaceID, &projectID,
		&allowedAgentsJSON, &allowedRunnersJSON,
		&createdAt, &rotatedAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if projectID.Valid {
		sm.ProjectID = &projectID.String
	}
	if allowedAgentsJSON.Valid {
		if agents, ok := unmarshalStringSlice(allowedAgentsJSON.String); ok {
			sm.AllowedAgents = agents
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted allowed_agents JSON for secret %s\n", sm.ID)
		}
	}
	if allowedRunnersJSON.Valid {
		if runners, ok := unmarshalStringSlice(allowedRunnersJSON.String); ok {
			sm.AllowedRunners = runners
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted allowed_runners JSON for secret %s\n", sm.ID)
		}
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		sm.CreatedAt = *t
	}
	if rT, err := scanTime(rotatedAt); err == nil {
		sm.RotatedAt = rT
	}
	return &sm, nil
}

func (s *SQLiteStore) GetSecret(ctx context.Context, id, callerAgent, callerRunner string) (*domain.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, encrypted_value, nonce, workspace_id, project_id, allowed_agents, allowed_runners, created_at, rotated_at
		 FROM secrets WHERE id = ?`, id)

	var sec domain.Secret
	var projectID, allowedAgentsJSON, allowedRunnersJSON sql.NullString
	var createdAt, rotatedAt sql.NullString

	err := row.Scan(&sec.ID, &sec.Name, &sec.EncryptedValue, &sec.Nonce, &sec.WorkspaceID, &projectID,
		&allowedAgentsJSON, &allowedRunnersJSON,
		&createdAt, &rotatedAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if projectID.Valid {
		sec.ProjectID = &projectID.String
	}
	if allowedAgentsJSON.Valid {
		if agents, ok := unmarshalStringSlice(allowedAgentsJSON.String); ok {
			sec.AllowedAgents = agents
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted allowed_agents JSON for secret %s\n", sec.ID)
		}
	}
	if allowedRunnersJSON.Valid {
		if runners, ok := unmarshalStringSlice(allowedRunnersJSON.String); ok {
			sec.AllowedRunners = runners
		} else {
			fmt.Fprintf(os.Stderr, "warn: corrupted allowed_runners JSON for secret %s\n", sec.ID)
		}
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		sec.CreatedAt = *t
	}
	if rT, err := scanTime(rotatedAt); err == nil {
		sec.RotatedAt = rT
	}

	if len(sec.AllowedAgents) > 0 {
		found := false
		for _, a := range sec.AllowedAgents {
			if a == callerAgent {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("agent %q not authorized for secret %q", callerAgent, id)
		}
	}

	if len(sec.AllowedRunners) > 0 {
		found := false
		for _, r := range sec.AllowedRunners {
			if r == callerRunner {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("runner %q not authorized for secret %q", callerRunner, id)
		}
	}

	if auditID, idErr := idpkg.New(); idErr == nil {
		auditRecord := &domain.AuditRecord{
			ID: auditID, Actor: callerAgent, Action: "secret.access",
			Target: id, Authority: "system", Result: "allowed",
			RiskLevel: "high", CreatedAt: time.Now().UTC(),
		}
		if err := s.createAuditRecord(ctx, auditRecord); err != nil {
			fmt.Fprintf(os.Stderr, "warn: audit record creation failed for secret access: %v\n", err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "warn: audit record ID generation failed: %v\n", idErr)
	}

	return &sec, nil
}

func (s *SQLiteStore) RotateSecret(ctx context.Context, id string, encryptedValue []byte, nonce []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE secrets SET encrypted_value = ?, nonce = ?, rotated_at = ? WHERE id = ?`, encryptedValue, nonce, formatTime(time.Now()), id)
	return err
}

func (s *SQLiteStore) ListSecrets(ctx context.Context, workspaceID string) ([]*domain.SecretMetadata, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if workspaceID == "" {
		workspaceID = "default"
	}

	query := `SELECT id, name, workspace_id, project_id, allowed_agents, allowed_runners, created_at, rotated_at FROM secrets WHERE workspace_id = ?`
	var args []interface{}
	args = append(args, workspaceID)

	query += " ORDER BY created_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var secrets []*domain.SecretMetadata
	for rows.Next() {
		var sm domain.SecretMetadata
		var projectID, allowedAgentsJSON, allowedRunnersJSON sql.NullString
		var createdAt, rotatedAt sql.NullString

		err := rows.Scan(&sm.ID, &sm.Name, &sm.WorkspaceID, &projectID,
			&allowedAgentsJSON, &allowedRunnersJSON,
			&createdAt, &rotatedAt)
		if err != nil {
			return nil, err
		}
		if projectID.Valid {
			sm.ProjectID = &projectID.String
		}
		if allowedAgentsJSON.Valid {
			if agents, ok := unmarshalStringSlice(allowedAgentsJSON.String); ok {
				sm.AllowedAgents = agents
			} else {
				fmt.Fprintf(os.Stderr, "warn: corrupted allowed_agents JSON for secret %s\n", sm.ID)
			}
		}
		if allowedRunnersJSON.Valid {
			if runners, ok := unmarshalStringSlice(allowedRunnersJSON.String); ok {
				sm.AllowedRunners = runners
			} else {
				fmt.Fprintf(os.Stderr, "warn: corrupted allowed_runners JSON for secret %s\n", sm.ID)
			}
		}
		if t, err := scanTime(createdAt); err == nil && t != nil {
			sm.CreatedAt = *t
		}
		if rT, err := scanTime(rotatedAt); err == nil {
			sm.RotatedAt = rT
		}
		secrets = append(secrets, &sm)
	}
	if secrets == nil {
		secrets = []*domain.SecretMetadata{}
	}
	return secrets, rows.Err()
}

func (s *SQLiteStore) DeleteSecret(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	auditID, idErr := idpkg.New()
	if idErr != nil {
		fmt.Fprintf(os.Stderr, "warn: audit ID generation failed: %v\n", idErr)
		auditID = "unknown-" + formatTime(time.Now())
	}
	now := time.Now().UTC()
	auditRecord := &domain.AuditRecord{
		ID: auditID, Actor: "system", Action: "secret.delete",
		Target: id, Authority: "system", Result: "allowed",
		RiskLevel: "high", CreatedAt: now,
	}
	if err := s.createAuditRecord(ctx, auditRecord); err != nil {
		fmt.Fprintf(os.Stderr, "warn: audit record creation failed for secret deletion: %v\n", err)
	}

	_, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateProject(ctx context.Context, project *domain.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if project.ParentID != nil && *project.ParentID != "" {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE id = ?`, *project.ParentID).Scan(&exists); err != nil {
			if err == sql.ErrNoRows {
				return fmt.Errorf("parent project %q not found", *project.ParentID)
			}
			return err
		}
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO projects (id, name, parent_id, description, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		project.ID, project.Name, project.ParentID, project.Description,
		project.CreatedBy, formatTime(project.CreatedAt), formatTime(project.UpdatedAt),
	)
	return err
}

func (s *SQLiteStore) GetProject(ctx context.Context, id string) (*domain.Project, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, parent_id, description, created_by, created_at, updated_at
		 FROM projects WHERE id = ?`, id)

	var p domain.Project
	var parentID, description sql.NullString
	var createdAt, updatedAt string

	err := row.Scan(&p.ID, &p.Name, &parentID, &description, &p.CreatedBy, &createdAt, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	if parentID.Valid {
		p.ParentID = &parentID.String
	}
	if description.Valid {
		p.Description = description.String
	}
	p.CreatedAt = parseTime(createdAt, "project.CreatedAt")
	p.UpdatedAt = parseTime(updatedAt, "project.UpdatedAt")
	return &p, nil
}

func (s *SQLiteStore) ListProjects(ctx context.Context, filter storage.ProjectFilter) ([]*domain.Project, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, name, parent_id, description, created_by, created_at, updated_at FROM projects WHERE 1=1`
	var args []interface{}

	if filter.ParentID != "" {
		query += " AND parent_id = ?"
		args = append(args, filter.ParentID)
	} else {
		query += " AND parent_id IS NULL"
	}

	query += " ORDER BY name ASC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var projects []*domain.Project
	for rows.Next() {
		var p domain.Project
		var parentID, description sql.NullString
		var createdAt, updatedAt string

		if err := rows.Scan(&p.ID, &p.Name, &parentID, &description, &p.CreatedBy, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		if parentID.Valid {
			p.ParentID = &parentID.String
		}
		if description.Valid {
			p.Description = description.String
		}
		p.CreatedAt = parseTime(createdAt, "project.CreatedAt")
		p.UpdatedAt = parseTime(updatedAt, "project.UpdatedAt")
		projects = append(projects, &p)
	}
	if projects == nil {
		projects = []*domain.Project{}
	}
	return projects, rows.Err()
}

func (s *SQLiteStore) GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	const maxDepth = domain.MaxParentDepth

	rows, err := s.db.QueryContext(ctx,
		`WITH RECURSIVE chain AS (
			SELECT id, name, parent_id, description, created_by, created_at, updated_at, 0 AS depth
			FROM projects WHERE id = ?
			UNION ALL
			SELECT p.id, p.name, p.parent_id, p.description, p.created_by, p.created_at, p.updated_at, c.depth + 1
			FROM projects p JOIN chain c ON p.id = c.parent_id
			WHERE c.depth < ?
		)
		SELECT id, name, parent_id, description, created_by, created_at, updated_at, depth
		FROM chain ORDER BY depth DESC`, id, maxDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chain []*domain.Project
	for rows.Next() {
		var p domain.Project
		var parentID, description sql.NullString
		var createdAt, updatedAt string
		var depth int

		if err := rows.Scan(&p.ID, &p.Name, &parentID, &description, &p.CreatedBy, &createdAt, &updatedAt, &depth); err != nil {
			return nil, err
		}
		if parentID.Valid {
			p.ParentID = &parentID.String
		}
		if description.Valid {
			p.Description = description.String
		}
		p.CreatedAt = parseTime(createdAt, "project.chain.CreatedAt")
		p.UpdatedAt = parseTime(updatedAt, "project.chain.UpdatedAt")
		chain = append(chain, &p)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("project %q not found", id)
	}
	return chain, rows.Err()
}

func (s *SQLiteStore) UpdateProject(ctx context.Context, project *domain.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET name=?, parent_id=?, description=?, updated_at=? WHERE id=?`,
		project.Name, project.ParentID, project.Description,
		formatTime(project.UpdatedAt), project.ID,
	)
	return err
}

func (s *SQLiteStore) DeleteProject(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateResource(ctx context.Context, resource *domain.ProjectResource) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !resource.Type.Valid() {
		return fmt.Errorf("invalid resource type: %s", resource.Type)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO project_resources (id, project_id, type, name, uri, config, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		resource.ID, resource.ProjectID, string(resource.Type),
		resource.Name, resource.URI, resource.Config,
		formatTime(resource.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetResource(ctx context.Context, id string) (*domain.ProjectResource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, type, name, uri, config, created_at
		 FROM project_resources WHERE id = ?`, id)

	var r domain.ProjectResource
	var config sql.NullString
	var createdAt string

	err := row.Scan(&r.ID, &r.ProjectID, &r.Type, &r.Name, &r.URI, &config, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if config.Valid {
		r.Config = config.String
	}
	r.CreatedAt = parseTime(createdAt, "resource.CreatedAt")
	return &r, nil
}

func (s *SQLiteStore) ListResources(ctx context.Context, filter storage.ResourceFilter) ([]*domain.ProjectResource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, project_id, type, name, uri, config, created_at FROM project_resources WHERE 1=1`
	var args []interface{}

	if filter.ProjectID != "" {
		query += " AND project_id = ?"
		args = append(args, filter.ProjectID)
	}
	if filter.Type != "" {
		query += " AND type = ?"
		args = append(args, string(filter.Type))
	}

	query += " ORDER BY created_at ASC"

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	if filter.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var resources []*domain.ProjectResource
	for rows.Next() {
		var r domain.ProjectResource
		var config sql.NullString
		var createdAt string

		if err := rows.Scan(&r.ID, &r.ProjectID, &r.Type, &r.Name, &r.URI, &config, &createdAt); err != nil {
			return nil, err
		}
		if config.Valid {
			r.Config = config.String
		}
		r.CreatedAt = parseTime(createdAt, "resource.CreatedAt")
		resources = append(resources, &r)
	}
	if resources == nil {
		resources = []*domain.ProjectResource{}
	}
	return resources, rows.Err()
}

func (s *SQLiteStore) FindResourceByURI(ctx context.Context, resourceType domain.ResourceType, uri string) (*domain.ProjectResource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, type, name, uri, config, created_at
		 FROM project_resources WHERE type = ? AND uri = ?`, string(resourceType), uri)

	var r domain.ProjectResource
	var config sql.NullString
	var createdAt string

	err := row.Scan(&r.ID, &r.ProjectID, &r.Type, &r.Name, &r.URI, &config, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if config.Valid {
		r.Config = config.String
	}
	r.CreatedAt = parseTime(createdAt, "resource.CreatedAt")
	return &r, nil
}

func (s *SQLiteStore) DeleteResource(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_resources WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) CreateConfigSource(ctx context.Context, source *domain.ConfigSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !source.SourceType.Valid() {
		return fmt.Errorf("invalid config source type: %s", source.SourceType)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO config_sources (id, project_id, source_type, source_path, content_hash, validation_status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		source.ID, source.ProjectID, string(source.SourceType), source.SourcePath, source.ContentHash, string(source.ValidationStatus), formatTime(source.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetConfigSource(ctx context.Context, id string) (*domain.ConfigSource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, source_type, source_path, content_hash, validation_status, created_at FROM config_sources WHERE id = ?`, id)

	var cs domain.ConfigSource
	var createdAt string
	err := row.Scan(&cs.ID, &cs.ProjectID, &cs.SourceType, &cs.SourcePath, &cs.ContentHash, &cs.ValidationStatus, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	cs.CreatedAt = parseTime(createdAt, "configSource.CreatedAt")
	return &cs, nil
}

func (s *SQLiteStore) ListConfigSources(ctx context.Context, projectID string) ([]*domain.ConfigSource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, source_type, source_path, content_hash, validation_status, created_at FROM config_sources WHERE project_id = ? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sources []*domain.ConfigSource
	for rows.Next() {
		var cs domain.ConfigSource
		var createdAt string
		if err := rows.Scan(&cs.ID, &cs.ProjectID, &cs.SourceType, &cs.SourcePath, &cs.ContentHash, &cs.ValidationStatus, &createdAt); err != nil {
			return nil, err
		}
		cs.CreatedAt = parseTime(createdAt, "configSource.CreatedAt")
		sources = append(sources, &cs)
	}
	if sources == nil {
		sources = []*domain.ConfigSource{}
	}
	return sources, rows.Err()
}

func (s *SQLiteStore) CreateConfigSnapshot(ctx context.Context, snapshot *domain.EffectiveConfigSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO effective_config_snapshots (id, project_id, source_ids, resolved_config, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		snapshot.ID, snapshot.ProjectID, snapshot.SourceIDs, snapshot.ResolvedConfig, formatTime(snapshot.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetConfigSnapshot(ctx context.Context, id string) (*domain.EffectiveConfigSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, source_ids, resolved_config, created_at FROM effective_config_snapshots WHERE id = ?`, id)

	var snap domain.EffectiveConfigSnapshot
	var createdAt string
	err := row.Scan(&snap.ID, &snap.ProjectID, &snap.SourceIDs, &snap.ResolvedConfig, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	snap.CreatedAt = parseTime(createdAt, "configSnapshot.CreatedAt")
	return &snap, nil
}

func (s *SQLiteStore) ListConfigSnapshots(ctx context.Context, projectID string) ([]*domain.EffectiveConfigSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, source_ids, resolved_config, created_at FROM effective_config_snapshots WHERE project_id = ? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var snapshots []*domain.EffectiveConfigSnapshot
	for rows.Next() {
		var snap domain.EffectiveConfigSnapshot
		var createdAt string
		if err := rows.Scan(&snap.ID, &snap.ProjectID, &snap.SourceIDs, &snap.ResolvedConfig, &createdAt); err != nil {
			return nil, err
		}
		snap.CreatedAt = parseTime(createdAt, "configSnapshot.CreatedAt")
		snapshots = append(snapshots, &snap)
	}
	if snapshots == nil {
		snapshots = []*domain.EffectiveConfigSnapshot{}
	}
	return snapshots, rows.Err()
}

func (s *SQLiteStore) CreateSessionInvocation(ctx context.Context, inv *domain.SessionInvocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_invocations (id, session_id, project_id, runner_id, harness_version, cli_profile_ref, agent_profile_ref, effective_config_snapshot_id, worktree_path, worktree_ref, resource_id, base_ref, cleanup_status, generated_config_refs, generated_config_hashes, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inv.ID, inv.SessionID, inv.ProjectID, inv.RunnerID, inv.HarnessVersion, inv.CLIProfileRef, inv.AgentProfileRef,
		inv.EffectiveConfigSnapshotID, inv.WorktreePath, inv.WorktreeRef, inv.ResourceID, inv.BaseRef, inv.CleanupStatus,
		inv.GeneratedConfigRefs, inv.GeneratedConfigHashes,
		formatTime(inv.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetSessionInvocation(ctx context.Context, id string) (*domain.SessionInvocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, session_id, project_id, runner_id, harness_version, cli_profile_ref, agent_profile_ref, effective_config_snapshot_id, worktree_path, worktree_ref, resource_id, base_ref, cleanup_status, generated_config_refs, generated_config_hashes, created_at
		 FROM session_invocations WHERE id = ?`, id)

	var inv domain.SessionInvocation
	var effectiveConfigSnapshotID, worktreePath, worktreeRef, resourceID, baseRef, cleanupStatus, generatedConfigRefs, generatedConfigHashes sql.NullString
	var createdAt string

	err := row.Scan(&inv.ID, &inv.SessionID, &inv.ProjectID, &inv.RunnerID, &inv.HarnessVersion, &inv.CLIProfileRef, &inv.AgentProfileRef,
		&effectiveConfigSnapshotID, &worktreePath, &worktreeRef, &resourceID, &baseRef, &cleanupStatus, &generatedConfigRefs, &generatedConfigHashes,
		&createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if effectiveConfigSnapshotID.Valid {
		inv.EffectiveConfigSnapshotID = effectiveConfigSnapshotID.String
	}
	if worktreePath.Valid {
		inv.WorktreePath = worktreePath.String
	}
	if worktreeRef.Valid {
		inv.WorktreeRef = worktreeRef.String
	}
	if resourceID.Valid {
		inv.ResourceID = resourceID.String
	}
	if baseRef.Valid {
		inv.BaseRef = baseRef.String
	}
	if cleanupStatus.Valid {
		inv.CleanupStatus = cleanupStatus.String
	}
	if generatedConfigRefs.Valid {
		inv.GeneratedConfigRefs = generatedConfigRefs.String
	}
	if generatedConfigHashes.Valid {
		inv.GeneratedConfigHashes = generatedConfigHashes.String
	}
	inv.CreatedAt = parseTime(createdAt, "sessionInvocation.CreatedAt")
	return &inv, nil
}

func (s *SQLiteStore) ListSessionInvocations(ctx context.Context, sessionID string) ([]*domain.SessionInvocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, project_id, runner_id, harness_version, cli_profile_ref, agent_profile_ref, effective_config_snapshot_id, worktree_path, worktree_ref, resource_id, base_ref, cleanup_status, generated_config_refs, generated_config_hashes, created_at
		 FROM session_invocations WHERE session_id = ? ORDER BY created_at DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var invocations []*domain.SessionInvocation
	for rows.Next() {
		var inv domain.SessionInvocation
		var effectiveConfigSnapshotID, worktreePath, worktreeRef, resourceID, baseRef, cleanupStatus, generatedConfigRefs, generatedConfigHashes sql.NullString
		var createdAt string

		if err := rows.Scan(&inv.ID, &inv.SessionID, &inv.ProjectID, &inv.RunnerID, &inv.HarnessVersion, &inv.CLIProfileRef, &inv.AgentProfileRef,
			&effectiveConfigSnapshotID, &worktreePath, &worktreeRef, &resourceID, &baseRef, &cleanupStatus, &generatedConfigRefs, &generatedConfigHashes,
			&createdAt); err != nil {
			return nil, err
		}
		if effectiveConfigSnapshotID.Valid {
			inv.EffectiveConfigSnapshotID = effectiveConfigSnapshotID.String
		}
		if worktreePath.Valid {
			inv.WorktreePath = worktreePath.String
		}
		if worktreeRef.Valid {
			inv.WorktreeRef = worktreeRef.String
		}
		if resourceID.Valid {
			inv.ResourceID = resourceID.String
		}
		if baseRef.Valid {
			inv.BaseRef = baseRef.String
		}
		if cleanupStatus.Valid {
			inv.CleanupStatus = cleanupStatus.String
		}
		if generatedConfigRefs.Valid {
			inv.GeneratedConfigRefs = generatedConfigRefs.String
		}
		if generatedConfigHashes.Valid {
			inv.GeneratedConfigHashes = generatedConfigHashes.String
		}
		inv.CreatedAt = parseTime(createdAt, "sessionInvocation.CreatedAt")
		invocations = append(invocations, &inv)
	}
	if invocations == nil {
		invocations = []*domain.SessionInvocation{}
	}
	return invocations, rows.Err()
}

func (s *SQLiteStore) CreateSessionResult(ctx context.Context, result *domain.SessionResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !result.CollectorType.Valid() {
		return fmt.Errorf("invalid collector type: %s", result.CollectorType)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_results (id, session_id, project_id, collector_type, status, summary, result_data, exit_code, started_at, ended_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		result.ID, result.SessionID, result.ProjectID, string(result.CollectorType),
		result.Status, result.Summary, result.ResultData,
		nullInt(result.ExitCode),
		nullTime(result.StartedAt), nullTime(result.EndedAt),
		formatTime(result.CreatedAt),
	)
	return err
}

func (s *SQLiteStore) GetSessionResult(ctx context.Context, id string) (*domain.SessionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRowContext(ctx,
		`SELECT id, session_id, project_id, collector_type, status, summary, result_data, exit_code, started_at, ended_at, created_at
		 FROM session_results WHERE id = ?`, id)

	var sr domain.SessionResult
	var summary, resultData sql.NullString
	var exitCode sql.NullInt64
	var startedAt, endedAt, createdAt sql.NullString

	err := row.Scan(&sr.ID, &sr.SessionID, &sr.ProjectID, &sr.CollectorType, &sr.Status, &summary, &resultData, &exitCode, &startedAt, &endedAt, &createdAt)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if summary.Valid {
		sr.Summary = summary.String
	}
	if resultData.Valid {
		sr.ResultData = resultData.String
	}
	if exitCode.Valid {
		code := int(exitCode.Int64)
		sr.ExitCode = &code
	}
	if sT, err := scanTime(startedAt); err == nil {
		sr.StartedAt = sT
	}
	if eT, err := scanTime(endedAt); err == nil {
		sr.EndedAt = eT
	}
	if t, err := scanTime(createdAt); err == nil && t != nil {
		sr.CreatedAt = *t
	}
	return &sr, nil
}

func (s *SQLiteStore) ListSessionResults(ctx context.Context, sessionID string) ([]*domain.SessionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, project_id, collector_type, status, summary, result_data, exit_code, started_at, ended_at, created_at
		 FROM session_results WHERE session_id = ? ORDER BY created_at DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []*domain.SessionResult
	for rows.Next() {
		var sr domain.SessionResult
		var summary, resultData sql.NullString
		var exitCode sql.NullInt64
		var startedAt, endedAt, createdAt sql.NullString

		if err := rows.Scan(&sr.ID, &sr.SessionID, &sr.ProjectID, &sr.CollectorType, &sr.Status, &summary, &resultData, &exitCode, &startedAt, &endedAt, &createdAt); err != nil {
			return nil, err
		}
		if summary.Valid {
			sr.Summary = summary.String
		}
		if resultData.Valid {
			sr.ResultData = resultData.String
		}
		if exitCode.Valid {
			code := int(exitCode.Int64)
			sr.ExitCode = &code
		}
		if sT, err := scanTime(startedAt); err == nil {
			sr.StartedAt = sT
		}
		if eT, err := scanTime(endedAt); err == nil {
			sr.EndedAt = eT
		}
		if t, err := scanTime(createdAt); err == nil && t != nil {
			sr.CreatedAt = *t
		}
		results = append(results, &sr)
	}
	if results == nil {
		results = []*domain.SessionResult{}
	}
	return results, rows.Err()
}

func (s *SQLiteStore) CreateStreamRecord(ctx context.Context, record *domain.StreamRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !record.StreamType.Valid() {
		return fmt.Errorf("invalid stream type: %s", record.StreamType)
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO stream_records (id, session_id, project_id, stream_type, sequence, content, redacted, byte_offset_start, byte_offset_end, log_ref, timestamp)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.SessionID, record.ProjectID, string(record.StreamType), record.Sequence, record.Content, record.Redacted, record.ByteOffsetStart, record.ByteOffsetEnd, record.LogRef, formatTime(record.Timestamp),
	)
	return err
}

func (s *SQLiteStore) ListStreamRecords(ctx context.Context, sessionID string, limit, offset int) ([]*domain.StreamRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, session_id, project_id, stream_type, sequence, content, redacted, byte_offset_start, byte_offset_end, log_ref, timestamp FROM stream_records WHERE session_id = ? ORDER BY sequence ASC`
	var args []interface{}
	args = append(args, sessionID)

	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	if offset > 0 {
		query += " OFFSET ?"
		args = append(args, offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []*domain.StreamRecord
	for rows.Next() {
		var sr domain.StreamRecord
		var timestamp string
		if err := rows.Scan(&sr.ID, &sr.SessionID, &sr.ProjectID, &sr.StreamType, &sr.Sequence, &sr.Content, &sr.Redacted, &sr.ByteOffsetStart, &sr.ByteOffsetEnd, &sr.LogRef, &timestamp); err != nil {
			return nil, err
		}
		sr.Timestamp = parseTime(timestamp, "streamRecord.Timestamp")
		records = append(records, &sr)
	}
	if records == nil {
		records = []*domain.StreamRecord{}
	}
	return records, rows.Err()
}

func (s *SQLiteStore) SetProjectID(_ context.Context, _ string) error {
	return nil
}
