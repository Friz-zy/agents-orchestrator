package application_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/logstore"
	"github.com/rzv/agents-orchestrator/internal/adapters/pathcanon"
	"github.com/rzv/agents-orchestrator/internal/adapters/shell"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/adapters/vault"
	"github.com/rzv/agents-orchestrator/internal/adapters/worktree"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type fakeRunLog struct {
	stream string
	data   []byte
}

// fakeRunner makes lifecycle tests deterministic without spawning a process.
type fakeRunner struct {
	typ      domain.RunnerType
	result   ports.RunResult
	err      error
	runtime  domain.SessionRuntime
	logs     []fakeRunLog
	running  map[string]bool
	request  ports.RunRequest
	canceled []domain.SessionRuntime
	block    <-chan struct{}
}

func (r *fakeRunner) Type() domain.RunnerType {
	if r.typ == "" {
		return domain.RunnerTypeShell
	}
	return r.typ
}
func (r *fakeRunner) Run(_ context.Context, req ports.RunRequest) (ports.RunResult, error) {
	r.request = req
	if req.OnStarted != nil {
		if err := req.OnStarted(r.runtime); err != nil {
			return ports.RunResult{}, err
		}
	}
	if r.block != nil {
		<-r.block
	}
	for _, entry := range r.logs {
		if req.OnLog != nil {
			if err := req.OnLog(entry.stream, entry.data); err != nil {
				return ports.RunResult{}, err
			}
		}
	}
	return r.result, r.err
}
func (r *fakeRunner) Cancel(_ context.Context, runtime domain.SessionRuntime) error {
	r.canceled = append(r.canceled, runtime)
	return nil
}
func (r *fakeRunner) IsRunning(runtime domain.SessionRuntime) bool {
	return r.running != nil && r.running[runtime.ProcessIdentity]
}

type fakeWorktree struct {
	path        string
	err         error
	request     ports.WorktreeRequest
	provisioned int
	cleanedUp   int
	validated   []string
	validateErr error
}

func (w *fakeWorktree) ValidateDir(_ context.Context, path string) error {
	w.validated = append(w.validated, path)
	if w.validateErr != nil {
		return w.validateErr
	}
	return nil
}

func (w *fakeWorktree) Provision(_ context.Context, req ports.WorktreeRequest) (string, error) {
	w.request = req
	w.provisioned++
	return w.path, w.err
}
func (w *fakeWorktree) Cleanup(context.Context, string) error {
	w.cleanedUp++
	return nil
}

type fakeVault struct {
	values   map[string][]byte
	resolves int
}

func (v *fakeVault) Put(context.Context, domain.SecretRef, []byte) error { return nil }

// List backs the administrative surface; fakes expose no references.
func (v *fakeVault) List(context.Context) ([]domain.SecretRef, error) { return nil, nil }
func (v *fakeVault) ValidateNoSecretMaterial(_ context.Context, refs []domain.SecretRef, fields []string) error {
	for _, ref := range refs {
		value, ok := v.values[ref.Scope+"/"+ref.ID]
		if !ok {
			return fmt.Errorf("secret not found")
		}
		for _, field := range fields {
			if domain.ContainsKnownSecret(field, [][]byte{value}) {
				return fmt.Errorf("known secret material")
			}
		}
	}
	return nil
}
func (v *fakeVault) Resolve(_ context.Context, ref domain.SecretRef) ([]byte, error) {
	v.resolves++
	value, ok := v.values[ref.Scope+"/"+ref.ID]
	if !ok {
		return nil, fmt.Errorf("secret not found")
	}
	return append([]byte(nil), value...), nil
}

type fakeLogs struct{ entries []domain.LogEntry }

func (l *fakeLogs) Append(_ context.Context, id domain.ID, stream string, data []byte) error {
	if len(data) != 0 {
		l.entries = append(l.entries, domain.LogEntry{SessionID: id, Offset: int64(len(l.entries)), Stream: stream, Data: string(data)})
	}
	return nil
}
func (l *fakeLogs) Read(_ context.Context, _ domain.ID, _ int64) ([]domain.LogEntry, error) {
	return append([]domain.LogEntry(nil), l.entries...), nil
}

func newFakeStart(t *testing.T, secret []byte, taskID domain.ID) (*application.StartSession, ports.Store, *fakeRunner, *fakeWorktree, *fakeLogs, domain.ID, domain.SecretRef) {
	return newFakeStartWithOptions(t, secret, taskID, application.StartSessionOptions{})
}

func newFakeStartWithOptions(t *testing.T, secret []byte, taskID domain.ID, options application.StartSessionOptions) (*application.StartSession, ports.Store, *fakeRunner, *fakeWorktree, *fakeLogs, domain.ID, domain.SecretRef) {
	t.Helper()
	h := newHarness(t)
	project, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:     "project",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if taskID == "" {
		taskID = "task"
	}
	now := h.clock.Now()
	if err := h.store.Atomic(context.Background(), func(tx ports.Tx) error {
		return tx.CreateTask(context.Background(), domain.Task{ID: taskID, ProjectID: project.Project.ID, Title: "task", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1})
	}); err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{ID: "token", Scope: "project:" + string(project.Project.ID)}
	runner := &fakeRunner{runtime: domain.SessionRuntime{PID: 42, ProcessGroup: 42, ProcessIdentity: "fake-process", WorktreePath: "/owned/worktree"}}
	worktrees := &fakeWorktree{path: "/owned/worktree"}
	logs := &fakeLogs{}
	vault := &fakeVault{values: map[string][]byte{ref.Scope + "/" + ref.ID: append([]byte(nil), secret...)}}
	return application.NewStartSession(h.store, h.ids, h.clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner}), worktrees, vault, logs, time.Second, options), h.store, runner, worktrees, logs, taskID, ref
}

func TestStartSessionFakeRunnerRecordsTimeout(t *testing.T) {
	secret := []byte("test-secret")
	start, store, runner, _, _, taskID, ref := newFakeStart(t, secret, "")
	runner.result = ports.RunResult{ExitCode: -1, TimedOut: true}
	result, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.Status != domain.SessionStatusTimedOut || runner.request.Timeout != time.Second {
		t.Fatalf("status=%s timeout=%s", result.Session.Status, runner.request.Timeout)
	}
	persisted, err := store.GetSession(context.Background(), result.Session.ID)
	if err != nil || persisted.Status != domain.SessionStatusTimedOut {
		t.Fatalf("persisted timeout status=%s err=%v", persisted.Status, err)
	}
}

func TestApprovalGateNeverSpawnsBeforeApproved(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	project, err := h.reg.Execute(ctx, application.RegisterProjectInput{Name: "project", Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task"})
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{runtime: domain.SessionRuntime{ProcessIdentity: "runner"}}
	start := application.NewStartSession(h.store, h.ids, h.clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner}), &fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}}, &fakeLogs{}, time.Second, application.StartSessionOptions{ApprovalRequired: true})
	created, err := start.Execute(ctx, application.StartSessionInput{TaskID: task.ID, Actor: "local", Argv: []string{"fake"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Session.Status != domain.SessionStatusWaitingApproval || len(runner.request.Argv) != 0 {
		t.Fatalf("protected session spawned or wrong state: %#v request=%#v", created.Session, runner.request)
	}
	pending, err := h.store.GetPendingApprovalForSession(ctx, created.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	decide := application.NewDecideApproval(h.store, h.ids, h.clock, application.LocalApprovalAuthorizer{})
	if _, err := decide.Execute(ctx, application.DecideApprovalInput{ApprovalID: pending.ID, Decision: domain.ApprovalStatusRejected, Actor: "local"}); err != nil {
		t.Fatal(err)
	}
	waiting, err := start.StartExisting(ctx, created.Session.ID, "local")
	if err != nil || waiting.Session.Status != domain.SessionStatusWaitingApproval {
		t.Fatalf("rejected approval start result=%+v err=%v", waiting, err)
	}
	if len(runner.request.Argv) != 0 {
		t.Fatal("rejected approval spawned runner")
	}
}

func TestApprovalGateDefersSecretResolutionUntilApprovedLaunch(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	project, err := h.reg.Execute(ctx, application.RegisterProjectInput{Name: "project", Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task"})
	if err != nil {
		t.Fatal(err)
	}
	secretRef := domain.SecretRef{ID: "token", Scope: "project:" + string(project.Project.ID)}
	vault := &fakeVault{values: map[string][]byte{secretRef.Scope + "/" + secretRef.ID: []byte("secret")}}
	runner := &fakeRunner{runtime: domain.SessionRuntime{ProcessIdentity: "runner"}}
	start := application.NewStartSession(h.store, h.ids, h.clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner}), &fakeWorktree{path: t.TempDir()}, vault, &fakeLogs{}, time.Second, application.StartSessionOptions{ApprovalRequired: true})
	created, err := start.Execute(ctx, application.StartSessionInput{TaskID: task.ID, Actor: "local", Argv: []string{"fake"}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: secretRef}}})
	if err != nil || created.Session.Status != domain.SessionStatusWaitingApproval || vault.resolves != 0 {
		t.Fatalf("gated create=%+v resolves=%d err=%v", created, vault.resolves, err)
	}
	if _, err := start.StartExisting(ctx, created.Session.ID, "local"); err != nil || vault.resolves != 0 {
		t.Fatalf("pending start resolved a secret: resolves=%d err=%v", vault.resolves, err)
	}
	pending, err := h.store.GetPendingApprovalForSession(ctx, created.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.NewDecideApproval(h.store, h.ids, h.clock, application.LocalApprovalAuthorizer{}).Execute(ctx, application.DecideApprovalInput{ApprovalID: pending.ID, Decision: domain.ApprovalStatusApproved, Actor: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := start.StartExisting(ctx, created.Session.ID, "local"); err != nil || vault.resolves != 1 {
		t.Fatalf("approved launch resolves=%d err=%v", vault.resolves, err)
	}
}

func TestApprovalGateRejectsKnownSecretVariantsBeforeSnapshotPersistence(t *testing.T) {
	secret := []byte("gated-secret")
	for _, field := range []string{"actor", "argv", "base-ref", "branch", "artifact", "secret-name"} {
		t.Run(field, func(t *testing.T) {
			start, store, runner, _, _, taskID, ref := newFakeStartWithOptions(t, secret, "", application.StartSessionOptions{ApprovalRequired: true})
			for _, variant := range domain.SecretVariants([][]byte{secret}) {
				in := application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, BaseRef: "HEAD", Branch: "agents/test", Artifacts: []string{"out.txt"}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}}
				switch field {
				case "actor":
					in.Actor = string(variant)
				case "argv":
					in.Argv = []string{"fake", string(variant)}
				case "base-ref":
					in.BaseRef = string(variant)
				case "branch":
					in.Branch = string(variant)
				case "artifact":
					in.Artifacts = []string{string(variant)}
				case "secret-name":
					in.Secrets[0].Name = string(variant)
				}
				_, err := start.Execute(context.Background(), in)
				if err == nil || strings.Contains(err.Error(), string(variant)) || strings.Contains(err.Error(), string(secret)) {
					t.Fatalf("field=%s returned unsafe error=%v", field, err)
				}
				var snapshots, approvals int
				if err := store.(*sqlite.Store).DB().QueryRow(`SELECT COUNT(*) FROM snapshots`).Scan(&snapshots); err != nil || snapshots != 0 {
					t.Fatalf("field=%s snapshots=%d err=%v", field, snapshots, err)
				}
				if err := store.(*sqlite.Store).DB().QueryRow(`SELECT COUNT(*) FROM approvals`).Scan(&approvals); err != nil || approvals != 0 {
					t.Fatalf("field=%s approvals=%d err=%v", field, approvals, err)
				}
				if len(runner.request.Argv) != 0 {
					t.Fatalf("field=%s spawned runner", field)
				}
			}
		})
	}
}

func TestApprovalGatedRetryRequiresFreshApprovalBeforeLaunch(t *testing.T) {
	ctx := context.Background()
	start, store, runner, _, _, taskID, _ := newFakeStartWithOptions(t, nil, "", application.StartSessionOptions{ApprovalRequired: true})
	ids := &counterGen{n: 1000}
	clock := &fakeClock{t: time.Now().UTC()}
	first, err := start.Execute(ctx, application.StartSessionInput{TaskID: taskID, Actor: "local", Argv: []string{"fake"}})
	if err != nil || first.Session.Status != domain.SessionStatusWaitingApproval {
		t.Fatalf("gated start=%+v err=%v", first, err)
	}
	if _, err := application.NewCancelSessionWithRunner(store, ids, clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner})).Execute(ctx, application.CancelSessionInput{SessionID: first.Session.ID, Actor: "local"}); err != nil {
		t.Fatal(err)
	}
	retry, err := application.NewRetrySession(store, ids, clock).Execute(ctx, application.RetrySessionInput{PredecessorID: first.Session.ID, Actor: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if retry.Status != domain.SessionStatusWaitingApproval {
		t.Fatalf("gated retry status=%s, want waiting approval", retry.Status)
	}
	pending, err := store.GetPendingApprovalForSession(ctx, retry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pending.SessionID == nil || *pending.SessionID != retry.ID {
		t.Fatalf("retry approval is not bound to retry: %#v", pending)
	}
	waiting, err := start.StartExisting(ctx, retry.ID, "local")
	if err != nil || waiting.Session.Status != domain.SessionStatusWaitingApproval {
		t.Fatalf("pending retry start result=%+v err=%v", waiting, err)
	}
	if len(runner.request.Argv) != 0 {
		t.Fatal("pending retry approval spawned runner")
	}
	decide := application.NewDecideApproval(store, ids, clock, application.LocalApprovalAuthorizer{})
	if _, err := decide.Execute(ctx, application.DecideApprovalInput{ApprovalID: pending.ID, Decision: domain.ApprovalStatusApproved, Actor: "local"}); err != nil {
		t.Fatal(err)
	}
	launched, err := start.StartExisting(ctx, retry.ID, "local")
	if err != nil || launched.Session.Status != domain.SessionStatusSucceeded || len(runner.request.Argv) == 0 {
		t.Fatalf("approved retry result=%+v err=%v request=%#v", launched, err, runner.request)
	}
}

func TestTmuxStartIsImmediatelyDiscoverableAndCompletesLifecycle(t *testing.T) {
	start, store, runner, _, _, taskID, _ := newFakeStart(t, nil, "")
	runner.typ = domain.RunnerTypeTmux
	runner.runtime = domain.SessionRuntime{RunnerSession: "agents_test", ProcessIdentity: "tmux:agents_test", WorktreePath: "/owned/worktree"}
	done := make(chan struct{})
	runner.block = done
	result, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "local", Argv: []string{"fake"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.RunnerType != domain.RunnerTypeTmux || result.Session.Status != domain.SessionStatusRunning {
		t.Fatalf("tmux launch was not immediately discoverable: %+v", result.Session)
	}
	persisted, err := application.NewGetSession(store).Execute(context.Background(), result.Session.ID)
	if err != nil || persisted.Status != domain.SessionStatusRunning || persisted.Runtime == nil || persisted.Runtime.RunnerSession != "agents_test" {
		t.Fatalf("tmux status/get flow is not attachable: session=%+v err=%v", persisted, err)
	}
	close(done)
	deadline := time.Now().Add(time.Second)
	for {
		persisted, err := store.GetSession(context.Background(), result.Session.ID)
		if err == nil && persisted.Runtime != nil && persisted.Runtime.RunnerSession == "agents_test" && persisted.Status == domain.SessionStatusSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tmux lifecycle did not complete: session=%+v err=%v", persisted, err)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRunnerContextCancellationRecordsCanceled(t *testing.T) {
	start, store, runner, _, _, taskID, _ := newFakeStart(t, nil, "")
	runner.result = ports.RunResult{Canceled: true}
	result, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}})
	if err != nil || result.Session.Status != domain.SessionStatusCanceled {
		t.Fatalf("context cancellation result=%+v err=%v", result, err)
	}
	events, err := store.ReadAudit(context.Background(), result.Session.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[len(events)-1].Action != "session.canceled" || events[len(events)-1].Detail != "runner context canceled" {
		t.Fatalf("cancellation was not recorded: %#v", events)
	}
}

func TestStartSessionRejectsArtifactTraversalBeforeSpawn(t *testing.T) {
	start, _, runner, _, _, taskID, _ := newFakeStart(t, nil, "")
	_, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Argv: []string{"fake"}, Artifacts: []string{"../escape"}})
	if err == nil || len(runner.request.Argv) != 0 {
		t.Fatalf("artifact traversal was accepted or spawned runner: err=%v request=%#v", err, runner.request)
	}
}

func TestCancelSessionFakeRunnerSignalsRecordedProcessGroup(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	now := h.clock.Now()
	if err := h.store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: "project", Name: "project", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateTask(ctx, domain.Task{ID: "task", ProjectID: "project", Title: "task", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, domain.Session{ID: "session", TaskID: "task", ProjectID: "project", RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusRunning, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		return tx.SetSessionRuntime(ctx, "session", 1, domain.SessionRuntime{PID: 77, ProcessGroup: 700, ProcessIdentity: "live"}, now)
	}); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	if _, err := application.NewCancelSessionWithRunner(h.store, h.ids, h.clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner})).Execute(ctx, application.CancelSessionInput{SessionID: "session", Actor: "operator"}); err != nil {
		t.Fatal(err)
	}
	if len(runner.canceled) != 1 || runner.canceled[0].ProcessGroup != 700 {
		t.Fatalf("cancelled runtimes=%#v", runner.canceled)
	}
}

func TestStartSessionRejectsSecretVariantsInPersistedFields(t *testing.T) {
	secret := []byte("test-secret")
	for _, field := range []string{"actor", "argv", "base-ref", "branch", "secret-name"} {
		t.Run(field, func(t *testing.T) {
			start, store, _, _, _, taskID, ref := newFakeStart(t, secret, "")
			for _, variant := range domain.SecretVariants([][]byte{secret}) {
				in := application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, BaseRef: "HEAD", Branch: "agents/test", Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}}
				switch field {
				case "actor":
					in.Actor = string(variant)
				case "argv":
					in.Argv = []string{"fake", string(variant)}
				case "base-ref":
					in.BaseRef = string(variant)
				case "branch":
					in.Branch = string(variant)
				case "secret-name":
					in.Secrets[0].Name = string(variant)
				}
				_, err := start.Execute(context.Background(), in)
				if err == nil || strings.Contains(err.Error(), string(variant)) || strings.Contains(err.Error(), string(secret)) {
					t.Fatalf("field=%s returned unsafe error=%v", field, err)
				}
				var snapshots int
				if err := store.(*sqlite.Store).DB().QueryRow(`SELECT COUNT(*) FROM snapshots`).Scan(&snapshots); err != nil || snapshots != 0 {
					t.Fatalf("field=%s snapshots=%d err=%v", field, snapshots, err)
				}
			}
		})
	}
}

func TestStartSessionRejectsSecretTaskIDBeforeSnapshotPersistence(t *testing.T) {
	secret := []byte("test-secret")
	start, store, _, _, _, taskID, ref := newFakeStart(t, secret, domain.ID(secret))
	_, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
	if err == nil || strings.Contains(err.Error(), string(secret)) {
		t.Fatalf("unsafe task id error: %v", err)
	}
	var snapshots int
	if err := store.(*sqlite.Store).DB().QueryRow(`SELECT COUNT(*) FROM snapshots`).Scan(&snapshots); err != nil || snapshots != 0 {
		t.Fatalf("task id created snapshots=%d err=%v", snapshots, err)
	}
}

func TestStartSessionRejectsANSIObfuscatedSecretBeforeSnapshotPersistence(t *testing.T) {
	secret := []byte("test-secret")
	start, store, _, _, _, taskID, ref := newFakeStart(t, secret, "")
	_, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, Branch: "agents/te\x1b[31mst-secret", Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
	if err == nil || strings.Contains(err.Error(), string(secret)) {
		t.Fatalf("unsafe ANSI-obfuscated secret error: %v", err)
	}
	var snapshots int
	if err := store.(*sqlite.Store).DB().QueryRow(`SELECT COUNT(*) FROM snapshots`).Scan(&snapshots); err != nil || snapshots != 0 {
		t.Fatalf("ANSI-obfuscated branch created snapshots=%d err=%v", snapshots, err)
	}
}

func TestStartSessionRedactsWrappedWorktreeError(t *testing.T) {
	secret := []byte("test-secret")
	start, _, _, worktrees, _, taskID, ref := newFakeStart(t, secret, "")
	worktrees.err = fmt.Errorf("git rejected %s", secret)
	_, err := start.Execute(context.Background(), application.StartSessionInput{TaskID: taskID, Actor: "operator", Argv: []string{"fake"}, BaseRef: "HEAD", Branch: "agents/test", Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
	if err == nil || strings.Contains(err.Error(), string(secret)) || strings.Contains(err.Error(), "git rejected") {
		t.Fatalf("unsafe wrapped worktree error: %v", err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestRestartReconciliationFailsDeadRunnerWithAudit(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	if err := store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: "project", Name: "project", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateTask(ctx, domain.Task{ID: "task", ProjectID: "project", Title: "task", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, domain.Session{ID: "session", TaskID: "task", ProjectID: "project", RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusRunning, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		return tx.SetSessionRuntime(ctx, "session", 1, domain.SessionRuntime{PID: 999999, ProcessGroup: 999999, WorktreePath: "/owned"}, now)
	}); err != nil {
		t.Fatal(err)
	}
	ids := &counterGen{}
	cancelFake := &fakeRunner{}
	reconcile := application.NewReconcileSessions(store, ids, &fakeClock{t: now}, application.MustStaticRunnerResolver(cancelFake.Type(), map[domain.RunnerType]ports.Runner{cancelFake.Type(): cancelFake}))
	if err := reconcile.Execute(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := store.GetSession(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != domain.SessionStatusFailed {
		t.Fatalf("reconciled status=%s, want failed", s.Status)
	}
	events, err := store.ReadAudit(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Action != "session.reconciled" {
		t.Fatalf("reconciliation audit=%#v", events)
	}
}

func TestRestartReconciliationAuditsLiveDeadAndReusedPID(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	if err := store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateProject(ctx, domain.Project{ID: "project", Name: "project", CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		if err := tx.CreateTask(ctx, domain.Task{ID: "task", ProjectID: "project", Title: "task", Status: domain.TaskStatusTriage, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
			return err
		}
		for _, runtime := range []domain.SessionRuntime{{PID: 42, ProcessGroup: 42, ProcessIdentity: "live"}, {PID: 43, ProcessGroup: 43, ProcessIdentity: "dead"}, {PID: 42, ProcessGroup: 42, ProcessIdentity: "reused"}} {
			id := domain.ID("session-" + runtime.ProcessIdentity)
			if err := tx.CreateSession(ctx, domain.Session{ID: id, TaskID: "task", ProjectID: "project", RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusRunning, CreatedAt: now, UpdatedAt: now, Version: 1}); err != nil {
				return err
			}
			if err := tx.SetSessionRuntime(ctx, id, 1, runtime, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{running: map[string]bool{"live": true}}
	if err := application.NewReconcileSessions(store, &counterGen{}, &fakeClock{t: now}, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner})).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	live, _ := store.GetSession(ctx, "session-live")
	dead, _ := store.GetSession(ctx, "session-dead")
	reused, _ := store.GetSession(ctx, "session-reused")
	if live.Status != domain.SessionStatusRunning || dead.Status != domain.SessionStatusFailed || reused.Status != domain.SessionStatusFailed {
		t.Fatalf("reconciliation statuses live=%s dead=%s reused=%s", live.Status, dead.Status, reused.Status)
	}
	events, err := store.ReadAudit(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("each active session must be audited, got %#v", events)
	}
}

func TestIntegrationCancelSessionStopsRunningProcessGroup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init")
	runGit(t, repo, "config", "user.email", "test@example.invalid")
	runGit(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "README")
	runGit(t, repo, "commit", "-m", "initial")
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	keyPath := filepath.Join(root, "key")
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ids := &counterGen{}
	clock := &fakeClock{t: time.Now().UTC()}
	runner := shell.New()
	project, err := application.NewRegisterProject(store, ids, clock, pathcanon.New()).Execute(ctx, application.RegisterProjectInput{Name: "p", Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: repo}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := application.NewCreateTask(store, ids, clock).Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	start := application.NewStartSession(store, ids, clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner}), worktree.New(root), v, logstore.New(root), time.Minute)
	done := make(chan error, 1)
	go func() {
		_, err := start.Execute(ctx, application.StartSessionInput{TaskID: task.ID, Argv: []string{"/bin/sh", "-c", "sleep 30 & wait"}})
		done <- err
	}()
	var active domain.Session
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sessions, err := store.ListActiveSessions(ctx)
		if err == nil && len(sessions) == 1 && sessions[0].Status == domain.SessionStatusRunning {
			active = sessions[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if active.ID == "" {
		t.Fatal("session never reached running")
	}
	canceled, err := application.NewCancelSessionWithRunner(store, ids, clock, application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner})).Execute(ctx, application.CancelSessionInput{SessionID: active.ID, Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if canceled.Status != domain.SessionStatusCanceled {
		t.Fatalf("cancel status=%s", canceled.Status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("runner did not stop after cancellation")
	}
}
func TestIntegrationStartSessionRedactsDurableLogsAndDatabase(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init")
	runGit(t, repo, "config", "user.email", "test@example.invalid")
	runGit(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "README")
	runGit(t, repo, "commit", "-m", "initial")
	keyPath := filepath.Join(root, "key")
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ids := &counterGen{}
	clock := &fakeClock{t: time.Now().UTC()}
	reg := application.NewRegisterProject(store, ids, clock, pathcanon.New())
	project, err := reg.Execute(ctx, application.RegisterProjectInput{Name: "p", CreatedBy: "test", Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: repo}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := application.NewCreateTask(store, ids, clock).Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task", CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("do-not-persist-secret")
	ref := domain.SecretRef{ID: "token", Scope: "project:" + string(project.Project.ID)}
	if err := v.Put(ctx, ref, secret); err != nil {
		t.Fatal(err)
	}
	logs := logstore.New(root)
	start := application.NewStartSession(store, ids, clock, application.MustStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{domain.RunnerTypeShell: shell.New()}), worktree.New(root), v, logs, time.Minute)
	result, err := start.Execute(ctx, application.StartSessionInput{TaskID: task.ID, Actor: "test", Argv: []string{"/bin/sh", "-c", "printf '%s\\n' \"$TOKEN\"; printf '%s\\n' \"$TOKEN\" >&2"}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.Status != domain.SessionStatusSucceeded {
		t.Fatalf("status=%s", result.Session.Status)
	}
	// Retry must launch a distinct successor from the immutable predecessor
	// snapshot rather than accepting a replacement argv from the caller.
	retry, err := application.NewRetrySession(store, ids, clock).Execute(ctx, application.RetrySessionInput{PredecessorID: result.Session.ID, Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	successor, err := start.StartExisting(ctx, retry.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if successor.Session.Status != domain.SessionStatusSucceeded || successor.Session.PredecessorID == nil || *successor.Session.PredecessorID != result.Session.ID || strings.Join(successor.Snapshot.Command, "\x00") != strings.Join(result.Snapshot.Command, "\x00") {
		t.Fatalf("retry successor did not execute immutable contract: predecessor=%v successor=%+v", successor.Session.PredecessorID, successor)
	}
	entries, err := application.NewReadLogs(logs).Execute(ctx, result.Session.ID, -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected stdout/stderr entries, got %#v", entries)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Data, string(secret)) {
			t.Fatalf("secret in log: %#v", entry)
		}
	}
	db, err := os.ReadFile(filepath.Join(root, "db.sqlite"))
	if err == nil && strings.Contains(string(db), string(secret)) {
		t.Fatal("plaintext secret found in database")
	}
	rawLog, err := os.ReadFile(filepath.Join(root, "logs", string(result.Session.ID)+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawLog), string(secret)) {
		t.Fatal("plaintext secret found in durable log")
	}
}

func TestStartSessionRejectsKnownSecretLiteralBeforePersistence(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init")
	runGit(t, repo, "config", "user.email", "test@example.invalid")
	runGit(t, repo, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "README")
	runGit(t, repo, "commit", "-m", "initial")
	keyPath := filepath.Join(root, "key")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("01", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ids := &counterGen{}
	clock := &fakeClock{t: time.Now().UTC()}
	project, err := application.NewRegisterProject(store, ids, clock, pathcanon.New()).Execute(ctx, application.RegisterProjectInput{Name: "p", Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: repo}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := application.NewCreateTask(store, ids, clock).Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	secret := "literal-secret-must-not-persist"
	ref := domain.SecretRef{ID: "token", Scope: "project:" + string(project.Project.ID)}
	if err := v.Put(ctx, ref, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	start := application.NewStartSession(store, ids, clock, application.MustStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{domain.RunnerTypeShell: shell.New()}), worktree.New(root), v, logstore.New(root), time.Minute)
	for _, literal := range domain.SecretVariants([][]byte{[]byte(secret)}) {
		_, err = start.Execute(ctx, application.StartSessionInput{TaskID: task.ID, Argv: []string{"/bin/echo", string(literal)}, Secrets: []application.SecretBinding{{Name: "TOKEN", Ref: ref}}})
		if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), string(literal)) {
			t.Fatalf("literal argv result=%v", err)
		}
	}
	db, err := os.ReadFile(filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(db), secret) {
		t.Fatal("known secret persisted in database/snapshot")
	}
	var snapshots int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM snapshots`).Scan(&snapshots); err != nil || snapshots != 0 {
		t.Fatalf("secret argv created snapshots=%d err=%v", snapshots, err)
	}
	events, err := store.ReadAudit(ctx, project.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(event.Detail, secret) {
			t.Fatal("known secret persisted in audit/error detail")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "logs")); !os.IsNotExist(err) {
		t.Fatalf("secret argv created durable logs: %v", err)
	}
}
