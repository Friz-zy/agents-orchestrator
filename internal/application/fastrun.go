package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// FastRun implements the `agents run` entry point (ROADMAP Fast Run CLI,
// plans/006 Фаза 5): resolve the current directory to a project (explicit >
// longest canonical resource prefix > dynamic project), auto-create the task
// when none is given, and return everything StartSession needs.
//
// Security invariants (ADR-011, ADR-008):
//   - discovery only reads; dynamic project creation reuses RegisterProject
//     with its full validation and audit trail;
//   - git origin is never treated as an execution path — only canonical local
//     paths are;
//   - request and launch metadata pass secret-fingerprint validation before
//     project/task persistence, and the request is never executed as a command.
//
// Known ceiling: continuation (--continue / HistoryBundle) and provider/model
// profile references are not implemented in this increment; profiles are
// resolved by explicit name only.
type FastRun struct {
	store      ports.Store
	ids        ports.IDGenerator
	clock      ports.Clock
	canon      ports.PathCanonicalizer
	inspector  ports.WorkspaceInspector
	register   *RegisterProject
	createTask *CreateTask
	transition *TransitionTask
	vault      ports.SecretVault
}

func NewFastRun(store ports.Store, ids ports.IDGenerator, clock ports.Clock, canon ports.PathCanonicalizer, inspector ports.WorkspaceInspector, register *RegisterProject, createTask *CreateTask, transition *TransitionTask, vault ...ports.SecretVault) *FastRun {
	var secretVault ports.SecretVault
	if len(vault) > 0 {
		secretVault = vault[0]
	}
	return &FastRun{store: store, ids: ids, clock: clock, canon: canon, inspector: inspector, register: register, createTask: createTask, transition: transition, vault: secretVault}
}

type FastRunInput struct {
	WorkingDir      string // caller's current directory (already absolute)
	Request         string // natural-language request; becomes the task title
	ProjectID       domain.ID
	TaskID          domain.ID // optional explicit task reuse
	Profile         string    // resolved by the CLI from config before this use case
	ProfileProvider string    // optional provider reference recorded in audit
	ProfileModel    string    // optional model reference recorded in audit
	Mode            string    // execution mode override (ADR-011); may stay empty
	ModeExplicit    bool      // true only when the caller explicitly selected a mode
	ResourceRef     string    // optional canonical resource selected by discovery
	Actor           string
}

type FastRunResult struct {
	Project       domain.Project
	Resource      domain.Resource
	ResourceRef   string
	Task          domain.Task
	Mode          string // concrete mode for StartSession
	DynamicProj   bool   // true when this call created the project
	DiscoveryKind string // "explicit" | "discovered" | "created"
	WorkspaceKind string // "git" or "non-git"
}

// Resolve performs discovery and task preparation. It intentionally does NOT
// spawn anything; the CLI composes it with StartSession so every execution
// still crosses the single policy/snapshot/audit path.
func (uc *FastRun) Resolve(ctx context.Context, in FastRunInput) (FastRunResult, error) {
	if strings.TrimSpace(in.Request) == "" && in.TaskID == "" {
		return FastRunResult{}, fmt.Errorf("run: request is required when --task is absent")
	}
	if strings.TrimSpace(in.Mode) != "" {
		if _, err := domain.NormalizeExecutionMode(domain.ExecutionMode(in.Mode)); err != nil {
			return FastRunResult{}, fmt.Errorf("run: %w", err)
		}
	}
	for field, value := range map[string]string{"profile": string(in.Profile), "provider": in.ProfileProvider, "model": in.ProfileModel} {
		if value != "" && !domain.ValidReferenceToken(value) {
			return FastRunResult{}, fmt.Errorf("run: %s must be a reference token", field)
		}
	}
	if err := uc.validateInputMaterial(ctx, in); err != nil {
		return FastRunResult{}, err
	}
	result := FastRunResult{Mode: in.Mode}

	switch {
	case in.ProjectID != "":
		project, err := uc.store.GetProject(ctx, in.ProjectID)
		if err != nil {
			if err == ports.ErrNotFound {
				return FastRunResult{}, fmt.Errorf("run: project %q not found", string(in.ProjectID))
			}
			return FastRunResult{}, err
		}
		result.Project = project
		result.DiscoveryKind = "explicit"
	case in.TaskID != "":
		task, err := uc.store.GetTask(ctx, in.TaskID)
		if err != nil {
			if err == ports.ErrNotFound {
				return FastRunResult{}, fmt.Errorf("run: task %q not found", string(in.TaskID))
			}
			return FastRunResult{}, err
		}
		project, err := uc.store.GetProject(ctx, task.ProjectID)
		if err != nil {
			return FastRunResult{}, err
		}
		result.Project = project
		result.Task = task
		result.DiscoveryKind = "explicit"
	default:
		resolved, created, err := uc.discoverProjectWithMode(ctx, in.WorkingDir, in.Mode, in.ModeExplicit, in.Actor)
		if err != nil {
			return FastRunResult{}, err
		}
		result.Project = resolved.project
		result.Resource = resolved.resource
		result.DynamicProj = created
		if created {
			result.DiscoveryKind = "created"
		} else {
			result.DiscoveryKind = "discovered"
		}
	}

	// Resource for execution (needed even for explicit projects).
	resource, err := uc.executionResource(ctx, result.Project.ID, in.WorkingDir)
	if err != nil {
		return FastRunResult{}, err
	}
	result.Resource = resource
	result.ResourceRef = resource.URI
	result.WorkspaceKind = workspaceKind(resource.Type)
	mode, err := effectiveFastRunMode(in.Mode, in.ModeExplicit, resource.Type)
	if err != nil {
		return FastRunResult{}, err
	}
	result.Mode = string(mode)

	// Task preparation.
	if result.Task.ID == "" && in.TaskID != "" {
		task, err := uc.store.GetTask(ctx, in.TaskID)
		if err != nil {
			return FastRunResult{}, err
		}
		result.Task = task
	}
	if result.Task.ID == "" {
		title := strings.TrimSpace(in.Request)
		if len(title) > 200 {
			title = title[:200]
		}
		task, err := uc.createTask.Execute(ctx, CreateTaskInput{ProjectID: result.Project.ID, Title: title, Description: in.Request, CreatedBy: in.Actor})
		if err != nil {
			return FastRunResult{}, fmt.Errorf("run: auto-create task: %w", err)
		}
		for _, status := range []domain.TaskStatus{domain.TaskStatusReady, domain.TaskStatusRunning} {
			if _, err := uc.transition.Execute(ctx, TransitionTaskInput{TaskID: task.ID, To: status, Actor: actorOrLocal(in.Actor)}); err != nil {
				return FastRunResult{}, fmt.Errorf("run: prepare task: %w", err)
			}
		}
		// Reflect the post-transition state, not the creation snapshot.
		refreshed, err := uc.store.GetTask(ctx, task.ID)
		if err != nil {
			return FastRunResult{}, err
		}
		result.Task = refreshed
	}

	if err := uc.auditResolution(ctx, result, in); err != nil {
		return FastRunResult{}, fmt.Errorf("run: record resolution audit: %w", err)
	}
	return result, nil
}

type discovered struct {
	project  domain.Project
	resource domain.Resource
}

// discoverProject is the backwards-compatible discovery entry point used by
// tests and callers that do not supply an explicit mode.
func (uc *FastRun) discoverProject(ctx context.Context, workDir string) (discovered, bool, error) {
	return uc.discoverProjectWithMode(ctx, workDir, "", false, "")
}

// discoverProjectWithMode canonicalizes and classifies the actual working
// directory, then resolves or creates its project in one SQLite transaction.
// A non-Git directory is represented honestly as local_dir and can only use
// current-worktree execution; it is never relabeled as git_repo.
func (uc *FastRun) discoverProjectWithMode(ctx context.Context, workDir, mode string, modeExplicit bool, actor string) (discovered, bool, error) {
	cwd, gitRoot, isGit, err := uc.inspectWorkspace(ctx, workDir)
	if err != nil {
		return discovered{}, false, err
	}
	if !isGit {
		if !modeExplicit {
			return discovered{}, false, fmt.Errorf("run: non-Git working directories require an explicit current-directory mode")
		}
		normalized, normErr := domain.NormalizeExecutionMode(domain.ExecutionMode(mode))
		if normErr != nil {
			return discovered{}, false, fmt.Errorf("run: %w", normErr)
		}
		if normalized == domain.ExecutionModeIsolated {
			return discovered{}, false, fmt.Errorf("run: non-Git working directories require current-directory mode; --isolated is not supported")
		}
	}
	return uc.resolveOrCreateProject(ctx, cwd, gitRoot, isGit, actor)
}

func (uc *FastRun) inspectWorkspace(ctx context.Context, workDir string) (string, string, bool, error) {
	cwd, err := canonicalExistingPath(uc.canon, workDir)
	if err != nil {
		return "", "", false, fmt.Errorf("run: canonicalize working directory: %w", err)
	}
	if uc.inspector == nil {
		return "", "", false, fmt.Errorf("run: workspace inspector unavailable")
	}
	gitRoot, gitErr := uc.inspector.GitToplevel(ctx, cwd)
	if gitErr != nil {
		if !errors.Is(gitErr, ports.ErrNotGitRepository) {
			return "", "", false, fmt.Errorf("run: inspect working directory")
		}
		return cwd, "", false, nil
	}
	canonicalRoot, err := canonicalExistingPath(uc.canon, gitRoot)
	if err != nil || !withinPrefix(canonicalRoot, cwd) {
		return "", "", false, fmt.Errorf("run: git root is not a canonical parent of the working directory")
	}
	return cwd, canonicalRoot, true, nil
}

// resolveOrCreateProject keeps lookup and dynamic creation under the same
// immediate SQLite transaction. This prevents parallel projectless launches
// from creating duplicate projects for one canonical root.
func (uc *FastRun) resolveOrCreateProject(ctx context.Context, cwd, gitRoot string, isGit bool, actor string) (discovered, bool, error) {
	if uc.register == nil {
		return discovered{}, false, fmt.Errorf("run: project registration unavailable")
	}
	var result discovered
	created := false
	err := uc.store.Atomic(ctx, func(tx ports.Tx) error {
		projects, err := tx.ListProjects(ctx)
		if err != nil {
			return err
		}
		best, found, err := uc.findContainingResource(ctx, tx, projects, cwd)
		if err != nil {
			return err
		}
		if found {
			result = best
			return nil
		}

		root, resourceType := cwd, domain.ResourceTypeLocalDir
		if isGit {
			root, resourceType = gitRoot, domain.ResourceTypeGitRepo
		}
		base := filepath.Base(root)
		registered, err := uc.register.registerTx(ctx, tx, RegisterProjectInput{
			Name:      "dynamic-" + base,
			CreatedBy: actorOrLocal(actor),
			Resource:  ResourceInput{Type: resourceType, Name: base, URI: root},
		}, root, uc.clock.Now())
		if err != nil {
			return fmt.Errorf("run: create dynamic project: %w", err)
		}
		result = discovered{project: registered.Project, resource: registered.Resource}
		created = true
		return nil
	})
	if err != nil {
		return discovered{}, false, err
	}
	return result, created, nil
}

func (uc *FastRun) findContainingResource(ctx context.Context, tx ports.Tx, projects []domain.Project, cwd string) (discovered, bool, error) {
	bestLen := -1
	var best discovered
	for _, project := range projects {
		resources, err := tx.ListResources(ctx, project.ID)
		if err != nil {
			return discovered{}, false, err
		}
		for _, resource := range resources {
			if !executableResourcePath(resource) || !withinPrefix(resource.URI, cwd) {
				continue
			}
			length := len(resource.URI)
			if length > bestLen || (length == bestLen && containingResourceBefore(project, resource, best)) {
				bestLen = length
				best = discovered{project: project, resource: resource}
			}
		}
	}
	return best, bestLen >= 0, nil
}

func containingResourceBefore(project domain.Project, resource domain.Resource, current discovered) bool {
	if current.project.ID == "" || project.ID != current.project.ID {
		return current.project.ID == "" || project.ID < current.project.ID
	}
	return resource.ID < current.resource.ID
}

// withinPrefix reports whether target equals dir or lives beneath it, on
// separator boundaries.
func withinPrefix(dir, target string) bool {
	if dir == target {
		return true
	}
	return strings.HasPrefix(target, strings.TrimRight(dir, string(filepath.Separator))+string(filepath.Separator))
}

// executionResource returns the canonical local executable resource of the
// project, preferring the one that contains the working directory.
func (uc *FastRun) executionResource(ctx context.Context, projectID domain.ID, workDir string) (domain.Resource, error) {
	resources, err := uc.store.ListResources(ctx, projectID)
	if err != nil {
		return domain.Resource{}, err
	}
	var candidates []domain.Resource
	for _, res := range resources {
		if executableResourcePath(res) {
			candidates = append(candidates, res)
		}
	}
	if len(candidates) == 0 {
		return domain.Resource{}, fmt.Errorf("run: project has no executable git resource")
	}
	sort.Slice(candidates, func(i, j int) bool {
		if len(candidates[i].URI) != len(candidates[j].URI) {
			return len(candidates[i].URI) > len(candidates[j].URI)
		}
		return candidates[i].ID < candidates[j].ID
	})
	if workDir != "" {
		if cwd, err := canonicalExistingPath(uc.canon, workDir); err == nil {
			for _, res := range candidates {
				if withinPrefix(res.URI, cwd) {
					return res, nil
				}
			}
		}
	}
	return candidates[0], nil
}

func canonicalExistingPath(canon ports.PathCanonicalizer, raw string) (string, error) {
	if existing, ok := canon.(ports.ExistingPathCanonicalizer); ok {
		return existing.CanonicalExistingLocalURI(raw)
	}
	return canon.CanonicalLocalURI(raw)
}

func executableResourcePath(resource domain.Resource) bool {
	if (resource.Type != domain.ResourceTypeGitRepo && resource.Type != domain.ResourceTypeLocalDir) || !filepath.IsAbs(resource.URI) || filepath.Clean(resource.URI) != resource.URI {
		return false
	}
	return !domain.IsRemoteURI(resource.URI)
}

func workspaceKind(resourceType domain.ResourceType) string {
	if resourceType == domain.ResourceTypeLocalDir {
		return "non-git"
	}
	return "git"
}

func effectiveFastRunMode(raw string, explicit bool, resourceType domain.ResourceType) (domain.ExecutionMode, error) {
	mode, err := domain.NormalizeExecutionMode(domain.ExecutionMode(raw))
	if err != nil {
		return "", fmt.Errorf("run: %w", err)
	}
	if resourceType == domain.ResourceTypeLocalDir && !explicit {
		return "", fmt.Errorf("run: non-Git working directories require an explicit current-directory mode")
	}
	if resourceType == domain.ResourceTypeLocalDir && mode == domain.ExecutionModeIsolated {
		if explicit {
			return "", fmt.Errorf("run: non-Git working directories require current-directory mode; --isolated is not supported")
		}
		return domain.ExecutionModeCurrent, nil
	}
	return mode, nil
}

func (uc *FastRun) validateInputMaterial(ctx context.Context, in FastRunInput) error {
	if uc.vault == nil {
		return nil
	}
	refs, err := uc.vault.List(ctx)
	if err != nil {
		return fmt.Errorf("run: validate request material")
	}
	fields := []string{in.Request, in.Actor, in.Profile, in.ProfileProvider, in.ProfileModel, in.Mode}
	for start := 0; start < len(refs); start += 32 {
		end := start + 32
		if end > len(refs) {
			end = len(refs)
		}
		if err := uc.vault.ValidateNoSecretMaterial(ctx, refs[start:end], fields); err != nil {
			return fmt.Errorf("run: request contains known secret material")
		}
	}
	return nil
}

// auditResolution records how run resolved its targets. Details carry ids and
// kinds only — never request text beyond the already-audited task record.
func (uc *FastRun) auditResolution(ctx context.Context, result FastRunResult, in FastRunInput) error {
	detail := fmt.Sprintf("resolved project=%s kind=%s workspace=%s resource=%s resource_type=%s mode=%s setup_hook=%s task=%s profile=%s",
		string(result.Project.ID), result.DiscoveryKind, result.WorkspaceKind, string(result.Resource.ID), result.Resource.Type, result.Mode, domain.WorktreeSetupHook, string(result.Task.ID), in.Profile)
	if in.ProfileProvider != "" {
		detail += " provider=" + in.ProfileProvider
	}
	if in.ProfileModel != "" {
		detail += " model=" + in.ProfileModel
	}
	raw, err := uc.ids.New()
	if err != nil {
		return err
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		taskID := result.Task.ID
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{
			ID:        domain.ID("audit_" + string(raw)),
			ProjectID: result.Project.ID,
			TaskID:    &taskID,
			Actor:     actorOrLocal(in.Actor),
			Action:    "run.resolved",
			Detail:    detail,
			CreatedAt: uc.clock.Now(),
		})
		return err
	})
}

func actorOrLocal(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "local"
	}
	return actor
}
