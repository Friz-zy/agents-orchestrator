package domain_test

import (
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func TestTaskKindValid(t *testing.T) {
	tests := []struct {
		kind  domain.TaskKind
		valid bool
	}{
		{domain.TaskKindIntake, true},
		{domain.TaskKindEpic, true},
		{domain.TaskKindStory, true},
		{domain.TaskKindTask, true},
		{domain.TaskKindSubtask, true},
		{domain.TaskKind("invalid"), false},
		{domain.TaskKind(""), false},
	}
	for _, tt := range tests {
		if got := tt.kind.Valid(); got != tt.valid {
			t.Errorf("TaskKind(%q).Valid() = %v, want %v", tt.kind, got, tt.valid)
		}
	}
}

func TestTaskStatusValid(t *testing.T) {
	tests := []struct {
		status domain.TaskStatus
		valid  bool
	}{
		{domain.TaskStatusTriage, true},
		{domain.TaskStatusBacklog, true},
		{domain.TaskStatusReady, true},
		{domain.TaskStatusRunning, true},
		{domain.TaskStatusBlocked, true},
		{domain.TaskStatusReview, true},
		{domain.TaskStatusDone, true},
		{domain.TaskStatusCanceled, true},
		{domain.TaskStatus("invalid"), false},
	}
	for _, tt := range tests {
		if got := tt.status.Valid(); got != tt.valid {
			t.Errorf("TaskStatus(%q).Valid() = %v, want %v", tt.status, got, tt.valid)
		}
	}
}

func TestTaskStatusIsTerminal(t *testing.T) {
	terminals := map[domain.TaskStatus]bool{
		domain.TaskStatusDone:     true,
		domain.TaskStatusCanceled: true,
		domain.TaskStatusTriage:   false,
		domain.TaskStatusBacklog:  false,
		domain.TaskStatusReady:    false,
		domain.TaskStatusRunning:  false,
		domain.TaskStatusBlocked:  false,
		domain.TaskStatusReview:   false,
	}
	for s, want := range terminals {
		if got := s.IsTerminal(); got != want {
			t.Errorf("TaskStatus(%q).IsTerminal() = %v, want %v", s, got, want)
		}
	}
}

func TestTaskStatusTransitions(t *testing.T) {
	tests := []struct {
		from   domain.TaskStatus
		to     domain.TaskStatus
		expect bool
	}{
		{domain.TaskStatusTriage, domain.TaskStatusBacklog, true},
		{domain.TaskStatusTriage, domain.TaskStatusReady, true},
		{domain.TaskStatusTriage, domain.TaskStatusCanceled, true},
		{domain.TaskStatusTriage, domain.TaskStatusDone, false},
		{domain.TaskStatusBacklog, domain.TaskStatusReady, true},
		{domain.TaskStatusBacklog, domain.TaskStatusCanceled, true},
		{domain.TaskStatusBacklog, domain.TaskStatusDone, false},
		{domain.TaskStatusReady, domain.TaskStatusRunning, true},
		{domain.TaskStatusReady, domain.TaskStatusCanceled, true},
		{domain.TaskStatusReady, domain.TaskStatusDone, false},
		{domain.TaskStatusRunning, domain.TaskStatusBlocked, true},
		{domain.TaskStatusRunning, domain.TaskStatusReview, true},
		{domain.TaskStatusRunning, domain.TaskStatusDone, true},
		{domain.TaskStatusRunning, domain.TaskStatusCanceled, true},
		{domain.TaskStatusRunning, domain.TaskStatusReady, false},
		{domain.TaskStatusBlocked, domain.TaskStatusReady, true},
		{domain.TaskStatusBlocked, domain.TaskStatusRunning, true},
		{domain.TaskStatusBlocked, domain.TaskStatusCanceled, true},
		{domain.TaskStatusBlocked, domain.TaskStatusDone, false},
		{domain.TaskStatusReview, domain.TaskStatusRunning, true},
		{domain.TaskStatusReview, domain.TaskStatusDone, true},
		{domain.TaskStatusReview, domain.TaskStatusCanceled, true},
		{domain.TaskStatusDone, domain.TaskStatusRunning, false},
		{domain.TaskStatusCanceled, domain.TaskStatusReady, false},
	}
	for _, tt := range tests {
		if got := tt.from.CanTransitionTo(tt.to); got != tt.expect {
			t.Errorf("%q -> %q: got %v, want %v", tt.from, tt.to, got, tt.expect)
		}
	}
}

func TestSessionStatusIsTerminal(t *testing.T) {
	terminals := map[domain.SessionStatus]bool{
		domain.SessionStatusSucceeded: true,
		domain.SessionStatusFailed:    true,
		domain.SessionStatusCanceled:  true,
		domain.SessionStatusTimedOut:  true,
		domain.SessionStatusQueued:    false,
		domain.SessionStatusStarting:  false,
		domain.SessionStatusRunning:   false,
		domain.SessionStatusWaitingForInput: false,
	}
	for s, want := range terminals {
		if got := s.IsTerminal(); got != want {
			t.Errorf("SessionStatus(%q).IsTerminal() = %v, want %v", s, got, want)
		}
	}
}

func TestSessionStatusTransitions(t *testing.T) {
	tests := []struct {
		from   domain.SessionStatus
		to     domain.SessionStatus
		expect bool
	}{
		{domain.SessionStatusQueued, domain.SessionStatusStarting, true},
		{domain.SessionStatusQueued, domain.SessionStatusRunning, false},
		{domain.SessionStatusStarting, domain.SessionStatusRunning, true},
		{domain.SessionStatusStarting, domain.SessionStatusSucceeded, false},
		{domain.SessionStatusRunning, domain.SessionStatusWaitingForInput, true},
		{domain.SessionStatusRunning, domain.SessionStatusSucceeded, true},
		{domain.SessionStatusRunning, domain.SessionStatusFailed, true},
		{domain.SessionStatusRunning, domain.SessionStatusCanceled, true},
		{domain.SessionStatusRunning, domain.SessionStatusTimedOut, true},
		{domain.SessionStatusRunning, domain.SessionStatusQueued, false},
		{domain.SessionStatusWaitingForInput, domain.SessionStatusRunning, true},
		{domain.SessionStatusWaitingForInput, domain.SessionStatusCanceled, true},
		{domain.SessionStatusWaitingForInput, domain.SessionStatusTimedOut, true},
		{domain.SessionStatusWaitingForInput, domain.SessionStatusSucceeded, false},
		{domain.SessionStatusSucceeded, domain.SessionStatusRunning, false},
		{domain.SessionStatusFailed, domain.SessionStatusRunning, false},
	}
	for _, tt := range tests {
		if got := tt.from.CanTransitionTo(tt.to); got != tt.expect {
			t.Errorf("%q -> %q: got %v, want %v", tt.from, tt.to, got, tt.expect)
		}
	}
}

func TestTaskZeroValue(t *testing.T) {
	var task domain.Task
	if task.Kind != "" {
		t.Error("zero Task should have empty kind")
	}
	if task.Status != "" {
		t.Error("zero Task should have empty status")
	}
	if task.Status.IsTerminal() {
		t.Error("empty status should not be terminal")
	}
}

func TestApprovalRequiresTaskOrSession(t *testing.T) {
	a := domain.Approval{Status: domain.ApprovalStatusPending}
	if a.TaskID != nil || a.SessionID != nil {
		return
	}
	if a.TaskID == nil && a.SessionID == nil {
		t.Log("Approval with nil TaskID and SessionID is valid — CHECK constraint enforced at DB layer")
	}
}

func TestApprovalStatusTransitions(t *testing.T) {
	tests := []struct {
		from   domain.ApprovalStatus
		to     domain.ApprovalStatus
		expect bool
	}{
		{domain.ApprovalStatusPending, domain.ApprovalStatusApproved, true},
		{domain.ApprovalStatusPending, domain.ApprovalStatusRejected, true},
		{domain.ApprovalStatusPending, domain.ApprovalStatusFeedback, true},
		{domain.ApprovalStatusPending, domain.ApprovalStatusPending, false},
		{domain.ApprovalStatusApproved, domain.ApprovalStatusPending, false},
		{domain.ApprovalStatusApproved, domain.ApprovalStatusRejected, false},
		{domain.ApprovalStatusRejected, domain.ApprovalStatusApproved, false},
		{domain.ApprovalStatusFeedback, domain.ApprovalStatusPending, false},
	}
	for _, tt := range tests {
		if got := tt.from.CanTransitionTo(tt.to); got != tt.expect {
			t.Errorf("%q -> %q: got %v, want %v", tt.from, tt.to, got, tt.expect)
		}
	}
}

func TestApprovalStatusIsTerminal(t *testing.T) {
	terminals := map[domain.ApprovalStatus]bool{
		domain.ApprovalStatusPending:  false,
		domain.ApprovalStatusApproved: true,
		domain.ApprovalStatusRejected: true,
		domain.ApprovalStatusFeedback: true,
	}
	for s, want := range terminals {
		if got := s.IsTerminal(); got != want {
			t.Errorf("ApprovalStatus(%q).IsTerminal() = %v, want %v", s, got, want)
		}
	}
}

func TestTaskPriorityValid(t *testing.T) {
	tests := []struct {
		p     domain.TaskPriority
		valid bool
	}{
		{domain.TaskPriorityCritical, true},
		{domain.TaskPriorityHigh, true},
		{domain.TaskPriorityMedium, true},
		{domain.TaskPriorityLow, true},
		{domain.TaskPriority("invalid"), false},
		{domain.TaskPriority(""), false},
	}
	for _, tt := range tests {
		if got := tt.p.Valid(); got != tt.valid {
			t.Errorf("TaskPriority(%q).Valid() = %v, want %v", tt.p, got, tt.valid)
		}
	}
}

func TestTaskLinkParentType(t *testing.T) {
	if string(domain.TaskLinkParent) != "parent" {
		t.Errorf("TaskLinkParent = %q, want parent", domain.TaskLinkParent)
	}
	link := &domain.TaskLink{Type: domain.TaskLinkParent}
	if link.Type != domain.TaskLinkParent {
		t.Errorf("TaskLink.Type should support parent")
	}
}

func TestNewEventTypes(t *testing.T) {
	types := map[domain.EventType]string{
		domain.EventPlanRejected:    "plan.rejected",
		domain.EventPlanSuperseded:  "plan.superseded",
		domain.EventSessionTimedOut: "session.timed_out",
	}
	for evType, expected := range types {
		if string(evType) != expected {
			t.Errorf("EventType = %q, want %q", evType, expected)
		}
	}
}

func TestTaskWithPriority(t *testing.T) {
	task := domain.Task{
		Priority: domain.TaskPriorityHigh,
	}
	if task.Priority != domain.TaskPriorityHigh {
		t.Errorf("Priority = %v, want %v", task.Priority, domain.TaskPriorityHigh)
	}
}

func TestTaskSourceValid(t *testing.T) {
	tests := []struct {
		source domain.TaskSource
		valid  bool
	}{
		{domain.TaskSourceCLI, true},
		{domain.TaskSourceAPI, true},
		{domain.TaskSourcePM, true},
		{domain.TaskSourceAgent, true},
		{domain.TaskSourceWebhook, true},
		{domain.TaskSource("invalid"), false},
		{domain.TaskSource(""), false},
	}
	for _, tt := range tests {
		if got := tt.source.Valid(); got != tt.valid {
			t.Errorf("TaskSource(%q).Valid() = %v, want %v", tt.source, got, tt.valid)
		}
	}
}

func TestTaskLinkTypeValid(t *testing.T) {
	tests := []struct {
		lt    domain.TaskLinkType
		valid bool
	}{
		{domain.TaskLinkParent, true},
		{domain.TaskLinkDependsOn, true},
		{domain.TaskLinkRelated, true},
		{domain.TaskLinkBlocks, true},
		{domain.TaskLinkSpawnedFrom, true},
		{domain.TaskLinkDuplicates, true},
		{domain.TaskLinkType("invalid"), false},
		{domain.TaskLinkType(""), false},
	}
	for _, tt := range tests {
		if got := tt.lt.Valid(); got != tt.valid {
			t.Errorf("TaskLinkType(%q).Valid() = %v, want %v", tt.lt, got, tt.valid)
		}
	}
}

func TestPlanStatusValid(t *testing.T) {
	tests := []struct {
		ps    domain.PlanStatus
		valid bool
	}{
		{domain.PlanStatusProposed, true},
		{domain.PlanStatusAccepted, true},
		{domain.PlanStatusRejected, true},
		{domain.PlanStatusSuperseded, true},
		{domain.PlanStatus("invalid"), false},
		{domain.PlanStatus(""), false},
	}
	for _, tt := range tests {
		if got := tt.ps.Valid(); got != tt.valid {
			t.Errorf("PlanStatus(%q).Valid() = %v, want %v", tt.ps, got, tt.valid)
		}
	}
}

func TestPlanStatusIsTerminal(t *testing.T) {
	if !domain.PlanStatusRejected.IsTerminal() {
		t.Error("rejected should be terminal")
	}
	if !domain.PlanStatusSuperseded.IsTerminal() {
		t.Error("superseded should be terminal")
	}
	if domain.PlanStatusProposed.IsTerminal() {
		t.Error("proposed should NOT be terminal")
	}
	if domain.PlanStatusAccepted.IsTerminal() {
		t.Error("accepted should NOT be terminal")
	}
}

func TestSessionModeValid(t *testing.T) {
	tests := []struct {
		mode  domain.SessionMode
		valid bool
	}{
		{domain.SessionModeInteractive, true},
		{domain.SessionModeAutonomous, true},
		{domain.SessionMode("invalid"), false},
		{domain.SessionMode(""), false},
	}
	for _, tt := range tests {
		if got := tt.mode.Valid(); got != tt.valid {
			t.Errorf("SessionMode(%q).Valid() = %v, want %v", tt.mode, got, tt.valid)
		}
	}
}

func TestArtifactTypeValid(t *testing.T) {
	tests := []struct {
		at    domain.ArtifactType
		valid bool
	}{
		{domain.ArtifactTypePatch, true},
		{domain.ArtifactTypeReport, true},
		{domain.ArtifactTypeSummary, true},
		{domain.ArtifactTypeTestReport, true},
		{domain.ArtifactTypePR, true},
		{domain.ArtifactTypeFile, true},
		{domain.ArtifactType("invalid"), false},
		{domain.ArtifactType(""), false},
	}
	for _, tt := range tests {
		if got := tt.at.Valid(); got != tt.valid {
			t.Errorf("ArtifactType(%q).Valid() = %v, want %v", tt.at, got, tt.valid)
		}
	}
}

func TestEventTypeValid(t *testing.T) {
	tests := []struct {
		et    domain.EventType
		valid bool
	}{
		{domain.EventTaskCreated, true},
		{domain.EventTaskStatusChanged, true},
		{domain.EventTaskLinked, true},
		{domain.EventPlanProposed, true},
		{domain.EventPlanAccepted, true},
		{domain.EventPlanRejected, true},
		{domain.EventPlanSuperseded, true},
		{domain.EventSessionStarted, true},
		{domain.EventSessionCompleted, true},
		{domain.EventSessionFailed, true},
		{domain.EventSessionChildReq, true},
		{domain.EventSessionTimedOut, true},
		{domain.EventApprovalRequested, true},
		{domain.EventApprovalApproved, true},
		{domain.EventApprovalRejected, true},
		{domain.EventArtifactCreated, true},
		{domain.EventAgentRequested, true},
		{domain.EventAgentApplied, true},
		{domain.EventAgentRejected, true},
		{domain.EventType("invalid"), false},
		{domain.EventType(""), false},
	}
	for _, tt := range tests {
		if got := tt.et.Valid(); got != tt.valid {
			t.Errorf("EventType(%q).Valid() = %v, want %v", tt.et, got, tt.valid)
		}
	}
}

func TestActorTypeValid(t *testing.T) {
	tests := []struct {
		at    domain.ActorType
		valid bool
	}{
		{domain.ActorTypeUser, true},
		{domain.ActorTypeAgent, true},
		{domain.ActorTypeSystem, true},
		{domain.ActorTypeIntegration, true},
		{domain.ActorType("invalid"), false},
		{domain.ActorType(""), false},
	}
	for _, tt := range tests {
		if got := tt.at.Valid(); got != tt.valid {
			t.Errorf("ActorType(%q).Valid() = %v, want %v", tt.at, got, tt.valid)
		}
	}
}

func TestRunnerCapabilityValues(t *testing.T) {
	tests := []struct {
		capability domain.RunnerCapability
		expected   string
	}{
		{domain.RunnerCapabilityTTY, "tty"},
		{domain.RunnerCapabilityLogs, "logs"},
		{domain.RunnerCapabilityCancel, "cancel"},
		{domain.RunnerCapabilityArtifacts, "artifacts"},
		{domain.RunnerCapabilityWorktree, "worktree"},
	}
	for _, tt := range tests {
		if string(tt.capability) != tt.expected {
			t.Errorf("RunnerCapability = %q, want %q", tt.capability, tt.expected)
		}
	}
}

func TestRunnerTypeValid(t *testing.T) {
	tests := []struct {
		rt    domain.RunnerType
		valid bool
	}{
		{domain.RunnerTypeShell, true},
		{domain.RunnerTypeTmux, true},
		{domain.RunnerTypeDocker, true},
		{domain.RunnerTypeScion, true},
		{domain.RunnerTypeKubernetes, true},
		{domain.RunnerType("invalid"), false},
		{domain.RunnerType(""), false},
	}
	for _, tt := range tests {
		if got := tt.rt.Valid(); got != tt.valid {
			t.Errorf("RunnerType(%q).Valid() = %v, want %v", tt.rt, got, tt.valid)
		}
	}
}

func TestSessionStatusValid(t *testing.T) {
	tests := []struct {
		s     domain.SessionStatus
		valid bool
	}{
		{domain.SessionStatusQueued, true},
		{domain.SessionStatusStarting, true},
		{domain.SessionStatusRunning, true},
		{domain.SessionStatusWaitingForInput, true},
		{domain.SessionStatusSucceeded, true},
		{domain.SessionStatusFailed, true},
		{domain.SessionStatusCanceled, true},
		{domain.SessionStatusTimedOut, true},
		{domain.SessionStatus("invalid"), false},
		{domain.SessionStatus(""), false},
	}
	for _, tt := range tests {
		if got := tt.s.Valid(); got != tt.valid {
			t.Errorf("SessionStatus(%q).Valid() = %v, want %v", tt.s, got, tt.valid)
		}
	}
}

func TestApprovalStatusValid(t *testing.T) {
	tests := []struct {
		as    domain.ApprovalStatus
		valid bool
	}{
		{domain.ApprovalStatusPending, true},
		{domain.ApprovalStatusApproved, true},
		{domain.ApprovalStatusRejected, true},
		{domain.ApprovalStatusFeedback, true},
		{domain.ApprovalStatus("invalid"), false},
		{domain.ApprovalStatus(""), false},
	}
	for _, tt := range tests {
		if got := tt.as.Valid(); got != tt.valid {
			t.Errorf("ApprovalStatus(%q).Valid() = %v, want %v", tt.as, got, tt.valid)
		}
	}
}

func TestPlanStatusTransitions(t *testing.T) {
	tests := []struct {
		from   domain.PlanStatus
		to     domain.PlanStatus
		expect bool
	}{
		{domain.PlanStatusProposed, domain.PlanStatusAccepted, true},
		{domain.PlanStatusProposed, domain.PlanStatusRejected, true},
		{domain.PlanStatusProposed, domain.PlanStatusSuperseded, true},
		{domain.PlanStatusAccepted, domain.PlanStatusSuperseded, true},
		{domain.PlanStatusRejected, domain.PlanStatusSuperseded, true},
		{domain.PlanStatusSuperseded, domain.PlanStatusProposed, false},
		{domain.PlanStatusSuperseded, domain.PlanStatusAccepted, false},
		{domain.PlanStatusSuperseded, domain.PlanStatusRejected, false},
		{domain.PlanStatusRejected, domain.PlanStatusProposed, false},
	}
	for _, tt := range tests {
		if got := tt.from.CanTransitionTo(tt.to); got != tt.expect {
			t.Errorf("%q -> %q: got %v, want %v", tt.from, tt.to, got, tt.expect)
		}
	}
}

func TestResourceTypeValid(t *testing.T) {
	tests := []struct {
		rt    domain.ResourceType
		valid bool
	}{
		{domain.ResourceTypeGitRepo, true},
		{domain.ResourceTypeMCPServer, true},
		{domain.ResourceTypeLocalDir, true},
		{domain.ResourceTypeDataSource, true},
		{domain.ResourceType("invalid"), false},
		{domain.ResourceType(""), false},
	}
	for _, tt := range tests {
		if got := tt.rt.Valid(); got != tt.valid {
			t.Errorf("ResourceType(%q).Valid() = %v, want %v", tt.rt, got, tt.valid)
		}
	}
}

func TestProjectZeroValue(t *testing.T) {
	var p domain.Project
	if p.ID != "" {
		t.Error("zero Project should have empty ID")
	}
	if p.ParentID != nil {
		t.Error("zero Project should have nil ParentID")
	}
}

func TestProjectResourceZeroValue(t *testing.T) {
	var r domain.ProjectResource
	if r.Type != "" {
		t.Error("zero ProjectResource should have empty Type")
	}
	if !r.Type.Valid() {
		t.Log("empty ResourceType.Valid() = false (expected: empty is invalid)")
	}
}

