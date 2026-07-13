package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	runnerv2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
	"github.com/rzv/agents-orchestrator/internal/storage"
	transv2 "github.com/rzv/agents-orchestrator/internal/transition/v2"
)

type SessionManager struct {
	store      storage.Store
	trans      *transv2.TransitionService
	runner     runnerv2.Runner
	staleAfter time.Duration
}

func NewSessionManager(store storage.Store, trans *transv2.TransitionService, staleAfter time.Duration) *SessionManager {
	if staleAfter <= 0 {
		staleAfter = 1 * time.Hour
	}
	return &SessionManager{
		store:      store,
		trans:      trans,
		staleAfter: staleAfter,
	}
}

// SetRunner attaches the runner used to reconcile live session state. When set,
// ReconcileRunnerState consults the runner instead of relying solely on the
// stale-after timeout.
func (m *SessionManager) SetRunner(r runnerv2.Runner) {
	m.runner = r
}

func (m *SessionManager) StartSession(ctx context.Context, session *domain.AgentSession) error {
	if session.Status != domain.SessionStatusQueued {
		return fmt.Errorf("session must be queued to start, got %s", session.Status)
	}
	return m.trans.TransitionSession(ctx, session.ID, "system", domain.SessionStatusStarting)
}

func (m *SessionManager) MarkRunning(ctx context.Context, sessionID string, runnerID string) error {
	session, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if session.Status != domain.SessionStatusStarting {
		return fmt.Errorf("session must be starting, got %s", session.Status)
	}
	now := time.Now()
	session.StartedAt = &now
	session.Status = domain.SessionStatusRunning
	if err := m.store.UpdateSession(ctx, session); err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	return nil
}

func (m *SessionManager) MarkCompleted(ctx context.Context, sessionID string, exitCode int) error {
	session, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if !session.Status.CanTransitionTo(domain.SessionStatusSucceeded) &&
		!session.Status.CanTransitionTo(domain.SessionStatusFailed) {
		return fmt.Errorf("session %s cannot complete from %s", sessionID, session.Status)
	}

	// Determine the target status. A structured result file (if available and
	// parseable) takes precedence over the raw exit code, per the result axis.
	targetStatus, resultStatus := resolveCompletionStatus(session, exitCode)

	now := time.Now()
	session.EndedAt = &now
	session.ExitCode = &exitCode
	session.Status = targetStatus
	session.StatusDetail = fmt.Sprintf("exit_code=%d", exitCode)
	if resultStatus != "" {
		session.StatusDetail = fmt.Sprintf("result=%s; exit_code=%d", resultStatus, exitCode)
	}
	session.RunnerPhase = runnerPhaseForStatus(targetStatus)
	session.AgentActivity = agentActivityForStatus(targetStatus, resultStatus)

	if err := m.store.UpdateSession(ctx, session); err != nil {
		return fmt.Errorf("update session: %w", err)
	}

	if targetStatus == domain.SessionStatusSucceeded && session.Mode == domain.SessionModeAutonomous {
		if err := m.trans.TransitionTask(ctx, session.TaskID, "system", domain.TaskStatusReview); err != nil {
			return fmt.Errorf("transition task to review: %w", err)
		}
	}

	return nil
}

// resolveCompletionStatus maps a session result file (when present) and exit
// code to a terminal session status. It returns the resolved status along with
// the raw result-file status string (empty when no result file was used).
func resolveCompletionStatus(session *domain.AgentSession, exitCode int) (domain.SessionStatus, string) {
	if rs, ok := parseResultFileStatus(session.ResultRef); ok {
		switch rs {
		case "success":
			return domain.SessionStatusSucceeded, rs
		case "failure":
			return domain.SessionStatusFailed, rs
		case "canceled":
			return domain.SessionStatusCanceled, rs
		case "timed_out":
			return domain.SessionStatusTimedOut, rs
		case "needs_input":
			return domain.SessionStatusWaitingForInput, rs
		}
	}
	if exitCode != 0 {
		return domain.SessionStatusFailed, ""
	}
	return domain.SessionStatusSucceeded, ""
}

type resultFilePayload struct {
	Status string `json:"status"`
}

// parseResultFileStatus reads the session result file (if ResultRef points to a
// readable JSON file) and returns its status field.
func parseResultFileStatus(resultRef string) (string, bool) {
	if resultRef == "" {
		return "", false
	}
	data, err := readResultFile(resultRef)
	if err != nil {
		return "", false
	}
	var rf resultFilePayload
	if err := json.Unmarshal(data, &rf); err != nil {
		return "", false
	}
	if rf.Status == "" {
		return "", false
	}
	return rf.Status, true
}

func runnerPhaseForStatus(status domain.SessionStatus) string {
	switch status {
	case domain.SessionStatusSucceeded:
		return "completed"
	case domain.SessionStatusFailed, domain.SessionStatusTimedOut:
		return "failed"
	case domain.SessionStatusCanceled:
		return "canceled"
	case domain.SessionStatusWaitingForInput:
		return "running"
	default:
		return string(status)
	}
}

func agentActivityForStatus(status domain.SessionStatus, resultStatus string) string {
	if resultStatus != "" {
		return "result_" + resultStatus
	}
	switch status {
	case domain.SessionStatusSucceeded:
		return "process_exited"
	case domain.SessionStatusFailed, domain.SessionStatusTimedOut:
		return "process_exited"
	default:
		return "process_exited"
	}
}

func (m *SessionManager) MarkFailed(ctx context.Context, sessionID string, reason string) error {
	session, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if !session.Status.CanTransitionTo(domain.SessionStatusFailed) {
		return fmt.Errorf("invalid transition: %s -> %s", session.Status, domain.SessionStatusFailed)
	}

	prevStatus := session.Status
	now := time.Now()
	session.EndedAt = &now
	session.Status = domain.SessionStatusFailed
	session.StatusDetail = reason
	session.RunnerPhase = "failed"
	session.AgentActivity = "failed"

	if err := m.store.UpdateSession(ctx, session); err != nil {
		return fmt.Errorf("update session: %w", err)
	}

	m.emitSessionEvent(ctx, session, domain.EventSessionFailed, map[string]string{
		"from":   string(prevStatus),
		"to":     string(domain.SessionStatusFailed),
		"reason": reason,
	})
	return nil
}

func (m *SessionManager) MarkTimedOut(ctx context.Context, sessionID string) error {
	return m.trans.TransitionSession(ctx, sessionID, "system", domain.SessionStatusTimedOut)
}

func (m *SessionManager) Cancel(ctx context.Context, sessionID string) error {
	return m.trans.TransitionSession(ctx, sessionID, "system", domain.SessionStatusCanceled)
}

// Retry creates a new AgentSession attempt preserving all prior logs/artifacts/results.
func (m *SessionManager) Retry(ctx context.Context, originalSessionID string) (*domain.AgentSession, error) {
	original, err := m.store.GetSession(ctx, originalSessionID)
	if err != nil {
		return nil, fmt.Errorf("get original session: %w", err)
	}

	newID, err := idpkg.New()
	if err != nil {
		return nil, fmt.Errorf("generate retry session id: %w", err)
	}

	newSession := *original
	newSession.ID = newID
	newSession.Status = domain.SessionStatusQueued
	parentID := original.ID
	newSession.ParentSessionID = &parentID
	newSession.ExitCode = nil
	newSession.StartedAt = nil
	newSession.EndedAt = nil
	newSession.LogRef = ""
	newSession.TranscriptRef = ""
	newSession.ResultRef = ""
	newSession.StatusDetail = fmt.Sprintf("retry of %s", originalSessionID)
	newSession.CreatedAt = time.Now()

	if err := m.store.CreateSession(ctx, &newSession); err != nil {
		return nil, fmt.Errorf("create retry session: %w", err)
	}

	return &newSession, nil
}

// ReconcileStaleSessions finds and fixes sessions that appear stuck.
func (m *SessionManager) ReconcileStaleSessions(ctx context.Context) ([]string, error) {
	sessions, err := m.store.ListSessions(ctx, storage.SessionFilter{
		Limit: 100,
	})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}

	var reconciled []string
	for _, session := range sessions {
		if session.Status == domain.SessionStatusRunning || session.Status == domain.SessionStatusStarting {
			if session.StartedAt != nil && time.Since(*session.StartedAt) > m.staleAfter {
				reason := fmt.Sprintf("stale session (no activity for %s)", time.Since(*session.StartedAt).Round(time.Second))
				if err := m.trans.TransitionSession(ctx, session.ID, "system", domain.SessionStatusTimedOut); err != nil {
					return reconciled, fmt.Errorf("reconcile session %s: %w", session.ID, err)
				}
				m.emitReconcileEvent(ctx, session, domain.SessionStatusTimedOut, reason)
				reconciled = append(reconciled, session.ID)
			}
		}
	}

	return reconciled, nil
}

// ReconcileRunnerState checks if a runner's managed session is still alive.
// When a runner has been attached via SetRunner, it consults the runner's
// Reconcile method and maps the result onto session status. Otherwise it falls
// back to a stale-after timeout.
func (m *SessionManager) ReconcileRunnerState(ctx context.Context, session *domain.AgentSession) (domain.SessionStatus, error) {
	if m.runner != nil && session != nil &&
		(session.Status == domain.SessionStatusStarting || session.Status == domain.SessionStatusRunning) {
		return m.reconcileWithRunner(ctx, session)
	}

	// Fallback: legacy stale-after timeout.
	switch session.Status {
	case domain.SessionStatusStarting, domain.SessionStatusRunning:
		if session.StartedAt != nil && time.Since(*session.StartedAt) > m.staleAfter {
			if err := m.trans.TransitionSession(ctx, session.ID, "system", domain.SessionStatusTimedOut); err != nil {
				return session.Status, err
			}
			reason := fmt.Sprintf("stale session (no activity for %s)", time.Since(*session.StartedAt).Round(time.Second))
			m.emitReconcileEvent(ctx, session, domain.SessionStatusTimedOut, reason)
			return domain.SessionStatusTimedOut, nil
		}
	}
	return session.Status, nil
}

func (m *SessionManager) reconcileWithRunner(ctx context.Context, session *domain.AgentSession) (domain.SessionStatus, error) {
	res, err := m.runner.Reconcile(ctx, session.ID)
	if err != nil {
		reason := fmt.Sprintf("reconcile error: %v", err)
		if merr := m.MarkFailed(ctx, session.ID, reason); merr != nil {
			return session.Status, fmt.Errorf("mark failed after reconcile error: %w", merr)
		}
		m.emitReconcileEvent(ctx, session, domain.SessionStatusFailed, reason)
		return domain.SessionStatusFailed, nil
	}
	if res == nil {
		reason := "reconcile returned no result"
		_ = m.MarkFailed(ctx, session.ID, reason)
		m.emitReconcileEvent(ctx, session, domain.SessionStatusFailed, reason)
		return domain.SessionStatusFailed, nil
	}

	// Record the runner-reported phase/activity regardless of the outcome.
	_ = m.persistRunnerPhase(ctx, session, res)

	switch res.Status {
	case runnerv2.ReconcileStatusRunning:
		m.emitReconcileEvent(ctx, session, domain.SessionStatusRunning, "runner reports running: "+res.Activity)
		return domain.SessionStatusRunning, nil
	case runnerv2.ReconcileStatusCompleted:
		m.emitReconcileEvent(ctx, session, domain.SessionStatusSucceeded, "runner reports completed: "+res.Activity)
		if err := m.MarkCompleted(ctx, session.ID, 0); err != nil {
			return session.Status, fmt.Errorf("mark completed after reconcile: %w", err)
		}
		return domain.SessionStatusSucceeded, nil
	case runnerv2.ReconcileStatusFailed:
		reason := "runner reports failed"
		if res.Detail != "" {
			reason = "runner reports failed: " + res.Detail
		}
		m.emitReconcileEvent(ctx, session, domain.SessionStatusFailed, reason)
		if err := m.MarkFailed(ctx, session.ID, reason); err != nil {
			return session.Status, fmt.Errorf("mark failed after reconcile: %w", err)
		}
		return domain.SessionStatusFailed, nil
	default: // unknown
		reason := "runner reports unknown status"
		if res.Detail != "" {
			reason = "runner reports unknown status: " + res.Detail
		}
		m.emitReconcileEvent(ctx, session, domain.SessionStatusFailed, reason)
		if err := m.MarkFailed(ctx, session.ID, reason); err != nil {
			return session.Status, fmt.Errorf("mark failed after reconcile: %w", err)
		}
		return domain.SessionStatusFailed, nil
	}
}

// persistRunnerPhase stores the runner-reported phase/activity on the session
// so it is observable after reconciliation.
func (m *SessionManager) persistRunnerPhase(ctx context.Context, session *domain.AgentSession, res *runnerv2.ReconcileResult) error {
	latest, err := m.store.GetSession(ctx, session.ID)
	if err != nil {
		return err
	}
	changed := false
	if res.Phase != "" && latest.RunnerPhase != res.Phase {
		latest.RunnerPhase = res.Phase
		changed = true
	}
	if res.Activity != "" && latest.AgentActivity != res.Activity {
		latest.AgentActivity = res.Activity
		changed = true
	}
	if res.Detail != "" && latest.StatusDetail != res.Detail {
		latest.StatusDetail = res.Detail
		changed = true
	}
	if !changed {
		return nil
	}
	if err := m.store.UpdateSession(ctx, latest); err != nil {
		return fmt.Errorf("update session runner phase: %w", err)
	}
	*session = *latest
	return nil
}

// emitReconcileEvent records a reconciliation-specific event with the reason in
// its metadata payload.
func (m *SessionManager) emitReconcileEvent(ctx context.Context, session *domain.AgentSession, target domain.SessionStatus, reason string) {
	if session == nil {
		return
	}
	m.emitSessionEvent(ctx, session, domain.EventSessionReconciled, map[string]string{
		"activity": "reconcile",
		"from":     string(session.Status),
		"to":       string(target),
		"reason":   reason,
	})
}

// emitSessionEvent appends a session-scoped event with a JSON metadata payload.
func (m *SessionManager) emitSessionEvent(ctx context.Context, session *domain.AgentSession, eventType domain.EventType, meta map[string]string) {
	if session == nil {
		return
	}
	payload, _ := json.Marshal(meta)
	prevHash, _ := m.store.GetLastEventHash(ctx)
	id, _ := idpkg.New()
	projectID := ""
	if session.ProjectID != nil {
		projectID = *session.ProjectID
	}
	event := &domain.Event{
		ID:          id,
		ProjectID:   &projectID,
		Type:        eventType,
		SubjectType: "session",
		SubjectID:   session.ID,
		ActorType:   domain.ActorTypeSystem,
		ActorID:     "system",
		OccurredAt:  time.Now(),
		Payload:     string(payload),
		PrevHash:    prevHash,
	}
	_ = m.store.AppendEvent(ctx, event)
}

// readResultFile reads the result file referenced by a session. ResultRef may
// be a filesystem path or an opaque reference; only readable files are parsed.
func readResultFile(resultRef string) ([]byte, error) {
	return os.ReadFile(resultRef)
}
