package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadParsesYAML(t *testing.T) {
	path := writeTempManifest(t, `id: TASK-001
title: Add JWT authentication
type: feature
priority: high
created_at: 2026-05-16T10:00:00Z
current_role: inbox
skip_roles:
  - product-owner
assigned_role: architect
provider: claude
provider_profile: default
requires_product_owner: true
requires_architect: true
requires_security_review: true
requires_pentest: false
requires_human_review: false
branch: task/TASK-001
worktree_path: .worktrees/TASK-001
pr_url: https://example.test/pr/1
agent_sessions:
  - role: architect
    session_id: claude-1
    runner: claude-cli
    pid: 12345
    started_at: 2026-05-16T10:10:00Z
    completed_at: 2026-05-16T10:25:00Z
    status: completed
    exit_code: 0
    log: .agents/logs/TASK-001/claude-1.log
retry_count: 1
retry_target: coder
blocked_reason: needs input
blocked_at: qa
return_to: coder
history:
  - role: inbox
    status: completed
    timestamp: 2026-05-16T10:05:00Z
    note: Routed to architect
`)

	task, err := Read(path)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	if task.ID != "TASK-001" || task.Title != "Add JWT authentication" || task.Type != "feature" || task.Priority != "high" {
		t.Fatalf("core fields not parsed: %#v", task)
	}
	if task.CreatedAt.Format(time.RFC3339) != "2026-05-16T10:00:00Z" {
		t.Fatalf("CreatedAt = %s", task.CreatedAt.Format(time.RFC3339))
	}
	if task.CurrentRole != "inbox" || task.AssignedRole != "architect" || task.Provider != "claude" || task.ProviderProfile != "default" {
		t.Fatalf("routing fields not parsed: %#v", task)
	}
	if len(task.SkipRoles) != 1 || task.SkipRoles[0] != "product-owner" {
		t.Fatalf("SkipRoles = %#v", task.SkipRoles)
	}
	if !task.RequiresProductOwner || !task.RequiresArchitect || !task.RequiresSecurityReview || task.RequiresPentest || task.RequiresHumanReview {
		t.Fatalf("requires flags not parsed: %#v", task)
	}
	if task.Branch != "task/TASK-001" || task.WorktreePath != ".worktrees/TASK-001" || task.PRURL != "https://example.test/pr/1" {
		t.Fatalf("git fields not parsed: branch=%q worktree=%q pr=%q", task.Branch, task.WorktreePath, task.PRURL)
	}
	if len(task.AgentSessions) != 1 || task.AgentSessions[0].SessionID != "claude-1" || task.AgentSessions[0].PID != 12345 {
		t.Fatalf("agent sessions not parsed: %#v", task.AgentSessions)
	}
	if task.RetryCount != 1 || task.RetryTarget != "coder" || task.BlockedReason != "needs input" || task.BlockedAt != "qa" || task.ReturnTo != "coder" {
		t.Fatalf("retry/block fields not parsed: %#v", task)
	}
	if len(task.History) != 1 || task.History[0].Role != "inbox" || task.History[0].Note != "Routed to architect" {
		t.Fatalf("history not parsed: %#v", task.History)
	}
}

func TestWriteReadRoundTripCoreFields(t *testing.T) {
	createdAt := time.Date(2026, 5, 16, 10, 0, 0, 0, time.UTC)
	task := &Task{
		ID:                     "TASK-002",
		Title:                  "Fix flaky tests",
		Type:                   "bugfix",
		Priority:               "medium",
		CreatedAt:              createdAt,
		CurrentRole:            "coder",
		SkipRoles:              []string{"product-owner"},
		RequiresProductOwner:   false,
		RequiresArchitect:      true,
		RequiresSecurityReview: false,
		RequiresPentest:        false,
		RequiresHumanReview:    true,
		Branch:                 "task/TASK-002",
		WorktreePath:           ".worktrees/TASK-002",
		RetryCount:             2,
	}
	path := filepath.Join(t.TempDir(), "TASK-002.yaml")

	if err := Write(task, path); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read() after Write() error = %v", err)
	}

	if got.ID != task.ID || got.Title != task.Title || got.Type != task.Type || got.Priority != task.Priority {
		t.Fatalf("core fields changed after round trip: %#v", got)
	}
	if !got.CreatedAt.Equal(createdAt) || got.CurrentRole != task.CurrentRole || got.RetryCount != task.RetryCount {
		t.Fatalf("state fields changed after round trip: %#v", got)
	}
	if got.Branch != task.Branch || got.WorktreePath != task.WorktreePath {
		t.Fatalf("branch/worktree fields changed: %#v", got)
	}
	if len(got.SkipRoles) != 1 || got.SkipRoles[0] != "product-owner" {
		t.Fatalf("skip roles changed: %#v", got.SkipRoles)
	}
}

func TestAppendSessionIsAppendOnly(t *testing.T) {
	existing := AgentSession{Role: "architect", SessionID: "session-1", Runner: "claude-cli"}
	added := AgentSession{Role: "coder", SessionID: "session-2", Runner: "docker-claude", PID: 42}
	task := &Task{AgentSessions: []AgentSession{existing}}

	AppendSession(task, added)

	if len(task.AgentSessions) != 2 {
		t.Fatalf("len(AgentSessions) = %d", len(task.AgentSessions))
	}
	if task.AgentSessions[0] != existing {
		t.Fatalf("existing session modified: %#v", task.AgentSessions[0])
	}
	if task.AgentSessions[1] != added {
		t.Fatalf("added session = %#v", task.AgentSessions[1])
	}
}

func TestAppendHistoryIsAppendOnly(t *testing.T) {
	existing := HistoryEntry{Role: "inbox", Status: "completed", Note: "routed"}
	added := HistoryEntry{Role: "coder", Status: "failed", Note: "tests failed"}
	task := &Task{History: []HistoryEntry{existing}}

	AppendHistory(task, added)

	if len(task.History) != 2 {
		t.Fatalf("len(History) = %d", len(task.History))
	}
	if task.History[0] != existing {
		t.Fatalf("existing history modified: %#v", task.History[0])
	}
	if task.History[1] != added {
		t.Fatalf("added history = %#v", task.History[1])
	}
}

func TestWriteUsesStableSnakeCaseYAMLFieldNames(t *testing.T) {
	task := &Task{
		ID:                     "TASK-003",
		Title:                  "Document API",
		Type:                   "docs",
		Priority:               "low",
		CreatedAt:              time.Date(2026, 5, 16, 10, 0, 0, 0, time.UTC),
		CurrentRole:            "qa",
		SkipRoles:              []string{},
		AssignedRole:           "qa",
		Provider:               "kilo",
		ProviderProfile:        "work",
		RequiresProductOwner:   true,
		RequiresArchitect:      true,
		RequiresSecurityReview: true,
		RequiresPentest:        true,
		RequiresHumanReview:    false,
		Branch:                 "task/TASK-003",
		WorktreePath:           ".worktrees/TASK-003",
		PRURL:                  "https://example.test/pr/3",
		AgentSessions: []AgentSession{{
			Role:        "qa",
			SessionID:   "session-3",
			Runner:      "kilo",
			PID:         333,
			StartedAt:   time.Date(2026, 5, 16, 10, 1, 0, 0, time.UTC),
			CompletedAt: time.Date(2026, 5, 16, 10, 2, 0, 0, time.UTC),
			Status:      "completed",
			ExitCode:    0,
			Log:         ".agents/logs/TASK-003/session-3.log",
		}},
		RetryCount:    1,
		RetryTarget:   "qa",
		BlockedReason: "manual check",
		BlockedAt:     "qa",
		ReturnTo:      "merge",
		History: []HistoryEntry{{
			Role:      "qa",
			Status:    "completed",
			Timestamp: time.Date(2026, 5, 16, 10, 3, 0, 0, time.UTC),
			Note:      "ok",
		}},
	}
	path := filepath.Join(t.TempDir(), "TASK-003.yaml")

	if err := Write(task, path); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	content := string(data)

	wantNames := []string{
		"id:", "title:", "type:", "priority:", "created_at:", "current_role:", "skip_roles:",
		"assigned_role:", "provider:", "provider_profile:", "requires_product_owner:",
		"requires_architect:", "requires_security_review:", "requires_pentest:", "requires_human_review:",
		"branch:", "worktree_path:", "pr_url:", "agent_sessions:", "session_id:", "started_at:",
		"completed_at:", "exit_code:", "retry_count:", "retry_target:", "blocked_reason:",
		"blocked_at:", "return_to:", "history:", "timestamp:", "note:",
	}
	for _, name := range wantNames {
		if !strings.Contains(content, name) {
			t.Fatalf("written YAML missing %q:\n%s", name, content)
		}
	}

	for _, unstable := range []string{"createdAt:", "currentRole:", "skipRoles:", "assignedRole:", "providerProfile:", "worktreePath:", "agentSessions:", "sessionID:"} {
		if strings.Contains(content, unstable) {
			t.Fatalf("written YAML contains unstable field %q:\n%s", unstable, content)
		}
	}
}

func writeTempManifest(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "TASK-001.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return path
}
