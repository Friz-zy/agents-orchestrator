package manifest

import (
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Task is the filesystem-first YAML manifest for a single orchestrator task.
type Task struct {
	ID        string    `yaml:"id"`
	Title     string    `yaml:"title"`
	Type      string    `yaml:"type"`
	Priority  string    `yaml:"priority"`
	CreatedAt time.Time `yaml:"created_at"`

	CurrentRole     string   `yaml:"current_role"`
	SkipRoles       []string `yaml:"skip_roles"`
	AssignedRole    string   `yaml:"assigned_role"`
	Provider        string   `yaml:"provider"`
	ProviderProfile string   `yaml:"provider_profile"`

	RequiresProductOwner   bool `yaml:"requires_product_owner"`
	RequiresArchitect      bool `yaml:"requires_architect"`
	RequiresSecurityReview bool `yaml:"requires_security_review"`
	RequiresPentest        bool `yaml:"requires_pentest"`
	RequiresHumanReview    bool `yaml:"requires_human_review"`

	Branch       string `yaml:"branch"`
	WorktreePath string `yaml:"worktree_path"`
	PRURL        string `yaml:"pr_url"`

	AgentSessions []AgentSession `yaml:"agent_sessions"`

	RetryCount  int    `yaml:"retry_count"`
	RetryTarget string `yaml:"retry_target"`

	BlockedReason string `yaml:"blocked_reason"`
	BlockedAt     string `yaml:"blocked_at"`
	ReturnTo      string `yaml:"return_to"`

	History []HistoryEntry `yaml:"history"`
}

type AgentSession struct {
	Role        string    `yaml:"role"`
	SessionID   string    `yaml:"session_id"`
	Runner      string    `yaml:"runner"`
	PID         int       `yaml:"pid"`
	StartedAt   time.Time `yaml:"started_at"`
	CompletedAt time.Time `yaml:"completed_at"`
	Status      string    `yaml:"status"`
	ExitCode    int       `yaml:"exit_code"`
	Log         string    `yaml:"log"`
}

type HistoryEntry struct {
	Role      string    `yaml:"role"`
	Status    string    `yaml:"status"`
	Timestamp time.Time `yaml:"timestamp"`
	Note      string    `yaml:"note"`
}

func Read(path string) (*Task, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var task Task
	if err := yaml.Unmarshal(data, &task); err != nil {
		return nil, err
	}

	return &task, nil
}

func Write(task *Task, path string) error {
	data, err := yaml.Marshal(task)
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o600)
}

func AppendSession(task *Task, session AgentSession) {
	task.AgentSessions = append(task.AgentSessions, session)
}

func AppendHistory(task *Task, entry HistoryEntry) {
	task.History = append(task.History, entry)
}
