package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadValidAgentsYAMLParses(t *testing.T) {
	path := writeConfig(t, `
system:
  agents_root: custom/tasks
tasks_branch:
  branch: task-state
git:
  base_branch: trunk
pipeline:
  order: [inbox, coder, done]
runners:
  - name: claude-cli
    run: claude -p "$(cat {{prompt_file}})"
roles:
  - name: inbox
    prompt: prompts/inbox.md
    runner_ref: claude-cli
    worktree:
      create: true
  - name: coder
    prompt: prompts/coder.md
    runner_ref: claude-cli
  - name: done
    manual: true
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.System.AgentsRoot != "custom/tasks" {
		t.Fatalf("System.AgentsRoot = %q", cfg.System.AgentsRoot)
	}
	if cfg.TasksBranch.Branch != "task-state" {
		t.Fatalf("TasksBranch.Branch = %q", cfg.TasksBranch.Branch)
	}
	if cfg.Git.BaseBranch != "trunk" {
		t.Fatalf("Git.BaseBranch = %q", cfg.Git.BaseBranch)
	}
	if len(cfg.Roles) != 3 {
		t.Fatalf("len(Roles) = %d", len(cfg.Roles))
	}
}

func TestApplyDefaultsCorePaths(t *testing.T) {
	cfg := &Config{}

	cfg.ApplyDefaults()

	if cfg.System.AgentsRoot != ".agents/tasks" {
		t.Errorf("System.AgentsRoot = %q", cfg.System.AgentsRoot)
	}
	if cfg.System.LocksDir != ".agents/locks" {
		t.Errorf("System.LocksDir = %q", cfg.System.LocksDir)
	}
	if cfg.System.LogsDir != ".agents/logs" {
		t.Errorf("System.LogsDir = %q", cfg.System.LogsDir)
	}
	if cfg.System.StateDir != ".agents/state" {
		t.Errorf("System.StateDir = %q", cfg.System.StateDir)
	}
	if cfg.System.TmpDir != ".agents/tmp" {
		t.Errorf("System.TmpDir = %q", cfg.System.TmpDir)
	}
	if cfg.TasksBranch.Branch != "tasks" {
		t.Errorf("TasksBranch.Branch = %q", cfg.TasksBranch.Branch)
	}
	if cfg.TasksBranch.Worktree != ".tasks" {
		t.Errorf("TasksBranch.Worktree = %q", cfg.TasksBranch.Worktree)
	}
	if cfg.Git.BaseBranch != "main" {
		t.Errorf("Git.BaseBranch = %q", cfg.Git.BaseBranch)
	}
	if cfg.Git.WorktreeRoot != ".worktrees" {
		t.Errorf("Git.WorktreeRoot = %q", cfg.Git.WorktreeRoot)
	}
}

func TestValidateMissingRunnerRefFails(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Roles = append(cfg.Roles, Role{Name: "coder", RunnerRef: "missing-runner"})

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want missing runner_ref error")
	}
}

func TestValidateManualRoleWithoutRunnerAllowed(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Pipeline.ManualRoles = append(cfg.Pipeline.ManualRoles, "human-review")
	cfg.Roles = append(cfg.Roles, Role{Name: "human-review", Manual: true})

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateInboxRoleRequired(t *testing.T) {
	cfg := &Config{
		Pipeline: PipelineConfig{Order: []string{"coder", "done"}},
		Runners:  []Runner{{Name: "claude-cli"}},
		Roles:    []Role{{Name: "coder", RunnerRef: "claude-cli"}},
	}

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want missing inbox role error")
	}
}

func TestValidateInboxWorktreeCreateMustBeTrue(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Roles[0].Worktree.Create = false

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want inbox worktree create error")
	}
}

func TestApplyDefaultsPipelineIncludesInboxFirstRole(t *testing.T) {
	cfg := &Config{}

	cfg.ApplyDefaults()

	if len(cfg.Pipeline.Order) == 0 {
		t.Fatal("Pipeline.Order is empty")
	}
	if cfg.Pipeline.Order[0] != "inbox" {
		t.Fatalf("Pipeline.Order[0] = %q, want inbox", cfg.Pipeline.Order[0])
	}
}

func minimalValidConfig() *Config {
	return &Config{
		Pipeline: PipelineConfig{Order: []string{"inbox", "done"}},
		Runners:  []Runner{{Name: "claude-cli"}},
		Roles: []Role{
			{Name: "inbox", RunnerRef: "claude-cli", Worktree: RoleWorktreeConfig{Create: true}},
			{Name: "done", Manual: true},
		},
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "agents.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
