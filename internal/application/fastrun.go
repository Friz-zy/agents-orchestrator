package application

import (
	"context"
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
//   - the request string is stored as task title/description, passes secret
//     fingerprint validation like any other metadata, and is never executed.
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
}

func NewFastRun(store ports.Store, ids ports.IDGenerator, clock ports.Clock, canon ports.PathCanonicalizer, inspector ports.WorkspaceInspector, register *RegisterProject, createTask *CreateTask, transition *TransitionTask) *FastRun {
	return &FastRun{store: store, ids: ids, clock: clock, canon: canon, inspector: inspector, register: register, createTask: createTask, transition: transition}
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
	Actor           string
}

type FastRunResult struct {
	Project       domain.Project
	Resource      domain.Resource
	Task          domain.Task
	Mode          string // concrete mode for StartSession ("" lets StartSession default)
	DynamicProj   bool   // true when this call created the project
	DiscoveryKind string // "explicit" | "discovered" | "created"
}

// Resolve performs discovery and task preparation. It intentionally does NOT
// spawn anything; the CLI composes it with StartSession so every execution
// still crosses the single policy/snapshot/audit path.
func (uc *FastRun) Resolve(ctx context.Context, in FastRunInput) (FastRunResult, error) {
	if strings.TrimSpace(in.Request) == "" && in.TaskID == "" {
		return FastRunResult{}, fmt.Errorf("run: request is required when --task is absent")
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
		resolved, created, err := uc.discoverProject(ctx, in.WorkingDir)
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

	uc.auditResolution(ctx, result, in)
	return result, nil
}

type discovered struct {
	project  domain.Project
	resource domain.Resource
}

// discoverProject finds the longest canonical git_repo resource prefix of the
// working directory; ties break on the lowest project id. With no match it
// creates a dynamic project rooted at the containing git toplevel. Outside a
// git repository it fails with an actionable error.
func (uc *FastRun) discoverProject(ctx context.Context, workDir string) (discovered, bool, error) {
	cwd, err := uc.canon.CanonicalLocalURI(workDir)
	if err != nil {
		return discovered{}, false, fmt.Errorf("run: canonicalize working directory: %w", err)
	}
	bestLen := -1
	var best discovered
	projects, err := uc.store.ListProjects(ctx)
	if err != nil {
		return discovered{}, false, err
	}
	for _, project := range projects {
		resources, err := uc.store.ListResources(ctx, project.ID)
		if err != nil {
			return discovered{}, false, err
		}
		for _, res := range resources {
			if res.Type != domain.ResourceTypeGitRepo || !filepath.IsAbs(res.URI) {
				continue
			}
			if !withinPrefix(res.URI, cwd) {
				continue
			}
			length := len(res.URI)
			if length > bestLen || (length == bestLen && project.ID < best.project.ID) {
				bestLen = length
				best = discovered{project: project, resource: res}
			}
		}
	}
	if bestLen >= 0 {
		return best, false, nil
	}
	toplevel, err := uc.inspector.GitToplevel(ctx, cwd)
	if err != nil {
		return discovered{}, false, fmt.Errorf("run: no registered project contains %s and it is not inside a git repository; register one with 'agents project register' or pass --project", cwd)
	}
	reg, err := uc.register.Execute(ctx, RegisterProjectInput{
		Name:      "dynamic-" + filepath.Base(toplevel),
		CreatedBy: actorOrLocal(""),
		Resource:  ResourceInput{Type: domain.ResourceTypeGitRepo, Name: filepath.Base(toplevel), URI: toplevel},
	})
	if err != nil {
		return discovered{}, false, fmt.Errorf("run: create dynamic project: %w", err)
	}
	return discovered{project: reg.Project, resource: reg.Resource}, true, nil
}

// withinPrefix reports whether target equals dir or lives beneath it, on
// separator boundaries.
func withinPrefix(dir, target string) bool {
	if dir == target {
		return true
	}
	return strings.HasPrefix(target, strings.TrimRight(dir, string(filepath.Separator))+string(filepath.Separator))
}

// executionResource returns the canonical git_repo resource of the project,
// preferring the one that contains the working directory.
func (uc *FastRun) executionResource(ctx context.Context, projectID domain.ID, workDir string) (domain.Resource, error) {
	resources, err := uc.store.ListResources(ctx, projectID)
	if err != nil {
		return domain.Resource{}, err
	}
	var candidates []domain.Resource
	for _, res := range resources {
		if res.Type == domain.ResourceTypeGitRepo && filepath.IsAbs(res.URI) {
			candidates = append(candidates, res)
		}
	}
	if len(candidates) == 0 {
		return domain.Resource{}, fmt.Errorf("run: project has no executable git resource")
	}
	sort.Slice(candidates, func(i, j int) bool { return len(candidates[i].URI) > len(candidates[j].URI) })
	if workDir != "" {
		if cwd, err := uc.canon.CanonicalLocalURI(workDir); err == nil {
			for _, res := range candidates {
				if withinPrefix(res.URI, cwd) {
					return res, nil
				}
			}
		}
	}
	return candidates[0], nil
}

// auditResolution records how run resolved its targets. Details carry ids and
// kinds only — never request text beyond the already-audited task record.
func (uc *FastRun) auditResolution(ctx context.Context, result FastRunResult, in FastRunInput) {
	detail := fmt.Sprintf("resolved project=%s kind=%s task=%s profile=%s",
		string(result.Project.ID), result.DiscoveryKind, string(result.Task.ID), in.Profile)
	if in.ProfileProvider != "" {
		detail += " provider=" + in.ProfileProvider
	}
	if in.ProfileModel != "" {
		detail += " model=" + in.ProfileModel
	}
	raw, err := uc.ids.New()
	if err != nil {
		return
	}
	_ = uc.store.Atomic(ctx, func(tx ports.Tx) error {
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
