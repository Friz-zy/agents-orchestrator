package v2

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type TransitionService struct {
	store storage.Store
}

func NewTransitionService(store storage.Store) *TransitionService {
	return &TransitionService{store: store}
}

func (s *TransitionService) TransitionTask(ctx context.Context, taskID string, actor string, targetStatus domain.TaskStatus) error {
	task, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if !task.Status.CanTransitionTo(targetStatus) {
		return fmt.Errorf("invalid transition: %s -> %s", task.Status, targetStatus)
	}
	if targetStatus == domain.TaskStatusDone && (actor == "agent" || strings.HasPrefix(actor, "agent:")) {
		return fmt.Errorf("agent cannot transition task to done")
	}
	if err := s.store.UpdateTaskStatus(ctx, taskID, targetStatus); err != nil {
		return fmt.Errorf("update task status: %w", err)
	}
	projectID := ""
	if task.ProjectID != nil {
		projectID = *task.ProjectID
	}
	s.emitEvent(ctx, projectID, domain.EventTaskStatusChanged, "task", taskID, actor, fmt.Sprintf(`{"from":"%s","to":"%s"}`, task.Status, targetStatus))
	return nil
}

func (s *TransitionService) TransitionSession(ctx context.Context, sessionID string, actor string, targetStatus domain.SessionStatus) error {
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if !session.Status.CanTransitionTo(targetStatus) {
		return fmt.Errorf("invalid transition: %s -> %s", session.Status, targetStatus)
	}
	if targetStatus == domain.SessionStatusSucceeded {
		if actor == "agent" || strings.HasPrefix(actor, "agent:") {
			return fmt.Errorf("agent cannot mark session as succeeded — use review status instead")
		}
	}
	if err := s.store.UpdateSessionStatus(ctx, sessionID, targetStatus); err != nil {
		return fmt.Errorf("update session status: %w", err)
	}
	projectID := ""
	if session.ProjectID != nil {
		projectID = *session.ProjectID
	}
	s.emitEvent(ctx, projectID, sessionTransitionEvent(targetStatus), "session", sessionID, actor, fmt.Sprintf(`{"from":"%s","to":"%s"}`, session.Status, targetStatus))
	return nil
}

func sessionTransitionEvent(targetStatus domain.SessionStatus) domain.EventType {
	switch targetStatus {
	case domain.SessionStatusRunning:
		return domain.EventSessionStarted
	case domain.SessionStatusSucceeded:
		return domain.EventSessionCompleted
	case domain.SessionStatusFailed:
		return domain.EventSessionFailed
	case domain.SessionStatusTimedOut:
		return domain.EventSessionTimedOut
	default:
		return domain.EventSessionStarted
	}
}

func (s *TransitionService) OnSessionSucceeded(ctx context.Context, sessionID, taskID string, isAutonomous, allowAgentDone bool) error {
	if !isAutonomous {
		s.emitEvent(ctx, "", domain.EventTaskStatusChanged, "session", sessionID, "system",
			fmt.Sprintf(`{"task_id":"%s","autonomous":false,"decision":"no_status_change"}`, taskID))
		return nil
	}
	targetStatus := domain.TaskStatusReview
	decision := "review"
	if allowAgentDone {
		targetStatus = domain.TaskStatusDone
		decision = "done"
	}
	task, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if !task.Status.CanTransitionTo(targetStatus) {
		return fmt.Errorf("invalid transition: %s -> %s", task.Status, targetStatus)
	}
	if err := s.store.UpdateTaskStatus(ctx, taskID, targetStatus); err != nil {
		return fmt.Errorf("update task status: %w", err)
	}
	projectID := ""
	if task.ProjectID != nil {
		projectID = *task.ProjectID
	}
	s.emitEvent(ctx, projectID, domain.EventTaskStatusChanged, "task", taskID, "system",
		fmt.Sprintf(`{"from":"%s","to":"%s","session_id":"%s","autonomous":true,"decision":"%s"}`, task.Status, targetStatus, sessionID, decision))
	return nil
}

func (s *TransitionService) RecordAgentRequest(ctx context.Context, sessionID, action, payload string) error {
	s.emitEvent(ctx, "", domain.EventAgentRequested, "session", sessionID, "agent",
		fmt.Sprintf(`{"action":"%s","payload":%q}`, action, payload))
	return nil
}

func (s *TransitionService) RecordAgentRejection(ctx context.Context, sessionID, action, reason string) error {
	s.emitEvent(ctx, "", domain.EventAgentRejected, "session", sessionID, "agent",
		fmt.Sprintf(`{"action":"%s","reason":%q}`, action, reason))
	return nil
}

// ProposeChildTask creates a child task on behalf of an agent session.
// When asDraft is true the task is created in the backlog (draft) status
// instead of ready, reflecting a "draft" child_task_create policy.
func (s *TransitionService) ProposeChildTask(ctx context.Context, sessionID, parentTaskID, projectID, title, description string, asDraft bool) (*domain.Task, error) {
	id, err := idpkg.New()
	if err != nil {
		return nil, fmt.Errorf("generate task id: %w", err)
	}
	now := time.Now()
	status := domain.TaskStatusReady
	if asDraft {
		status = domain.TaskStatusBacklog
	}
	pid := projectID
	ppid := parentTaskID
	task := &domain.Task{
		ID:          id,
		ProjectID:   &pid,
		Kind:        domain.TaskKindSubtask,
		Title:       title,
		Description: description,
		Status:      status,
		ParentID:    &ppid,
		Source:      domain.TaskSourceAgent,
		CreatedBy:   "agent:" + sessionID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.store.CreateTask(ctx, task); err != nil {
		return nil, fmt.Errorf("create child task: %w", err)
	}
	s.emitEvent(ctx, projectID, domain.EventTaskCreated, "task", id, "agent:"+sessionID,
		fmt.Sprintf(`{"parent_task_id":%q,"draft":%t}`, parentTaskID, asDraft))
	return task, nil
}

// SpawnChildSession creates a child agent session on behalf of a parent session.
// When pendingApproval is true an approval gate is created and the session
// remains queued until a human decides, reflecting an "approval_required"
// child_session_spawn policy.
func (s *TransitionService) SpawnChildSession(ctx context.Context, parentSessionID, taskID, projectID, agentProfileRef, runnerRef, mode string, pendingApproval bool) (*domain.AgentSession, error) {
	id, err := idpkg.New()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}
	now := time.Now()
	sessMode := domain.SessionMode(mode)
	if !sessMode.Valid() {
		sessMode = domain.SessionModeAutonomous
	}
	pid := projectID
	psid := parentSessionID
	sess := &domain.AgentSession{
		ID:              id,
		ProjectID:       &pid,
		TaskID:          taskID,
		ParentSessionID: &psid,
		AgentProfileRef: agentProfileRef,
		RunnerRef:       runnerRef,
		Mode:            sessMode,
		Status:          domain.SessionStatusQueued,
		CreatedBy:       "agent:" + parentSessionID,
		CreatedAt:       now,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return nil, fmt.Errorf("create child session: %w", err)
	}
	s.emitEvent(ctx, projectID, domain.EventSessionChildReq, "session", id, "agent:"+parentSessionID,
		fmt.Sprintf(`{"parent_session_id":%q,"task_id":%q,"pending_approval":%t}`, parentSessionID, taskID, pendingApproval))
	if pendingApproval {
		if _, err := s.RequestApproval(ctx, taskID, id, projectID, "child session spawn requires approval", "agent:"+parentSessionID); err != nil {
			return nil, fmt.Errorf("create spawn approval: %w", err)
		}
	}
	return sess, nil
}

func (s *TransitionService) CreateAuditRecord(ctx context.Context, record domain.AuditRecord) error {
	if record.ID == "" {
		id, err := idpkg.New()
		if err != nil {
			return fmt.Errorf("generate audit id: %w", err)
		}
		record.ID = id
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = time.Now()
	}
	if err := s.store.CreateAuditRecord(ctx, &record); err != nil {
		return fmt.Errorf("create audit record: %w", err)
	}
	return nil
}

func (s *TransitionService) RequestApproval(ctx context.Context, taskID, sessionID, projectID, comment string, actor string) (*domain.Approval, error) {
	id, _ := idpkg.New()
	now := time.Now()
	approval := &domain.Approval{
		ID:        id,
		ProjectID: &projectID,
		TaskID:    &taskID,
		SessionID: &sessionID,
		Status:    domain.ApprovalStatusPending,
		Comment:   comment,
		Actor:     actor,
		CreatedAt: now,
		DecidedAt: nil,
	}
	if err := s.store.CreateApproval(ctx, approval); err != nil {
		return nil, fmt.Errorf("create approval: %w", err)
	}
	s.emitEvent(ctx, projectID, domain.EventApprovalRequested, "approval", id, actor, fmt.Sprintf(`{"task_id":"%s","session_id":"%s"}`, taskID, sessionID))
	return approval, nil
}

func (s *TransitionService) DecideApproval(ctx context.Context, approvalID string, actor string, targetStatus domain.ApprovalStatus, comment string) error {
	approval, err := s.store.GetApproval(ctx, approvalID)
	if err != nil {
		return fmt.Errorf("get approval: %w", err)
	}
	if actor == "agent" || strings.HasPrefix(actor, "agent:") {
		return fmt.Errorf("agent cannot decide approvals")
	}
	approval.Status = targetStatus
	approval.Actor = actor
	approval.Comment = comment
	now := time.Now()
	approval.DecidedAt = &now
	if err := s.store.UpdateApproval(ctx, approval); err != nil {
		return fmt.Errorf("update approval: %w", err)
	}
	eventType := domain.EventApprovalApproved
	if targetStatus == domain.ApprovalStatusRejected || targetStatus == domain.ApprovalStatusFeedback {
		eventType = domain.EventApprovalRejected
	}
	projectID := ""
	if approval.ProjectID != nil {
		projectID = *approval.ProjectID
	}
	s.emitEvent(ctx, projectID, eventType, "approval", approvalID, actor, fmt.Sprintf(`{"status":"%s"}`, targetStatus))
	return nil
}

func (s *TransitionService) emitEvent(ctx context.Context, projectID string, eventType domain.EventType, subjectType, subjectID, actor string, payload string) {
	prevHash, _ := s.store.GetLastEventHash(ctx)
	id, _ := idpkg.New()
	event := &domain.Event{
		ID:          id,
		ProjectID:   &projectID,
		Type:        eventType,
		SubjectType: subjectType,
		SubjectID:   subjectID,
		ActorType:   actorTypeFor(actor),
		ActorID:     actor,
		OccurredAt:  time.Now(),
		Payload:     payload,
		PrevHash:    prevHash,
	}
	_ = s.store.AppendEvent(ctx, event)
}

func actorTypeFor(actor string) domain.ActorType {
	if actor == "agent" || strings.HasPrefix(actor, "agent:") {
		return domain.ActorTypeAgent
	}
	return domain.ActorTypeSystem
}
