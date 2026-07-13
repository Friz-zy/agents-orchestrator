package config

import (
	"context"
	"fmt"
	"os"

	"github.com/rzv/agents-orchestrator/internal/storage"
	"gopkg.in/yaml.v3"
)

func ResolveProjectConfig(ctx context.Context, store storage.Store, projectID string) (*Config, error) {
	chain, err := store.GetProjectChain(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("resolve project chain: %w", err)
	}

	cfg := &Config{}

	for _, project := range chain {
		projectCfg, err := loadProjectConfigYAML(project.ID)
		if err != nil {
			return nil, fmt.Errorf("load config for project %q: %w", project.ID, err)
		}
		if projectCfg == nil {
			continue
		}
		deepMerge(cfg, projectCfg)
	}

	cfg.ApplyDefaults()
	return cfg, nil
}

func loadProjectConfigYAML(projectID string) (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get home dir: %w", err)
	}

	path := fmt.Sprintf("%s/.agents/projects/%s/config.yaml", home, projectID)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &cfg, nil
}

func deepMerge(base *Config, override *Config) {
	if override == nil {
		return
	}

	mergeFields(base, override)
}

func mergeFields(base *Config, override *Config) {

	if override.TasksBranch.Branch != "" {
		base.TasksBranch.Branch = override.TasksBranch.Branch
	}
	if override.TasksBranch.Worktree != "" {
		base.TasksBranch.Worktree = override.TasksBranch.Worktree
	}
	if override.TasksBranch.CommitMessage != "" {
		base.TasksBranch.CommitMessage = override.TasksBranch.CommitMessage
	}
	if override.TasksBranch.PullStrategy != "" {
		base.TasksBranch.PullStrategy = override.TasksBranch.PullStrategy
	}
	if override.TasksBranch.PullIntervalSeconds != 0 {
		base.TasksBranch.PullIntervalSeconds = override.TasksBranch.PullIntervalSeconds
	}
	if override.TasksBranch.AutoCommit != nil {
		base.TasksBranch.AutoCommit = override.TasksBranch.AutoCommit
	}
	if override.TasksBranch.AutoPush != nil {
		base.TasksBranch.AutoPush = override.TasksBranch.AutoPush
	}

	if override.System.AgentsRoot != "" {
		base.System.AgentsRoot = override.System.AgentsRoot
	}
	if override.System.LocksDir != "" {
		base.System.LocksDir = override.System.LocksDir
	}
	if override.System.LogsDir != "" {
		base.System.LogsDir = override.System.LogsDir
	}
	if override.System.StateDir != "" {
		base.System.StateDir = override.System.StateDir
	}
	if override.System.TmpDir != "" {
		base.System.TmpDir = override.System.TmpDir
	}
	if override.System.MaxConcurrentAgents != 0 {
		base.System.MaxConcurrentAgents = override.System.MaxConcurrentAgents
	}

	if override.Git.BaseBranch != "" {
		base.Git.BaseBranch = override.Git.BaseBranch
	}
	if override.Git.WorktreeRoot != "" {
		base.Git.WorktreeRoot = override.Git.WorktreeRoot
	}
	if len(override.Git.Deps.Symlink) > 0 {
		base.Git.Deps.Symlink = override.Git.Deps.Symlink
	}
	if len(override.Git.Deps.Copy) > 0 {
		base.Git.Deps.Copy = override.Git.Deps.Copy
	}

	if len(override.Pipeline.Order) > 0 {
		base.Pipeline.Order = override.Pipeline.Order
	}
	if len(override.Pipeline.ManualRoles) > 0 {
		base.Pipeline.ManualRoles = override.Pipeline.ManualRoles
	}

	if override.Watchdog.CheckIntervalSeconds != 0 {
		base.Watchdog.CheckIntervalSeconds = override.Watchdog.CheckIntervalSeconds
	}
	if override.Watchdog.MaxRetries != 0 {
		base.Watchdog.MaxRetries = override.Watchdog.MaxRetries
	}
	if override.Watchdog.OnMaxRetries != "" {
		base.Watchdog.OnMaxRetries = override.Watchdog.OnMaxRetries
	}

	if override.PromptContext.Header != "" {
		base.PromptContext.Header = override.PromptContext.Header
	}

	if len(override.Providers) > 0 {
		base.Providers = mergeProviders(base.Providers, override.Providers)
	}
	if len(override.Runners) > 0 {
		base.Runners = mergeRunners(base.Runners, override.Runners)
	}
	if len(override.Roles) > 0 {
		base.Roles = mergeRoles(base.Roles, override.Roles)
	}
}

func mergeProviders(base, override []Provider) []Provider {
	byName := make(map[string]Provider)
	for _, p := range base {
		byName[p.Name] = p
	}
	for _, p := range override {
		byName[p.Name] = p
	}
	result := make([]Provider, 0, len(byName))
	for _, p := range byName {
		result = append(result, p)
	}
	return result
}

func mergeRunners(base, override []Runner) []Runner {
	byName := make(map[string]Runner)
	for _, r := range base {
		byName[r.Name] = r
	}
	for _, r := range override {
		byName[r.Name] = r
	}
	result := make([]Runner, 0, len(byName))
	for _, r := range byName {
		result = append(result, r)
	}
	return result
}

func mergeRoles(base, override []Role) []Role {
	byName := make(map[string]Role)
	for _, r := range base {
		byName[r.Name] = r
	}
	for _, r := range override {
		byName[r.Name] = r
	}
	result := make([]Role, 0, len(byName))
	for _, r := range byName {
		result = append(result, r)
	}
	return result
}

func DeepMergeForTest(base, override *Config) {
	if override == nil {
		return
	}
	mergeFields(base, override)
}
