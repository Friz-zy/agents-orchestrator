package config_test

import (
	"context"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

func boolPtr(b bool) *bool { return &b }

func TestDeepMergeNilOverride(t *testing.T) {
	base := &config.Config{}
	base.System.AgentsRoot = "base-root"
	config.DeepMergeForTest(base, nil)
	if base.System.AgentsRoot != "base-root" {
		t.Errorf("AgentsRoot = %q, want base-root", base.System.AgentsRoot)
	}
}

func TestDeepMergeChildOverridesParent(t *testing.T) {
	base := &config.Config{}
	base.System.AgentsRoot = "parent-root"
	base.Git.BaseBranch = "main"

	override := &config.Config{}
	override.System.AgentsRoot = "child-root"

	config.DeepMergeForTest(base, override)
	if base.System.AgentsRoot != "child-root" {
		t.Errorf("AgentsRoot = %q, want child-root", base.System.AgentsRoot)
	}
	if base.Git.BaseBranch != "main" {
		t.Errorf("BaseBranch = %q, want main (inherited)", base.Git.BaseBranch)
	}
}

func TestDeepMergePreservesBase(t *testing.T) {
	base := &config.Config{}
	base.Git.BaseBranch = "main"
	base.Watchdog.MaxRetries = 3

	override := &config.Config{}
	override.TasksBranch.Branch = "tasks-v2"

	config.DeepMergeForTest(base, override)
	if base.Git.BaseBranch != "main" {
		t.Errorf("BaseBranch = %q, want main", base.Git.BaseBranch)
	}
	if base.Watchdog.MaxRetries != 3 {
		t.Errorf("MaxRetries = %d, want 3", base.Watchdog.MaxRetries)
	}
	if base.TasksBranch.Branch != "tasks-v2" {
		t.Errorf("Branch = %q, want tasks-v2", base.TasksBranch.Branch)
	}
}

func TestDeepMergeBooleanNotExplicitlySet(t *testing.T) {
	base := &config.Config{}
	base.TasksBranch.AutoCommit = boolPtr(true)

	override := &config.Config{}
	config.DeepMergeForTest(base, override)

	if base.TasksBranch.AutoCommit == nil || *base.TasksBranch.AutoCommit != true {
		t.Errorf("AutoCommit = %v, want true (inherited)", base.TasksBranch.AutoCommit)
	}
}

func TestDeepMergeBooleanExplicitlyOverridden(t *testing.T) {
	base := &config.Config{}
	base.TasksBranch.AutoCommit = boolPtr(true)

	override := &config.Config{}
	override.TasksBranch.AutoCommit = boolPtr(false)

	config.DeepMergeForTest(base, override)
	if base.TasksBranch.AutoCommit == nil || *base.TasksBranch.AutoCommit != false {
		t.Errorf("AutoCommit = %v, want false (overridden)", base.TasksBranch.AutoCommit)
	}
}

func TestDeepMergePromptContext(t *testing.T) {
	base := &config.Config{}
	base.PromptContext.Header = "# Parent Header"

	override := &config.Config{}
	override.PromptContext.Header = "# Child Header"

	config.DeepMergeForTest(base, override)
	if base.PromptContext.Header != "# Child Header" {
		t.Errorf("Header = %q, want # Child Header", base.PromptContext.Header)
	}

	base2 := &config.Config{}
	base2.PromptContext.Header = "# Only Parent"
	config.DeepMergeForTest(base2, &config.Config{})
	if base2.PromptContext.Header != "# Only Parent" {
		t.Errorf("Header = %q, want # Only Parent (inherited)", base2.PromptContext.Header)
	}
}

func TestDeepMergeGitDeps(t *testing.T) {
	base := &config.Config{}
	base.Git.Deps.Symlink = []string{"/lib"}
	base.Git.Deps.Copy = []string{"/config"}

	override := &config.Config{}
	override.Git.Deps.Symlink = []string{"/lib-v2", "/extra"}
	config.DeepMergeForTest(base, override)

	if len(base.Git.Deps.Symlink) != 2 || base.Git.Deps.Symlink[0] != "/lib-v2" {
		t.Errorf("Symlink = %v, want [/lib-v2 /extra]", base.Git.Deps.Symlink)
	}
	if len(base.Git.Deps.Copy) != 1 || base.Git.Deps.Copy[0] != "/config" {
		t.Errorf("Copy = %v, want [/config] (inherited)", base.Git.Deps.Copy)
	}
}

func TestDeepMergeWatchdog(t *testing.T) {
	base := &config.Config{}
	base.Watchdog.CheckIntervalSeconds = 30
	base.Watchdog.MaxRetries = 3
	base.Watchdog.OnMaxRetries = "blocked"

	override := &config.Config{}
	override.Watchdog.MaxRetries = 5
	config.DeepMergeForTest(base, override)

	if base.Watchdog.CheckIntervalSeconds != 30 {
		t.Errorf("CheckInterval = %d, want 30", base.Watchdog.CheckIntervalSeconds)
	}
	if base.Watchdog.MaxRetries != 5 {
		t.Errorf("MaxRetries = %d, want 5", base.Watchdog.MaxRetries)
	}
	if base.Watchdog.OnMaxRetries != "blocked" {
		t.Errorf("OnMaxRetries = %q, want blocked", base.Watchdog.OnMaxRetries)
	}
}

func TestDeepMergeProvidersRunnersRoles(t *testing.T) {
	base := &config.Config{}
	base.Providers = []config.Provider{{Name: "p1"}}
	base.Runners = []config.Runner{{Name: "r1"}}
	base.Roles = []config.Role{{Name: "coder"}}

	override := &config.Config{}
	override.Providers = []config.Provider{{Name: "p2"}}
	override.Roles = []config.Role{{Name: "qa"}}

	config.DeepMergeForTest(base, override)

	if len(base.Providers) != 2 {
		t.Errorf("Providers len = %d, want 2", len(base.Providers))
	}
	if len(base.Runners) != 1 {
		t.Errorf("Runners len = %d, want 1", len(base.Runners))
	}
	if len(base.Roles) != 2 {
		t.Errorf("Roles len = %d, want 2", len(base.Roles))
	}
}

type testStore struct {
	storage.Store
	chainFn func(ctx context.Context, id string) ([]*domain.Project, error)
}

func (ts *testStore) GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error) {
	return ts.chainFn(ctx, id)
}

func TestResolveProjectConfigChainNotFound(t *testing.T) {
	store := &testStore{
		chainFn: func(ctx context.Context, id string) ([]*domain.Project, error) {
			return nil, context.DeadlineExceeded
		},
	}
	_, err := config.ResolveProjectConfig(context.Background(), store, "nonexistent")
	if err == nil {
		t.Error("ResolveProjectConfig should error when chain lookup fails")
	}
}
