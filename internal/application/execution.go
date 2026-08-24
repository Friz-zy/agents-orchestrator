package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// StartSession is the Phase-2 local execution use case. It records a complete
// immutable request before provisioning, applies compiled policy before secret
// resolution/spawn, and waits for the supervised child to reach a terminal state.
type StartSession struct {
	store            ports.Store
	ids              ports.IDGenerator
	clock            ports.Clock
	runners          ports.RunnerResolver
	worktrees        ports.WorktreeProvisioner
	vault            ports.SecretVault
	logs             ports.LogStore
	timeout          time.Duration
	approvalRequired bool
	artifacts        ports.ArtifactCollector
}

type StartSessionOptions struct {
	ApprovalRequired bool
	Artifacts        ports.ArtifactCollector
}

func NewStartSession(store ports.Store, ids ports.IDGenerator, clock ports.Clock, runners ports.RunnerResolver, worktrees ports.WorktreeProvisioner, vault ports.SecretVault, logs ports.LogStore, timeout time.Duration, options ...StartSessionOptions) *StartSession {
	uc := &StartSession{store: store, ids: ids, clock: clock, runners: runners, worktrees: worktrees, vault: vault, logs: logs, timeout: timeout}
	if len(options) > 0 {
		uc.approvalRequired, uc.artifacts = options[0].ApprovalRequired, options[0].Artifacts
	}
	return uc
}

type SecretBinding struct {
	Name string
	Ref  domain.SecretRef
}
type StartSessionInput struct {
	TaskID        domain.ID
	Actor         string
	Argv          []string
	BaseRef       string
	Branch        string
	Environment   []string
	Secrets       []SecretBinding
	Artifacts     []string
	ExecutionMode string            // "", "isolated_worktree" (default) or "current_worktree" (ADR-011)
	RunnerType    string            // "", or a profile-selected runner (ADR-014); empty = node default
	ToolMetadata  map[string]string // non-secret tool facts persisted with the snapshot (ADR-012)
}
type StartSessionResult struct {
	Session  domain.Session
	Snapshot domain.ExecutionSnapshot
}

const (
	policyLocalSingleUser         = "allow:local-single-user"
	policyLocalSingleUserApproval = "require:local-single-user-approval"
)

func (uc *StartSession) Execute(ctx context.Context, in StartSessionInput) (result StartSessionResult, err error) {
	if len(in.Argv) == 0 || strings.TrimSpace(in.Argv[0]) == "" {
		return StartSessionResult{}, fmt.Errorf("start session: argv is required")
	}
	executionMode, err := domain.NormalizeExecutionMode(domain.ExecutionMode(in.ExecutionMode))
	if err != nil {
		return StartSessionResult{}, fmt.Errorf("start session: %w", err)
	}
	in.ExecutionMode = string(executionMode)
	requestedType := domain.RunnerType(strings.TrimSpace(in.RunnerType))
	resolvedRunner := uc.runners.Default()
	if requestedType != "" {
		resolvedRunner, err = uc.runners.RunnerFor(requestedType)
		if err != nil {
			return StartSessionResult{}, fmt.Errorf("start session: %w", err)
		}
	}
	requestedType = resolvedRunner.Type()
	if in.BaseRef == "" {
		in.BaseRef = "HEAD"
	}
	if in.Branch == "" {
		in.Branch = "agents/session"
	}
	if err := validateEnvNames(in.Environment, in.Secrets); err != nil {
		return StartSessionResult{}, err
	}
	if err := validateArtifactPaths(in.Artifacts); err != nil {
		return StartSessionResult{}, err
	}
	// Environment values supplied to a CLI/use-case request would be plaintext
	// command input and could be secrets. Phase 2 therefore has no caller-defined
	// values: the runner uses its fixed allowlist plus vault-resolved bindings.
	// A future extension needs typed, non-secret config values and a redaction
	// review before this restriction can be relaxed.
	if len(in.Environment) != 0 {
		return StartSessionResult{}, fmt.Errorf("start session: caller environment values are not permitted")
	}
	if uc.runners == nil || uc.worktrees == nil || uc.vault == nil || uc.logs == nil {
		return StartSessionResult{}, fmt.Errorf("start session: execution dependencies unavailable")
	}
	for _, v := range in.Argv {
		if strings.ContainsRune(v, '\x00') {
			return StartSessionResult{}, fmt.Errorf("start session: argv contains NUL")
		}
	}
	// The configured local runners are the only approved ones. No policy scripts.
	if requestedType != domain.RunnerTypeShell && requestedType != domain.RunnerTypeTmux && requestedType != domain.RunnerTypeContainer {
		return StartSessionResult{}, fmt.Errorf("start session: runner denied by policy")
	}
	task, err := uc.store.GetTask(ctx, in.TaskID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return StartSessionResult{}, ErrTaskNotFound
		}
		return StartSessionResult{}, err
	}
	for _, binding := range in.Secrets {
		if binding.Ref.ID == "" || binding.Ref.Scope != "project:"+string(task.ProjectID) {
			return StartSessionResult{}, fmt.Errorf("start session: secret reference denied by policy")
		}
	}
	if err := uc.validateStartMaterial(ctx, in); err != nil {
		return StartSessionResult{}, err
	}
	if uc.approvalRequired {
		return uc.createWaitingApproval(ctx, in, requestedType)
	}
	now := uc.clock.Now()
	sidRaw, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	snapRaw, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	auditRaw, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		task, err := tx.GetTask(ctx, in.TaskID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return ErrTaskNotFound
			}
			return err
		}
		resources, err := tx.ListResources(ctx, task.ProjectID)
		if err != nil {
			return err
		}
		if len(resources) != 1 || resources[0].Type != domain.ResourceTypeGitRepo || !filepath.IsAbs(resources[0].URI) {
			return fmt.Errorf("start session: policy requires one canonical local git resource")
		}
		for _, binding := range in.Secrets {
			if binding.Ref.ID == "" || binding.Ref.Scope != "project:"+string(task.ProjectID) {
				return fmt.Errorf("start session: secret reference denied by policy")
			}
		}
		session := domain.Session{ID: domain.ID("sess_" + string(sidRaw)), TaskID: task.ID, ProjectID: task.ProjectID, RunnerType: requestedType, Status: domain.SessionStatusQueued, CreatedBy: in.Actor, CreatedAt: now, UpdatedAt: now, Version: 1}
		refs := make([]domain.SecretRef, 0, len(in.Secrets))
		envNames := append([]string(nil), in.Environment...)
		for _, b := range in.Secrets {
			refs = append(refs, b.Ref)
			envNames = append(envNames, b.Name)
		}
		snap := domain.ExecutionSnapshot{ID: domain.ID("snap_" + string(snapRaw)), SessionID: session.ID, RunnerType: requestedType, ResourceRef: resources[0].URI, SecretRefs: refs, Command: append([]string(nil), in.Argv...), Environment: envNames, ArtifactPaths: append([]string(nil), in.Artifacts...), BaseRef: in.BaseRef, Branch: in.Branch, Policy: policyLocalSingleUser, ExecutionMode: executionMode, ToolMetadata: copyToolMetadata(in.ToolMetadata), CreatedAt: now}
		if err := tx.CreateSession(ctx, session); err != nil {
			return err
		}
		if err := tx.CreateSnapshot(ctx, snap); err != nil {
			return err
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(auditRaw)), ProjectID: task.ProjectID, TaskID: &task.ID, SessionID: &session.ID, Actor: in.Actor, Action: "session.policy_allowed", Detail: auditDetail("%s launch policy allowed; secret references=%d", requestedType, len(refs)), CreatedAt: now}); err != nil {
			return err
		}
		result = StartSessionResult{session, snap}
		return nil
	})
	if err != nil {
		return StartSessionResult{}, err
	}
	return uc.launch(ctx, resolvedRunner, result.Session, result.Snapshot, in.Actor, in.Secrets)
}

// StartExisting launches a queued retry successor from its persisted immutable
// snapshot. It accepts no caller-provided argv, branch, refs, or environment.
func (uc *StartSession) StartExisting(ctx context.Context, sessionID domain.ID, actor string) (result StartSessionResult, err error) {
	session, err := uc.store.GetSession(ctx, sessionID)
	if err != nil {
		return StartSessionResult{}, err
	}
	snapshot, err := uc.store.GetSnapshot(ctx, sessionID)
	if err != nil {
		return StartSessionResult{}, err
	}
	if snapshot.RunnerType == "" || len(snapshot.Command) == 0 || snapshot.ResourceRef == "" || snapshot.BaseRef == "" || snapshot.Branch == "" {
		return StartSessionResult{}, fmt.Errorf("start session: snapshot is not a runnable configured-runner contract")
	}
	if err := validateArtifactPaths(snapshot.ArtifactPaths); err != nil {
		return StartSessionResult{}, err
	}
	existingRunner, err := uc.runners.RunnerFor(snapshot.RunnerType)
	if err != nil {
		return StartSessionResult{}, fmt.Errorf("start session: retry runner unavailable: %w", err)
	}
	if session.Status == domain.SessionStatusWaitingApproval {
		// A retry inherits a fresh pending approval. Returning its durable state is
		// a normal, non-launch outcome; callers must not treat it as a failed spawn.
		return StartSessionResult{Session: session, Snapshot: snapshot}, nil
	}
	if requiresApproval(snapshot) || uc.approvalRequired {
		approvals, err := uc.store.ListApprovals(ctx, sessionID)
		if err != nil {
			return StartSessionResult{}, err
		}
		if len(approvals) != 1 || approvals[0].Status != domain.ApprovalStatusApproved {
			return StartSessionResult{}, fmt.Errorf("start session: approval decision does not permit launch")
		}
	}
	if session.Status != domain.SessionStatusQueued {
		return StartSessionResult{}, fmt.Errorf("start session: existing session is not queued")
	}
	bindings, err := bindingsFromSnapshot(snapshot)
	if err != nil {
		return StartSessionResult{}, err
	}
	if err := uc.validateSnapshotMaterial(ctx, snapshot, actor); err != nil {
		return StartSessionResult{}, err
	}
	return uc.launch(ctx, existingRunner, session, snapshot, actor, bindings)
}

func (uc *StartSession) launch(ctx context.Context, runner ports.Runner, session domain.Session, snapshot domain.ExecutionSnapshot, actor string, bindings []SecretBinding) (result StartSessionResult, err error) {
	mode, err := domain.NormalizeExecutionMode(snapshot.ExecutionMode)
	if err != nil {
		return StartSessionResult{}, fmt.Errorf("start session: %w", err)
	}
	snapshot.ExecutionMode = mode
	currentMode := mode == domain.ExecutionModeCurrent

	startDetail := "worktree provisioning started"
	if currentMode {
		startDetail = "current worktree execution"
	}
	if err := uc.transition(ctx, session.ID, domain.SessionStatusStarting, actor, "session.starting", startDetail); err != nil {
		return StartSessionResult{}, err
	}
	worktreePath := ""
	if currentMode {
		// Current-worktree mode runs inside the operator-owned resource
		// directory (ADR-011). Validation is symlink-safe and fail-closed; no
		// provisioning and no cleanup ever touch that tree.
		if err := uc.worktrees.ValidateDir(ctx, snapshot.ResourceRef); err != nil {
			_ = uc.fail(ctx, session.ID, actor, "current worktree validation failed")
			return StartSessionResult{}, fmt.Errorf("start session: validate execution dir")
		}
		worktreePath = snapshot.ResourceRef
	} else {
		provisioned, err := uc.worktrees.Provision(ctx, ports.WorktreeRequest{Repository: snapshot.ResourceRef, BaseRef: snapshot.BaseRef, Branch: snapshot.Branch, SessionID: session.ID})
		if err != nil {
			_ = uc.fail(ctx, session.ID, actor, "worktree provisioning failed")
			// Worktree adapters may receive repository-controlled diagnostics. Do not
			// return them across this boundary before the spawn-time redactor exists.
			return StartSessionResult{}, fmt.Errorf("start session: provision worktree")
		}
		worktreePath = provisioned
	}
	async := false
	defer func() {
		if !async && !currentMode {
			_ = uc.worktrees.Cleanup(context.Background(), worktreePath)
		}
	}()
	// Secret bytes are acquired only after all durable policy/snapshot work and
	// worktree setup succeeds, immediately before building the child environment.
	values, err := uc.resolveBindings(ctx, bindings)
	if err != nil {
		_ = uc.fail(ctx, session.ID, actor, "secret resolution failed")
		return StartSessionResult{}, err
	}
	defer func() {
		if !async {
			zeroAll(values)
		}
	}()
	defer func() {
		if err != nil {
			err = redactError(err, values)
		}
	}()
	env := make([]string, 0, len(bindings))
	for i, binding := range bindings {
		pair, e := environmentPair(binding.Name, string(values[i]))
		if e != nil {
			_ = uc.fail(ctx, session.ID, actor, "secret environment rejected")
			return StartSessionResult{}, e
		}
		env = append(env, pair)
	}
	stdout, stderr := domain.NewRedactor(values), domain.NewRedactor(values)
	onLog := func(stream string, data []byte) error {
		r := stdout
		if stream == "stderr" {
			r = stderr
		}
		clean := r.Write(data)
		return uc.logs.Append(ctx, session.ID, stream, clean)
	}
	onStarted := func(runtime domain.SessionRuntime) error {
		return uc.running(ctx, session.ID, runtime, actor)
	}
	if runner.Type() == domain.RunnerTypeTmux {
		async = true
		return uc.launchTmux(ctx, runner, session, snapshot, actor, worktreePath, env, values, stdout, stderr, onLog, onStarted, !currentMode)
	}
	runResult, runErr := runner.Run(ctx, ports.RunRequest{SessionID: session.ID, Argv: snapshot.Command, Dir: worktreePath, Environment: env, Timeout: uc.timeout, OnStarted: onStarted, OnLog: onLog})
	if e := uc.logs.Append(ctx, session.ID, "stdout", stdout.Close()); e != nil && runErr == nil {
		runErr = e
	}
	if e := uc.logs.Append(ctx, session.ID, "stderr", stderr.Close()); e != nil && runErr == nil {
		runErr = e
	}
	if runErr == nil && uc.artifacts != nil && len(snapshot.ArtifactPaths) != 0 {
		if e := uc.collectArtifacts(ctx, session, worktreePath, snapshot.ArtifactPaths, values); e != nil {
			runErr = e
		}
	}
	current, e := uc.store.GetSession(ctx, session.ID)
	if e != nil {
		return StartSessionResult{}, e
	}
	if current.Status == domain.SessionStatusCanceled {
		return StartSessionResult{current, snapshot}, nil
	}
	if runErr != nil {
		_ = uc.fail(ctx, session.ID, actor, "runner failure")
		return StartSessionResult{}, fmt.Errorf("start session: %w", runErr)
	}
	final := domain.SessionStatusSucceeded
	action, detail := "session.completed", fmt.Sprintf("runner completed with exit code %d", runResult.ExitCode)
	if runResult.Canceled {
		final, action, detail = domain.SessionStatusCanceled, "session.canceled", "runner context canceled"
	}
	if runResult.TimedOut {
		final = domain.SessionStatusTimedOut
	} else if runResult.ExitCode != 0 {
		final = domain.SessionStatusFailed
	}
	if err := uc.transition(ctx, session.ID, final, actor, action, detail); err != nil {
		return StartSessionResult{}, err
	}
	current, _ = uc.store.GetSession(ctx, session.ID)
	return StartSessionResult{current, snapshot}, nil
}

// launchTmux returns after tmux has created an attachable session and the
// runtime metadata has been durably registered. Completion remains supervised
// in-process when available; bootstrap reconciliation handles a later CLI
// process observing a retained terminal pane.
func (uc *StartSession) launchTmux(ctx context.Context, runner ports.Runner, session domain.Session, snapshot domain.ExecutionSnapshot, actor, worktreePath string, env []string, values [][]byte, stdout, stderr *domain.Redactor, onLog func(string, []byte) error, onStarted func(domain.SessionRuntime) error, cleanupWorktree bool) (StartSessionResult, error) {
	started := make(chan error, 1)
	var once sync.Once
	signalStarted := func(err error) { once.Do(func() { started <- err }) }
	go func() {
		defer zeroAll(values)
		defer func() {
			if cleanupWorktree {
				_ = uc.worktrees.Cleanup(context.Background(), worktreePath)
			}
		}()
		startedCallback := func(runtime domain.SessionRuntime) error {
			err := onStarted(runtime)
			signalStarted(err)
			return err
		}
		runResult, runErr := runner.Run(ctx, ports.RunRequest{SessionID: session.ID, Argv: snapshot.Command, Dir: worktreePath, Environment: env, Timeout: uc.timeout, OnStarted: startedCallback, OnLog: onLog})
		signalStarted(runErr)
		_ = uc.completeRun(context.Background(), session, snapshot, actor, worktreePath, values, stdout, stderr, runResult, runErr)
	}()
	if err := <-started; err != nil {
		return StartSessionResult{}, fmt.Errorf("start session: %w", err)
	}
	current, err := uc.store.GetSession(ctx, session.ID)
	if err != nil {
		return StartSessionResult{}, err
	}
	return StartSessionResult{Session: current, Snapshot: snapshot}, nil
}

func (uc *StartSession) completeRun(ctx context.Context, session domain.Session, snapshot domain.ExecutionSnapshot, actor, worktreePath string, values [][]byte, stdout, stderr *domain.Redactor, runResult ports.RunResult, runErr error) error {
	if err := uc.logs.Append(ctx, session.ID, "stdout", stdout.Close()); err != nil && runErr == nil {
		runErr = err
	}
	if err := uc.logs.Append(ctx, session.ID, "stderr", stderr.Close()); err != nil && runErr == nil {
		runErr = err
	}
	if runErr == nil && uc.artifacts != nil && len(snapshot.ArtifactPaths) != 0 {
		if err := uc.collectArtifacts(ctx, session, worktreePath, snapshot.ArtifactPaths, values); err != nil {
			runErr = err
		}
	}
	current, err := uc.store.GetSession(ctx, session.ID)
	if err != nil {
		return err
	}
	if current.Status == domain.SessionStatusCanceled {
		return nil
	}
	if runErr != nil {
		return uc.fail(ctx, session.ID, actor, "runner failure")
	}
	final := domain.SessionStatusSucceeded
	action, detail := "session.completed", fmt.Sprintf("runner completed with exit code %d", runResult.ExitCode)
	if runResult.Canceled {
		final, action, detail = domain.SessionStatusCanceled, "session.canceled", "runner context canceled"
	}
	if runResult.TimedOut {
		final = domain.SessionStatusTimedOut
	} else if runResult.ExitCode != 0 {
		final = domain.SessionStatusFailed
	}
	return uc.transition(ctx, session.ID, final, actor, action, detail)
}

// createWaitingApproval records an immutable, non-runnable session and its
// pending gate before secret resolution, worktree provisioning, or process spawn.
func (uc *StartSession) createWaitingApproval(ctx context.Context, in StartSessionInput, runnerType domain.RunnerType) (StartSessionResult, error) {
	now := uc.clock.Now()
	sid, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	snapID, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	approvalID, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	auditID, err := uc.ids.New()
	if err != nil {
		return StartSessionResult{}, err
	}
	var result StartSessionResult
	err = uc.store.Atomic(ctx, func(tx ports.Tx) error {
		task, err := tx.GetTask(ctx, in.TaskID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return ErrTaskNotFound
			}
			return err
		}
		resources, err := tx.ListResources(ctx, task.ProjectID)
		if err != nil {
			return err
		}
		if len(resources) != 1 || resources[0].Type != domain.ResourceTypeGitRepo || !filepath.IsAbs(resources[0].URI) {
			return fmt.Errorf("start session: policy requires one canonical local git resource")
		}
		for _, binding := range in.Secrets {
			if binding.Ref.ID == "" || binding.Ref.Scope != "project:"+string(task.ProjectID) {
				return fmt.Errorf("start session: secret reference denied by policy")
			}
		}
		refs, names := make([]domain.SecretRef, 0, len(in.Secrets)), make([]string, 0, len(in.Secrets))
		for _, binding := range in.Secrets {
			refs, names = append(refs, binding.Ref), append(names, binding.Name)
		}
		session := domain.Session{ID: domain.ID("sess_" + string(sid)), TaskID: task.ID, ProjectID: task.ProjectID, RunnerType: runnerType, Status: domain.SessionStatusWaitingApproval, CreatedBy: in.Actor, CreatedAt: now, UpdatedAt: now, Version: 1}
		snapshot := domain.ExecutionSnapshot{ID: domain.ID("snap_" + string(snapID)), SessionID: session.ID, RunnerType: runnerType, ResourceRef: resources[0].URI, SecretRefs: refs, Command: append([]string(nil), in.Argv...), Environment: names, ArtifactPaths: append([]string(nil), in.Artifacts...), BaseRef: in.BaseRef, Branch: in.Branch, Policy: policyLocalSingleUserApproval, CreatedAt: now}
		approval := domain.Approval{ID: domain.ID("approval_" + string(approvalID)), TaskID: &task.ID, SessionID: &session.ID, Status: domain.ApprovalStatusPending, CreatedAt: now}
		if err := tx.CreateSession(ctx, session); err != nil {
			return err
		}
		if err := tx.CreateSnapshot(ctx, snapshot); err != nil {
			return err
		}
		if err := tx.CreateApproval(ctx, approval); err != nil {
			return err
		}
		if _, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(auditID)), ProjectID: task.ProjectID, TaskID: &task.ID, SessionID: &session.ID, Actor: in.Actor, Action: "session.approval_required", Detail: "local single-user approval required before runner launch", CreatedAt: now}); err != nil {
			return err
		}
		result = StartSessionResult{Session: session, Snapshot: snapshot}
		return nil
	})
	if err != nil {
		return StartSessionResult{}, err
	}
	return result, nil
}

func requiresApproval(snapshot domain.ExecutionSnapshot) bool {
	return snapshot.Policy == policyLocalSingleUserApproval
}

func (uc *StartSession) collectArtifacts(ctx context.Context, session domain.Session, worktree string, paths []string, values [][]byte) error {
	collected, err := uc.artifacts.Collect(ctx, ports.ArtifactCollectRequest{SessionID: session.ID, Worktree: worktree, Paths: paths, Secrets: values})
	if err != nil {
		return fmt.Errorf("start session: collect artifacts: %w", err)
	}
	auditID, err := uc.ids.New()
	if err != nil {
		return err
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		for i := range collected {
			raw, err := uc.ids.New()
			if err != nil {
				return err
			}
			collected[i].ID, collected[i].SessionID, collected[i].CreatedAt = domain.ID("artifact_"+string(raw)), session.ID, uc.clock.Now()
			if err := tx.CreateArtifact(ctx, collected[i]); err != nil {
				return err
			}
		}
		_, err := tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(auditID)), ProjectID: session.ProjectID, TaskID: &session.TaskID, SessionID: &session.ID, Actor: "system", Action: "artifact.collected", Detail: auditDetail("collected %d redacted artifacts", len(collected)), CreatedAt: uc.clock.Now()})
		return err
	})
}

// validateStartMaterial checks every caller-controlled value that will become
// durable without returning a secret value to the application layer.
func (uc *StartSession) validateStartMaterial(ctx context.Context, in StartSessionInput) error {
	refs := make([]domain.SecretRef, 0, len(in.Secrets))
	fields := []string{string(in.TaskID), in.Actor, in.BaseRef, in.Branch}
	fields = append(fields, in.Argv...)
	fields = append(fields, in.Environment...)
	fields = append(fields, in.Artifacts...)
	for _, binding := range in.Secrets {
		refs = append(refs, binding.Ref)
		fields = append(fields, binding.Name, binding.Ref.ID, binding.Ref.Scope)
	}
	if err := uc.vault.ValidateNoSecretMaterial(ctx, refs, fields); err != nil {
		return fmt.Errorf("start session: request contains known secret material")
	}
	return nil
}

func (uc *StartSession) validateSnapshotMaterial(ctx context.Context, snapshot domain.ExecutionSnapshot, actor string) error {
	fields := []string{string(snapshot.SessionID), snapshot.ResourceRef, snapshot.BaseRef, snapshot.Branch, snapshot.Policy, actor}
	fields = append(fields, snapshot.Command...)
	fields = append(fields, snapshot.Environment...)
	fields = append(fields, snapshot.ArtifactPaths...)
	for _, ref := range snapshot.SecretRefs {
		fields = append(fields, ref.ID, ref.Scope)
	}
	if err := uc.vault.ValidateNoSecretMaterial(ctx, snapshot.SecretRefs, fields); err != nil {
		return fmt.Errorf("start session: snapshot contains known secret material")
	}
	return nil
}

func redactError(err error, values [][]byte) error {
	return errors.New(domain.RedactKnownSecrets(err.Error(), values))
}

func (uc *StartSession) resolveBindings(ctx context.Context, bindings []SecretBinding) ([][]byte, error) {
	values := make([][]byte, 0, len(bindings))
	for _, binding := range bindings {
		value, err := uc.vault.Resolve(ctx, binding.Ref)
		if err != nil {
			zeroAll(values)
			return nil, fmt.Errorf("start session: resolve secret reference")
		}
		values = append(values, value)
	}
	return values, nil
}

func bindingsFromSnapshot(snapshot domain.ExecutionSnapshot) ([]SecretBinding, error) {
	if len(snapshot.SecretRefs) != len(snapshot.Environment) {
		return nil, fmt.Errorf("start session: snapshot secret contract is invalid")
	}
	bindings := make([]SecretBinding, len(snapshot.SecretRefs))
	for i, ref := range snapshot.SecretRefs {
		if _, err := environmentPair(snapshot.Environment[i], ""); err != nil {
			return nil, fmt.Errorf("start session: snapshot secret contract is invalid")
		}
		bindings[i] = SecretBinding{Name: snapshot.Environment[i], Ref: ref}
	}
	return bindings, nil
}

func zeroAll(values [][]byte) {
	for _, value := range values {
		zero(value)
	}
}

func validateEnvNames(env []string, secrets []SecretBinding) error {
	seen := map[string]bool{}
	for _, entry := range env {
		if strings.Count(entry, "=") < 1 {
			return fmt.Errorf("start session: environment must use NAME=value")
		}
		name := strings.SplitN(entry, "=", 2)[0]
		if _, err := environmentPair(name, ""); err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("start session: duplicate environment name")
		}
		seen[name] = true
	}
	for _, b := range secrets {
		if _, err := environmentPair(b.Name, ""); err != nil {
			return err
		}
		if seen[b.Name] {
			return fmt.Errorf("start session: duplicate environment name")
		}
		seen[b.Name] = true
	}
	return nil
}
func validateArtifactPaths(paths []string) error {
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" || filepath.IsAbs(path) {
			return fmt.Errorf("start session: artifact path must be a non-empty relative path")
		}
		clean := filepath.Clean(path)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("start session: artifact path escapes worktree")
		}
		if _, ok := seen[clean]; ok {
			return fmt.Errorf("start session: duplicate artifact path")
		}
		seen[clean] = struct{}{}
	}
	return nil
}
func environmentPair(name, value string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("start session: empty environment name")
	}
	for i, c := range name {
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return "", fmt.Errorf("start session: invalid environment name")
		}
	}
	return name + "=" + value, nil
}
func zero(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
func (uc *StartSession) transition(ctx context.Context, id domain.ID, to domain.SessionStatus, actor, action, detail string) error {
	now := uc.clock.Now()
	raw, err := uc.ids.New()
	if err != nil {
		return err
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		s, err := tx.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if err := domain.TransitionSession(&s, to); err != nil {
			return err
		}
		if err := tx.UpdateSessionStatus(ctx, id, s.Version, to, now); err != nil {
			return err
		}
		_, err = tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: s.ProjectID, TaskID: &s.TaskID, SessionID: &s.ID, Actor: actor, Action: action, Detail: detail, CreatedAt: now})
		return err
	})
}
func (uc *StartSession) running(ctx context.Context, id domain.ID, runtime domain.SessionRuntime, actor string) error {
	now := uc.clock.Now()
	raw, err := uc.ids.New()
	if err != nil {
		return err
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		s, err := tx.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if s.Status == domain.SessionStatusCanceled {
			return fmt.Errorf("session canceled before process registration")
		}
		if err := domain.TransitionSession(&s, domain.SessionStatusRunning); err != nil {
			return err
		}
		if err := tx.UpdateSessionStatus(ctx, id, s.Version, domain.SessionStatusRunning, now); err != nil {
			return err
		}
		if err := tx.SetSessionRuntime(ctx, id, s.Version+1, runtime, now); err != nil {
			return err
		}
		_, err = tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: s.ProjectID, TaskID: &s.TaskID, SessionID: &s.ID, Actor: actor, Action: "session.running", Detail: "shell process group registered", CreatedAt: now})
		return err
	})
}
func (uc *StartSession) fail(ctx context.Context, id domain.ID, actor, detail string) error {
	s, err := uc.store.GetSession(ctx, id)
	if err != nil || domain.IsSessionTerminal(s.Status) {
		return err
	}
	return uc.transition(ctx, id, domain.SessionStatusFailed, actor, "session.failed", detail)
}

// ReadLogs reads durable redacted entries after an optional monotonic offset.
type ReadLogs struct{ logs ports.LogStore }

func NewReadLogs(logs ports.LogStore) *ReadLogs { return &ReadLogs{logs} }
func (uc *ReadLogs) Execute(ctx context.Context, id domain.ID, after int64) ([]domain.LogEntry, error) {
	return uc.logs.Read(ctx, id, after)
}

// ReconcileSessions is run at bootstrap. It verifies the runner's persisted
// process identity, not merely a reusable PID. Every active session produces a
// durable reconciliation outcome so restart behavior is auditable.
type ReconcileSessions struct {
	store   ports.Store
	ids     ports.IDGenerator
	clock   ports.Clock
	runners ports.RunnerResolver
}

func NewReconcileSessions(store ports.Store, ids ports.IDGenerator, clock ports.Clock, runners ports.RunnerResolver) *ReconcileSessions {
	return &ReconcileSessions{store, ids, clock, runners}
}
func (uc *ReconcileSessions) Execute(ctx context.Context) error {
	active, err := uc.store.ListActiveSessions(ctx)
	if err != nil {
		return err
	}
	for _, s := range active {
		now := uc.clock.Now()
		raw, e := uc.ids.New()
		if e != nil {
			return e
		}
		e = uc.store.Atomic(ctx, func(tx ports.Tx) error {
			cur, e := tx.GetSession(ctx, s.ID)
			if e != nil {
				return e
			}
			if domain.IsSessionTerminal(cur.Status) {
				return nil
			}
			sessionRunner, rErr := uc.runners.RunnerFor(cur.RunnerType)
			if rErr != nil {
				// The session names a runner this node no longer provides;
				// fail it closed with an auditable reason below via live=false.
				sessionRunner = nil
			}
			live := cur.Status == domain.SessionStatusRunning && cur.Runtime != nil && sessionRunner != nil && sessionRunner.IsRunning(*cur.Runtime)
			if live {
				_, e = tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: cur.ProjectID, TaskID: &cur.TaskID, SessionID: &cur.ID, Actor: "system", Action: "session.reconciled", Detail: "verified live local runner process identity; session remains running", CreatedAt: now})
				return e
			}
			if cur.Status == domain.SessionStatusRunning && cur.Runtime != nil {
				if completed, ok := sessionRunner.(ports.RunnerCompletion); ok {
					if result, done := completed.Completed(*cur.Runtime); done {
						final := domain.SessionStatusSucceeded
						if result.TimedOut {
							final = domain.SessionStatusTimedOut
						} else if result.Canceled {
							final = domain.SessionStatusCanceled
						} else if result.ExitCode != 0 {
							final = domain.SessionStatusFailed
						}
						if e = domain.TransitionSession(&cur, final); e != nil {
							return e
						}
						if e = tx.UpdateSessionStatus(ctx, cur.ID, cur.Version, final, now); e != nil {
							return e
						}
						_, e = tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: cur.ProjectID, TaskID: &cur.TaskID, SessionID: &cur.ID, Actor: "system", Action: "session.reconciled", Detail: fmt.Sprintf("recorded retained runner completion with exit code %d", result.ExitCode), CreatedAt: now})
						return e
					}
				}
			}
			if cur.Status == domain.SessionStatusQueued {
				if e = domain.TransitionSession(&cur, domain.SessionStatusStarting); e != nil {
					return e
				}
			}
			if cur.Status == domain.SessionStatusStarting || cur.Status == domain.SessionStatusRunning {
				if e = domain.TransitionSession(&cur, domain.SessionStatusFailed); e != nil {
					return e
				}
			} else {
				return nil
			}
			if e = tx.UpdateSessionStatus(ctx, cur.ID, cur.Version, domain.SessionStatusFailed, now); e != nil {
				return e
			}
			_, e = tx.AppendAudit(ctx, domain.AuditEvent{ID: domain.ID("audit_" + string(raw)), ProjectID: cur.ProjectID, TaskID: &cur.TaskID, SessionID: &cur.ID, Actor: "system", Action: "session.reconciled", Detail: "active session had no matching local runner process identity after restart", CreatedAt: now})
			return e
		})
		if e != nil {
			return e
		}
	}
	return nil
}
