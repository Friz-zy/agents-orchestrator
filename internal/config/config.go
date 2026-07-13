package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the top-level agents.yaml configuration.
type Config struct {
	System        SystemConfig      `yaml:"system"`
	TasksBranch   TasksBranchConfig `yaml:"tasks_branch"`
	Git           GitConfig         `yaml:"git"`
	Pipeline      PipelineConfig    `yaml:"pipeline"`
	Watchdog      WatchdogConfig    `yaml:"watchdog"`
	Providers     []Provider        `yaml:"providers"`
	Runners       []Runner          `yaml:"runners"`
	Roles         []Role            `yaml:"roles"`
	PromptContext PromptContext     `yaml:"prompt_context"`
}

type SystemConfig struct {
	AgentsRoot          string `yaml:"agents_root"`
	LocksDir            string `yaml:"locks_dir"`
	LogsDir             string `yaml:"logs_dir"`
	StateDir            string `yaml:"state_dir"`
	TmpDir              string `yaml:"tmp_dir"`
	MaxConcurrentAgents int    `yaml:"max_concurrent_agents"`
}

type TasksBranchConfig struct {
	Branch              string `yaml:"branch"`
	Worktree            string `yaml:"worktree"`
	AutoCommit          *bool  `yaml:"auto_commit"`
	CommitMessage       string `yaml:"commit_message"`
	AutoPush            *bool  `yaml:"auto_push"`
	PullIntervalSeconds int    `yaml:"pull_interval_seconds"`
	PullStrategy        string `yaml:"pull_strategy"`
}

type GitConfig struct {
	BaseBranch   string    `yaml:"base_branch"`
	WorktreeRoot string    `yaml:"worktree_root"`
	Deps         DepConfig `yaml:"deps"`
}

type DepConfig struct {
	Symlink []string `yaml:"symlink"`
	Copy    []string `yaml:"copy"`
}

type PipelineConfig struct {
	Order       []string `yaml:"order"`
	ManualRoles []string `yaml:"manual_roles"`
}

type WatchdogConfig struct {
	CheckIntervalSeconds int    `yaml:"check_interval_seconds"`
	MaxRetries           int    `yaml:"max_retries"`
	OnMaxRetries         string `yaml:"on_max_retries"`
}

type Provider struct {
	Name           string            `yaml:"name"`
	DefaultProfile string            `yaml:"default_profile"`
	Profiles       []ProviderProfile `yaml:"profiles"`
}

type ProviderProfile struct {
	Name string `yaml:"name"`
	Mode string `yaml:"mode"`
}

type Runner struct {
	Name            string            `yaml:"name"`
	Description     string            `yaml:"description"`
	Provider        string            `yaml:"provider"`
	ProviderProfile string            `yaml:"provider_profile"`
	Completion      CompletionConfig  `yaml:"completion"`
	Mounts          []string          `yaml:"mounts"`
	Setup           string            `yaml:"setup"`
	Run             string            `yaml:"run"`
	Logs            RunnerLogsConfig  `yaml:"logs"`
	PID             RunnerPIDConfig   `yaml:"pid"`
	Interactive     InteractiveConfig `yaml:"interactive"`
}

type CompletionConfig struct {
	Mode string `yaml:"mode"`
}

type RunnerLogsConfig struct {
	Mode string `yaml:"mode"`
	Exec string `yaml:"exec"`
}

type RunnerPIDConfig struct {
	Mode     string `yaml:"mode"`
	AliveCmd string `yaml:"alive_cmd"`
}

type Role struct {
	Name           string             `yaml:"name"`
	DisplayName    string             `yaml:"display_name"`
	Prompt         string             `yaml:"prompt"`
	RunnerRef      string             `yaml:"runner_ref"`
	TimeoutSeconds int                `yaml:"timeout_seconds"`
	Worktree       RoleWorktreeConfig `yaml:"worktree"`
	Setup          string             `yaml:"setup"`
	SkipForTypes   []string           `yaml:"skip_for_types"`
	DeployFromMain bool               `yaml:"deploy_from_main"`
	Followup       FollowupConfig     `yaml:"followup"`
	Manual         bool               `yaml:"manual"`
	Interactive    RoleInteractive    `yaml:"interactive"`
}

type RoleWorktreeConfig struct {
	Create            bool   `yaml:"create"`
	BaseBranch        string `yaml:"base_branch"`
	CleanupOnComplete bool   `yaml:"cleanup_on_complete"`
}

type FollowupConfig struct {
	Enabled   bool   `yaml:"enabled"`
	InboxPath string `yaml:"inbox_path"`
}

type RoleInteractive struct {
	NotifyCmd string `yaml:"notify_cmd"`
}

type InteractiveConfig struct {
	Enabled   bool   `yaml:"enabled"`
	AttachCmd string `yaml:"attach_cmd"`
}

type PromptContext struct {
	Header string `yaml:"header"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) ApplyDefaults() {
	if c.System.AgentsRoot == "" {
		c.System.AgentsRoot = ".agents/tasks"
	}
	if c.System.LocksDir == "" {
		c.System.LocksDir = ".agents/locks"
	}
	if c.System.LogsDir == "" {
		c.System.LogsDir = ".agents/logs"
	}
	if c.System.StateDir == "" {
		c.System.StateDir = ".agents/state"
	}
	if c.System.TmpDir == "" {
		c.System.TmpDir = ".agents/tmp"
	}
	if c.System.MaxConcurrentAgents == 0 {
		c.System.MaxConcurrentAgents = 2
	}
	if c.TasksBranch.Branch == "" {
		c.TasksBranch.Branch = "tasks"
	}
	if c.TasksBranch.Worktree == "" {
		c.TasksBranch.Worktree = ".tasks"
	}
	if c.TasksBranch.AutoCommit == nil {
		def := false
		c.TasksBranch.AutoCommit = &def
	}
	if c.TasksBranch.AutoPush == nil {
		def := false
		c.TasksBranch.AutoPush = &def
	}
	if c.TasksBranch.CommitMessage == "" {
		c.TasksBranch.CommitMessage = "task({id}): {current_role} [{status}]"
	}
	if c.TasksBranch.PullStrategy == "" {
		c.TasksBranch.PullStrategy = "rebase"
	}
	if c.Git.BaseBranch == "" {
		c.Git.BaseBranch = "main"
	}
	if c.Git.WorktreeRoot == "" {
		c.Git.WorktreeRoot = ".worktrees"
	}
	if len(c.Pipeline.Order) == 0 {
		c.Pipeline.Order = []string{"inbox", "product-owner", "architect", "security-review", "coder", "devops", "qa", "pentest", "human-review", "merge", "done"}
	}
	if len(c.Pipeline.ManualRoles) == 0 {
		c.Pipeline.ManualRoles = []string{"human-review", "blocked", "archived"}
	}
	if c.Watchdog.CheckIntervalSeconds == 0 {
		c.Watchdog.CheckIntervalSeconds = 30
	}
	if c.Watchdog.MaxRetries == 0 {
		c.Watchdog.MaxRetries = 3
	}
	if c.Watchdog.OnMaxRetries == "" {
		c.Watchdog.OnMaxRetries = "blocked"
	}
}

func (c *Config) Validate() error {
	runners := make(map[string]struct{}, len(c.Runners))
	for _, runner := range c.Runners {
		if runner.Name == "" {
			return fmt.Errorf("runner name is required")
		}
		runners[runner.Name] = struct{}{}
	}

	roles := make(map[string]Role, len(c.Roles))
	for _, role := range c.Roles {
		if role.Name == "" {
			return fmt.Errorf("role name is required")
		}
		roles[role.Name] = role
		if role.Manual || hasString(c.Pipeline.ManualRoles, role.Name) {
			continue
		}
		if role.RunnerRef == "" {
			return fmt.Errorf("role %q runner_ref is required", role.Name)
		}
		if _, ok := runners[role.RunnerRef]; !ok {
			return fmt.Errorf("role %q references unknown runner %q", role.Name, role.RunnerRef)
		}
	}

	inbox, ok := roles["inbox"]
	if !ok {
		return fmt.Errorf("inbox role is required")
	}
	if !inbox.Worktree.Create {
		return fmt.Errorf("inbox.worktree.create must be true")
	}
	if len(c.Pipeline.Order) == 0 || c.Pipeline.Order[0] != "inbox" {
		return fmt.Errorf("pipeline.order must start with inbox")
	}

	return nil
}

func hasString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
