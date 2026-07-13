package policy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type mockStore struct {
	resources []*domain.ProjectResource
}

func (m *mockStore) ListResources(ctx context.Context, filter storage.ResourceFilter) ([]*domain.ProjectResource, error) {
	var result []*domain.ProjectResource
	for _, r := range m.resources {
		if r.ProjectID == filter.ProjectID && r.Type == filter.Type {
			result = append(result, r)
		}
	}
	if result == nil {
		result = []*domain.ProjectResource{}
	}
	return result, nil
}

func (m *mockStore) FindResourceByURI(ctx context.Context, resourceType domain.ResourceType, uri string) (*domain.ProjectResource, error) {
	for _, r := range m.resources {
		if r.Type == resourceType && r.URI == uri {
			return r, nil
		}
	}
	return nil, nil
}

func (m *mockStore) CreateTask(ctx context.Context, task *domain.Task) error { return nil }
func (m *mockStore) GetTask(ctx context.Context, id string) (*domain.Task, error) { return nil, nil }
func (m *mockStore) ListTasks(ctx context.Context, filter storage.TaskFilter) ([]*domain.Task, error) { return nil, nil }
func (m *mockStore) UpdateTask(ctx context.Context, task *domain.Task) error { return nil }
func (m *mockStore) UpdateTaskStatus(ctx context.Context, id string, status domain.TaskStatus) error { return nil }
func (m *mockStore) DeleteTask(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateTaskLink(ctx context.Context, link *domain.TaskLink) error { return nil }
func (m *mockStore) GetTaskLink(ctx context.Context, id string) (*domain.TaskLink, error) { return nil, nil }
func (m *mockStore) ListTaskLinks(ctx context.Context, taskID string) ([]*domain.TaskLink, error) { return nil, nil }
func (m *mockStore) DeleteTaskLink(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreatePlan(ctx context.Context, plan *domain.Plan) error { return nil }
func (m *mockStore) GetPlan(ctx context.Context, id string) (*domain.Plan, error) { return nil, nil }
func (m *mockStore) ListPlans(ctx context.Context, taskID string) ([]*domain.Plan, error) { return nil, nil }
func (m *mockStore) UpdatePlanStatus(ctx context.Context, id string, status domain.PlanStatus) error { return nil }
func (m *mockStore) DeletePlan(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateSession(ctx context.Context, session *domain.AgentSession) error { return nil }
func (m *mockStore) GetSession(ctx context.Context, id string) (*domain.AgentSession, error) { return nil, nil }
func (m *mockStore) ListSessions(ctx context.Context, filter storage.SessionFilter) ([]*domain.AgentSession, error) { return nil, nil }
func (m *mockStore) UpdateSession(ctx context.Context, session *domain.AgentSession) error { return nil }
func (m *mockStore) UpdateSessionStatus(ctx context.Context, id string, status domain.SessionStatus) error { return nil }
func (m *mockStore) DeleteSession(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateApproval(ctx context.Context, approval *domain.Approval) error { return nil }
func (m *mockStore) GetApproval(ctx context.Context, id string) (*domain.Approval, error) { return nil, nil }
func (m *mockStore) ListApprovals(ctx context.Context, filter storage.ApprovalFilter) ([]*domain.Approval, error) { return nil, nil }
func (m *mockStore) UpdateApproval(ctx context.Context, approval *domain.Approval) error { return nil }
func (m *mockStore) DeleteApproval(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateArtifact(ctx context.Context, artifact *domain.Artifact) error { return nil }
func (m *mockStore) GetArtifact(ctx context.Context, id string) (*domain.Artifact, error) { return nil, nil }
func (m *mockStore) ListArtifacts(ctx context.Context, filter storage.ArtifactFilter) ([]*domain.Artifact, error) { return nil, nil }
func (m *mockStore) DeleteArtifact(ctx context.Context, id string) error { return nil }
func (m *mockStore) AppendEvent(ctx context.Context, event *domain.Event) error { return nil }
func (m *mockStore) ListEvents(ctx context.Context, filter storage.EventFilter) ([]*domain.Event, error) { return nil, nil }
func (m *mockStore) GetLastEventHash(ctx context.Context) (string, error) { return "", nil }
func (m *mockStore) VerifyEventIntegrity(ctx context.Context) error { return nil }
func (m *mockStore) ListAuditRecords(ctx context.Context, filter storage.AuditFilter) ([]*domain.AuditRecord, error) { return nil, nil }
func (m *mockStore) CreateAuditRecord(ctx context.Context, record *domain.AuditRecord) error { return nil }
func (m *mockStore) CreateSecret(ctx context.Context, secret *domain.Secret) error { return nil }
func (m *mockStore) GetSecret(ctx context.Context, id string, callerAgent, callerRunner string) (*domain.Secret, error) { return nil, nil }
func (m *mockStore) GetSecretMetadata(ctx context.Context, id string) (*domain.SecretMetadata, error) { return nil, nil }
func (m *mockStore) ListSecrets(ctx context.Context, workspaceID string) ([]*domain.SecretMetadata, error) { return nil, nil }
func (m *mockStore) RotateSecret(ctx context.Context, id string, encryptedValue []byte, nonce []byte) error { return nil }
func (m *mockStore) DeleteSecret(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateProject(ctx context.Context, project *domain.Project) error { return nil }
func (m *mockStore) GetProject(ctx context.Context, id string) (*domain.Project, error) { return nil, nil }
func (m *mockStore) ListProjects(ctx context.Context, filter storage.ProjectFilter) ([]*domain.Project, error) { return nil, nil }
func (m *mockStore) GetProjectChain(ctx context.Context, id string) ([]*domain.Project, error) { return nil, nil }
func (m *mockStore) UpdateProject(ctx context.Context, project *domain.Project) error { return nil }
func (m *mockStore) DeleteProject(ctx context.Context, id string) error { return nil }
func (m *mockStore) CreateResource(ctx context.Context, resource *domain.ProjectResource) error { return nil }
func (m *mockStore) GetResource(ctx context.Context, id string) (*domain.ProjectResource, error) { return nil, nil }
func (m *mockStore) DeleteResource(ctx context.Context, id string) error { return nil }
func (m *mockStore) SetProjectID(ctx context.Context, projectID string) error { return nil }
func (m *mockStore) CreateConfigSource(ctx context.Context, source *domain.ConfigSource) error { return nil }
func (m *mockStore) GetConfigSource(ctx context.Context, id string) (*domain.ConfigSource, error) { return nil, nil }
func (m *mockStore) ListConfigSources(ctx context.Context, projectID string) ([]*domain.ConfigSource, error) { return nil, nil }
func (m *mockStore) CreateConfigSnapshot(ctx context.Context, snapshot *domain.EffectiveConfigSnapshot) error { return nil }
func (m *mockStore) GetConfigSnapshot(ctx context.Context, id string) (*domain.EffectiveConfigSnapshot, error) { return nil, nil }
func (m *mockStore) ListConfigSnapshots(ctx context.Context, projectID string) ([]*domain.EffectiveConfigSnapshot, error) { return nil, nil }
func (m *mockStore) CreateSessionInvocation(ctx context.Context, inv *domain.SessionInvocation) error { return nil }
func (m *mockStore) GetSessionInvocation(ctx context.Context, id string) (*domain.SessionInvocation, error) { return nil, nil }
func (m *mockStore) ListSessionInvocations(ctx context.Context, sessionID string) ([]*domain.SessionInvocation, error) { return nil, nil }
func (m *mockStore) CreateSessionResult(ctx context.Context, result *domain.SessionResult) error { return nil }
func (m *mockStore) GetSessionResult(ctx context.Context, id string) (*domain.SessionResult, error) { return nil, nil }
func (m *mockStore) ListSessionResults(ctx context.Context, sessionID string) ([]*domain.SessionResult, error) { return nil, nil }
func (m *mockStore) CreateStreamRecord(ctx context.Context, record *domain.StreamRecord) error { return nil }
func (m *mockStore) ListStreamRecords(ctx context.Context, sessionID string, limit, offset int) ([]*domain.StreamRecord, error) { return nil, nil }
func (m *mockStore) Migrate(ctx context.Context) error { return nil }
func (m *mockStore) Close() error { return nil }

func TestProvisionNoneStrategy(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	result, err := orch.Provision(context.Background(), "proj-1", "task-1", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyNone,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Path != "" {
		t.Errorf("expected empty path for none strategy, got %q", result.Path)
	}
	if result.Branch != "" {
		t.Errorf("expected empty branch for none strategy, got %q", result.Branch)
	}
}

func TestProvisionNilPolicy(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	result, err := orch.Provision(context.Background(), "proj-1", "task-1", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Path != "" {
		t.Errorf("expected empty path for nil policy, got %q", result.Path)
	}
}

func TestProvisionUnsupportedStrategy(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	_, err := orch.Provision(context.Background(), "proj-1", "task-1", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyDirectMount,
	})
	if err == nil {
		t.Fatal("expected error for unsupported strategy")
	}
}

func TestProvisionMissingResource(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	_, err := orch.Provision(context.Background(), "proj-1", "task-1", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyProjectWorktree,
	})
	if err == nil {
		t.Fatal("expected error for missing resource in policy")
	}
}

func TestProvisionResourceNotFound(t *testing.T) {
	store := &mockStore{
		resources: []*domain.ProjectResource{
			{ID: "r-1", ProjectID: "proj-1", Type: domain.ResourceTypeGitRepo, Name: "other-repo", URI: "https://git.example/other"},
		},
	}
	orch := NewOrchestrator(store)
	_, err := orch.Provision(context.Background(), "proj-1", "task-1", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyProjectWorktree,
		Resource: "my-repo",
	})
	if err == nil {
		t.Fatal("expected error when resource not found")
	}
}

func TestCleanupNilResult(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	res, err := orch.Cleanup(context.Background(), nil)
	if err != nil {
		t.Errorf("expected nil error for nil result: %v", err)
	}
	if !res.Success {
		t.Errorf("expected Success=true for nil result")
	}
}

func TestCleanupEmptyPath(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	result := &WorktreeResult{Path: ""}
	res, err := orch.Cleanup(context.Background(), result)
	if err != nil {
		t.Errorf("expected nil error for empty path: %v", err)
	}
	if !res.Success {
		t.Errorf("expected Success=true for empty path")
	}
}

func TestCleanupKeepPolicy(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "wt-cleanup-keep-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	orch := NewOrchestrator(&mockStore{})
	result := &WorktreeResult{
		Path:    tmpDir,
		Branch:  "task/test-keep",
		Cleanup: cfgv2.CleanupKeep,
	}
	res, err := orch.Cleanup(context.Background(), result)
	if err != nil {
		t.Errorf("unexpected error for keep policy: %v", err)
	}
	if !res.Success {
		t.Errorf("expected Success=true for keep policy")
	}
	if res.WorktreePath != tmpDir {
		t.Errorf("expected WorktreePath=%q, got %q", tmpDir, res.WorktreePath)
	}
}

func TestCleanupManualPolicy(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "wt-cleanup-manual-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	orch := NewOrchestrator(&mockStore{})
	result := &WorktreeResult{
		Path:    tmpDir,
		Branch:  "task/test-manual",
		Cleanup: cfgv2.CleanupManual,
	}
	res, err := orch.Cleanup(context.Background(), result)
	if err != nil {
		t.Errorf("unexpected error for manual policy: %v", err)
	}
	if !res.Success {
		t.Errorf("expected Success=true for manual policy")
	}
	if res.WorktreePath != tmpDir {
		t.Errorf("expected WorktreePath=%q, got %q", tmpDir, res.WorktreePath)
	}
}

func TestCleanupOnSuccessNeedsGit(t *testing.T) {
	t.Skip("needs git")
}

func TestPolicyCleanupDefaults(t *testing.T) {
	cleanup := policyCleanup(nil)
	if cleanup != cfgv2.CleanupAfterReview {
		t.Errorf("expected cleanup_after_review for nil policy, got %q", cleanup)
	}

	cleanup = policyCleanup(&cfgv2.WorktreePolicy{})
	if cleanup != cfgv2.CleanupAfterReview {
		t.Errorf("expected cleanup_after_review for zero-value cleanup, got %q", cleanup)
	}

	cleanup = policyCleanup(&cfgv2.WorktreePolicy{Cleanup: cfgv2.CleanupOnSuccess})
	if cleanup != cfgv2.CleanupOnSuccess {
		t.Errorf("expected cleanup_on_success, got %q", cleanup)
	}
}

func TestPathValidationRestricted(t *testing.T) {
	err := validatePaths(cfgv2.PathRules{
		Deny: []string{"/"},
	})
	if err == nil {
		t.Fatal("expected error for / deny")
	}

	err = validatePaths(cfgv2.PathRules{
		Deny: []string{"/home"},
	})
	if err == nil {
		t.Fatal("expected error for /home deny")
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		err = validatePaths(cfgv2.PathRules{
			Deny: []string{home},
		})
		if err == nil {
			t.Fatal("expected error for home dir deny")
		}
	}
}

func TestPathValidationAllowed(t *testing.T) {
	err := validatePaths(cfgv2.PathRules{
		Deny: []string{"/some/specific/path"},
	})
	if err != nil {
		t.Errorf("unexpected error for non-restricted path: %v", err)
	}

	err = validatePaths(cfgv2.PathRules{})
	if err != nil {
		t.Errorf("unexpected error for empty rules: %v", err)
	}
}

func TestDenyPathDefaultList(t *testing.T) {
	denied := []string{".env", ".ssh", ".aws", ".gcloud", ".config/kilo", ".config/opencode"}
	for _, d := range denied {
		found := false
		for _, def := range defaultDenyPaths {
			if def == d {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%q not in default deny list", d)
		}
	}

	for _, expected := range defaultDenyPaths {
		if expected == "" {
			t.Error("empty string in default deny list")
		}
	}
}

func TestSetupCommandTimeout(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})

	tmpDir, err := os.MkdirTemp("", "wt-setup-timeout-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	log, err := orch.runSetupCommands(context.Background(), tmpDir, []string{
		"sleep 3",
	}, "500ms")

	if err == nil {
		t.Error("expected timeout error for command exceeding timeout")
	}
	if log == nil {
		t.Error("expected log entries even on timeout")
	}
}

func TestSetupCommandSuccess(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})

	tmpDir, err := os.MkdirTemp("", "wt-setup-ok-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	log, err := orch.runSetupCommands(context.Background(), tmpDir, []string{
		"echo hello",
	}, "10s")

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(log) != 1 {
		t.Fatalf("expected 1 log entry, got %d", len(log))
	}
}

func TestSetupCommandEmptyCommands(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})
	log, err := orch.runSetupCommands(context.Background(), "/tmp", nil, "")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if log != nil {
		t.Errorf("expected nil log for empty commands, got %v", log)
	}
}

func TestBranchTemplateDefault(t *testing.T) {
	store := &mockStore{
		resources: []*domain.ProjectResource{
			{ID: "r-1", ProjectID: "proj-1", Type: domain.ResourceTypeGitRepo, Name: "my-repo", URI: "https://git.example/repo"},
		},
	}
	orch := NewOrchestrator(store)

	_, err := orch.Provision(context.Background(), "proj-1", "my-task-id", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyProjectWorktree,
		Resource: "my-repo",
	})
	if err == nil {
		t.Fatal("expected git error (no git repo), but got nil")
	}
	_ = orch
}

func TestWorktreeRootForProject(t *testing.T) {
	root, err := worktreeRootForProject("proj-x", "task-y")
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	expected := filepath.Join(home, ".agents", "projects", "proj-x", "worktrees", "task-y")
	if root != expected {
		t.Errorf("expected %q, got %q", expected, root)
	}
}

func TestValidatePathsForWorktreeNoHomePath(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "wt-validate-paths-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	err = ValidatePathsForWorktree(tmpDir)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestShouldSymlink(t *testing.T) {
	if ShouldSymlink("/home/user/.env", cfgv2.PathRules{Symlink: []string{"*.txt"}}) {
		t.Error("expected false for denied path regardless of allowlist")
	}
	if !ShouldSymlink("/home/user/project/file.txt", cfgv2.PathRules{Symlink: []string{"*.txt"}}) {
		t.Error("expected true for path matching allowlist")
	}
	if ShouldSymlink("/home/user/project/file.go", cfgv2.PathRules{Symlink: []string{"*.txt"}}) {
		t.Error("expected false for path not matching allowlist")
	}
	if ShouldSymlink("/home/user/project/file.go", cfgv2.PathRules{}) {
		t.Error("expected false when no allowlist specified (deny by default)")
	}
}

func TestShouldCopy(t *testing.T) {
	if ShouldCopy("/home/user/.env", cfgv2.PathRules{Copy: []string{"*.cfg"}}) {
		t.Error("expected false for denied path regardless of allowlist")
	}
	if !ShouldCopy("/home/user/project/app.cfg", cfgv2.PathRules{Copy: []string{"*.cfg"}}) {
		t.Error("expected true for path matching allowlist")
	}
	if ShouldCopy("/home/user/project/app.toml", cfgv2.PathRules{Copy: []string{"*.cfg"}}) {
		t.Error("expected false for path not matching allowlist")
	}
	if ShouldCopy("/home/user/project/file.go", cfgv2.PathRules{}) {
		t.Error("expected false when no allowlist specified (deny by default)")
	}
}

func gitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func TestProvisionProjectWorktreeNeedsGit(t *testing.T) {
	if !gitAvailable() {
		t.Skip("needs git")
	}

	t.Skip("requires full git repo setup; unit test skipped")
}

func TestSetupCommandInvalidTimeout(t *testing.T) {
	orch := NewOrchestrator(&mockStore{})

	tmpDir, err := os.MkdirTemp("", "wt-setup-invtimeout-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	_, err = orch.runSetupCommands(context.Background(), tmpDir, []string{
		"echo test",
	}, "not-a-duration")

	if err != nil {
		t.Fatalf("expected fallback to default timeout, got: %v", err)
	}
}

func TestDeriveSlug(t *testing.T) {
	tests := []struct {
		taskID      string
		description string
		want        string
	}{
		{"abc-123", "", "abc-123"},
		{"abc-123", "Fix login bug", "fix-login-bug"},
		{"abc-123", "Update README.md & docs", "update-readme-md-docs"},
		{"ABC_DEF", "", "abc-def"},
		{"task", "A very long description that exceeds the sixty four character limit for slug generation", "a-very-long-description-that-exceeds-the-sixty-four-character-li"},
	}
	for _, tt := range tests {
		t.Run(tt.taskID+"/"+tt.description, func(t *testing.T) {
			got := deriveSlug(tt.taskID, tt.description)
			if got != tt.want {
				t.Errorf("deriveSlug(%q, %q) = %q, want %q", tt.taskID, tt.description, got, tt.want)
			}
		})
	}
}

func TestFindResourceByNameAcrossProjects(t *testing.T) {
	store := &mockStore{
		resources: []*domain.ProjectResource{
			{ID: "r-1", ProjectID: "proj-a", Type: domain.ResourceTypeGitRepo, Name: "shared-name"},
			{ID: "r-2", ProjectID: "proj-b", Type: domain.ResourceTypeGitRepo, Name: "other-name"},
		},
	}
	orch := NewOrchestrator(store)

	resource, err := orch.findResourceByName(context.Background(), "proj-a", domain.ResourceTypeGitRepo, "shared-name")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resource.ID != "r-1" {
		t.Errorf("expected r-1, got %s", resource.ID)
	}

	_, err = orch.findResourceByName(context.Background(), "proj-a", domain.ResourceTypeGitRepo, "other-name")
	if err == nil {
		t.Error("expected error for resource in different project")
	}
}

func TestProvisionSetupFailurePreservesWorktree(t *testing.T) {
	if !gitAvailable() {
		t.Skip("needs git")
	}

	repoDir, err := os.MkdirTemp("", "wt-setup-fail-repo-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(repoDir)

	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	runGit("init")
	runGit("config", "user.email", "test@test.com")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	runGit("branch", "-M", "main")
	runGit("remote", "add", "origin", repoDir)

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repoDir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(origDir)

	store := &mockStore{
		resources: []*domain.ProjectResource{
			{ID: "r-1", ProjectID: "proj-1", Type: domain.ResourceTypeGitRepo, Name: "my-repo", URI: repoDir},
		},
	}
	orch := NewOrchestrator(store)

	result, err := orch.Provision(context.Background(), "proj-1", "task-setup-fail", &cfgv2.WorktreePolicy{
		Strategy:      cfgv2.WorktreeStrategyProjectWorktree,
		Resource:      "my-repo",
		SetupCommands: []string{"false"},
	})

	if err == nil {
		t.Fatal("expected setup failure error, got nil")
	}
	if result == nil {
		t.Fatal("expected non-nil result even on setup failure")
	}
	if result.Path == "" {
		t.Error("expected WorktreePath to be non-empty (worktree should be preserved on setup failure)")
	}
	if result.Branch == "" {
		t.Error("expected Branch to be non-empty (worktree should be preserved on setup failure)")
	}

	if !strings.Contains(err.Error(), "setup commands failed") {
		t.Errorf("expected error to mention setup failure, got: %v", err)
	}

	if result.Path != "" {
		branch := result.Branch
		runGit("worktree", "remove", result.Path)
		runGit("branch", "-D", branch)
		os.RemoveAll(result.Path)
	}
}

func TestProvisionCreatesWorktreeNeedsGit(t *testing.T) {
	t.Skip("needs git")

	store := &mockStore{
		resources: []*domain.ProjectResource{
			{ID: "r-1", ProjectID: "proj-1", Type: domain.ResourceTypeGitRepo, Name: "my-repo", URI: "."},
		},
	}

	tmpDir, err := os.MkdirTemp("", "wt-provision-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	_ = tmpDir
	_ = time.Second

	orch := NewOrchestrator(store)
	_, err = orch.Provision(context.Background(), "proj-1", "task-provision-1", &cfgv2.WorktreePolicy{
		Strategy: cfgv2.WorktreeStrategyProjectWorktree,
		Resource: "my-repo",
	})
	if err != nil {
		t.Fatal(err)
	}
}
