package policy

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
	"github.com/rzv/agents-orchestrator/internal/worktree"
)

type Orchestrator struct {
	store storage.Store
}

func NewOrchestrator(store storage.Store) *Orchestrator {
	return &Orchestrator{store: store}
}

type WorktreeResult struct {
	Path       string
	Branch     string
	ResourceID string
	BaseRef    string
	Cleanup    cfgv2.CleanupPolicy
	SetupLog   []string
}

func (o *Orchestrator) Provision(ctx context.Context, projectID, taskID string, policy *cfgv2.WorktreePolicy) (*WorktreeResult, error) {
	if policy == nil || policy.Strategy == cfgv2.WorktreeStrategyNone {
		return &WorktreeResult{Path: "", Branch: "", Cleanup: policyCleanup(policy)}, nil
	}

	if policy.Strategy == cfgv2.WorktreeStrategyProjectWorktree {
		return o.createProjectWorktree(ctx, projectID, taskID, policy)
	}

	return nil, fmt.Errorf("worktree strategy %q not supported in MVP", policy.Strategy)
}

func (o *Orchestrator) createProjectWorktree(ctx context.Context, projectID, taskID string, policy *cfgv2.WorktreePolicy) (*WorktreeResult, error) {
	if policy.Resource == "" {
		return nil, fmt.Errorf("worktree resource not specified in policy")
	}

	resource, err := o.findResourceByName(ctx, projectID, domain.ResourceTypeGitRepo, policy.Resource)
	if err != nil {
		return nil, fmt.Errorf("find resource %q: %w", policy.Resource, err)
	}

	baseBranch := "main"
	slug := deriveSlug(taskID, "")
	branchTemplate := policy.BranchTemplate
	if branchTemplate == "" {
		branchTemplate = "agents/{{.TaskID}}-{{.Timestamp}}"
	}
	branchName := strings.NewReplacer(
		"{{.TaskID}}", taskID,
		"{{.Timestamp}}", fmt.Sprintf("%d", time.Now().Unix()),
		"{{.Slug}}", slug,
	).Replace(branchTemplate)

	worktreeRoot, err := worktreeRootForProject(projectID, taskID)
	if err != nil {
		return nil, fmt.Errorf("worktree root: %w", err)
	}

	if err := validatePaths(policy.Paths); err != nil {
		return nil, fmt.Errorf("path validation: %w", err)
	}

	path, branch, err := worktree.CreateWithBranch(taskID, baseBranch, worktreeRoot, branchName)
	if err != nil {
		return nil, fmt.Errorf("create worktree: %w", err)
	}

	result := &WorktreeResult{
		Path:       path,
		Branch:     branch,
		ResourceID: resource.ID,
		BaseRef:    baseBranch,
		Cleanup:    policyCleanup(policy),
	}

	setupLog, err := o.runSetupCommands(ctx, path, policy.SetupCommands, policy.SetupTimeout)
	result.SetupLog = setupLog
	if err != nil {
		return result, fmt.Errorf("setup commands failed (worktree preserved at %s): %w", path, err)
	}

	return result, nil
}

func (o *Orchestrator) findResourceByName(ctx context.Context, projectID string, resourceType domain.ResourceType, name string) (*domain.ProjectResource, error) {
	resources, err := o.store.ListResources(ctx, storage.ResourceFilter{
		ProjectID: projectID,
		Type:      resourceType,
	})
	if err != nil {
		return nil, err
	}
	for _, r := range resources {
		if r.Name == name {
			return r, nil
		}
	}
	return nil, sql.ErrNoRows
}

type CleanupResult struct {
	WorktreePath  string
	CleanupPolicy cfgv2.CleanupPolicy
	Success       bool
	Message        string
}

func (o *Orchestrator) Cleanup(ctx context.Context, result *WorktreeResult) (*CleanupResult, error) {
	if result == nil || result.Path == "" {
		return &CleanupResult{
			WorktreePath:  "",
			CleanupPolicy: cfgv2.CleanupAfterReview,
			Success:       true,
			Message:       "nothing to clean up",
		}, nil
	}
	switch result.Cleanup {
	case cfgv2.CleanupKeep, cfgv2.CleanupManual:
		return &CleanupResult{
			WorktreePath:  result.Path,
			CleanupPolicy: result.Cleanup,
			Success:       true,
			Message:       fmt.Sprintf("worktree preserved at %s (policy: %s)", result.Path, result.Cleanup),
		}, nil
	case cfgv2.CleanupOnSuccess, cfgv2.CleanupAfterReview:
		err := worktree.Remove(result.Path, result.Branch)
		if err != nil {
			return &CleanupResult{
				WorktreePath:  result.Path,
				CleanupPolicy: result.Cleanup,
				Success:       false,
				Message:        fmt.Sprintf("failed to clean up worktree at %s: %v", result.Path, err),
			}, err
		}
		return &CleanupResult{
			WorktreePath:  result.Path,
			CleanupPolicy: result.Cleanup,
			Success:       true,
			Message:        fmt.Sprintf("worktree at %s cleaned up (policy: %s)", result.Path, result.Cleanup),
		}, nil
	default:
		return &CleanupResult{
			WorktreePath:  result.Path,
			CleanupPolicy: result.Cleanup,
			Success:       true,
			Message:        fmt.Sprintf("unknown cleanup policy %q; no action taken", result.Cleanup),
		}, nil
	}
}

func (o *Orchestrator) runSetupCommands(ctx context.Context, worktreePath string, commands []string, timeoutStr string) ([]string, error) {
	if len(commands) == 0 {
		return nil, nil
	}

	timeout := 120 * time.Second
	if timeoutStr != "" {
		if parsed, err := time.ParseDuration(timeoutStr); err == nil {
			timeout = parsed
		}
	}

	var log []string
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for i, cmdStr := range commands {
		parts := strings.Fields(cmdStr)
		if len(parts) == 0 {
			continue
		}
		cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
		cmd.Dir = worktreePath
		cmd.Env = os.Environ()

		out, err := cmd.CombinedOutput()
		line := fmt.Sprintf("[%d/%d] $ %s\n%s", i+1, len(commands), cmdStr, strings.TrimSpace(string(out)))
		log = append(log, line)

		if err != nil {
			return log, fmt.Errorf("setup command %d failed: %w\n%s", i+1, err, line)
		}
	}

	return log, nil
}

func worktreeRootForProject(projectID, taskID string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".agents", "projects", projectID, "worktrees", taskID), nil
}

func policyCleanup(policy *cfgv2.WorktreePolicy) cfgv2.CleanupPolicy {
	if policy == nil {
		return cfgv2.CleanupAfterReview
	}
	if policy.Cleanup == "" {
		return cfgv2.CleanupAfterReview
	}
	return policy.Cleanup
}

func validatePaths(pathRules cfgv2.PathRules) error {
	for _, path := range pathRules.Deny {
		abs := path
		if !filepath.IsAbs(path) {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			abs = filepath.Join(home, path)
		}
		if isRestrictedPath(abs) {
			return fmt.Errorf("denied path %q not needed in deny list — already restricted by default", path)
		}
	}
	return nil
}

func isRestrictedPath(abs string) bool {
	restricted := []string{
		"/",
		"/home",
	}
	home, err := os.UserHomeDir()
	if err == nil {
		restricted = append(restricted, home)
	}
	for _, r := range restricted {
		if abs == r {
			return true
		}
	}
	return false
}

// deriveSlug produces a filesystem-safe, URL-safe slug from a taskID and
// optional description. It lowercases, replaces non-alphanumeric runs with
// hyphens, trims leading/trailing hyphens, and limits length. The description
// parameter is used when available; otherwise the taskID is used as the basis.
// This function is used by the branch template interpolator for {{.Slug}}.
func deriveSlug(taskID, description string) string {
	src := description
	if src == "" {
		src = taskID
	}
	src = strings.ToLower(src)
	var b strings.Builder
	prevHyphen := false
	for _, r := range src {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			prevHyphen = false
		} else if !prevHyphen {
			b.WriteRune('-')
			prevHyphen = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 64 {
		slug = slug[:64]
	}
	return slug
}
