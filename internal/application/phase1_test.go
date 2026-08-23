package application_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/pathcanon"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// --- fakes ---

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time { return f.t }

// counterGen is a concurrency-safe, deterministic id generator.
type counterGen struct {
	mu sync.Mutex
	n  int64
}

func (g *counterGen) New() (domain.ID, error) {
	v := atomic.AddInt64(&g.n, 1)
	return domain.ID(fmt.Sprintf("id%d", v)), nil
}

// harness wires a real SQLite store with deterministic fakes.
type harness struct {
	store   ports.Store
	clock   *fakeClock
	ids     *counterGen
	canon   ports.PathCanonicalizer
	reg     *application.RegisterProject
	createT *application.CreateTask
	transT  *application.TransitionTask
	getT    *application.GetTask
	createS *application.CreateSession
	cancelS *application.CancelSession
	retryS  *application.RetrySession
	getS    *application.GetSession
	readA   *application.ReadAudit
	verifyA *application.VerifyAudit
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	s, err := sqlite.Open(context.Background(), filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	clk := &fakeClock{t: time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)}
	ids := &counterGen{}
	canon := pathcanon.New()
	return &harness{
		store: s, clock: clk, ids: ids, canon: canon,
		reg:     application.NewRegisterProject(s, ids, clk, canon),
		createT: application.NewCreateTask(s, ids, clk),
		transT:  application.NewTransitionTask(s, ids, clk),
		getT:    application.NewGetTask(s),
		createS: application.NewCreateSession(s, ids, clk),
		cancelS: application.NewCancelSession(s, ids, clk),
		retryS:  application.NewRetrySession(s, ids, clk),
		getS:    application.NewGetSession(s),
		readA:   application.NewReadAudit(s),
		verifyA: application.NewVerifyAudit(s),
	}
}

// registerProject is a convenience that registers a local-dir project rooted at
// the test temp dir.
func (h *harness) registerProject(t *testing.T, name string) application.RegisterProjectResult {
	t.Helper()
	dir := t.TempDir() // a real absolute path
	res, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:      name,
		CreatedBy: "tester",
		Resource: application.ResourceInput{
			Type: domain.ResourceTypeLocalDir,
			Name: name + "-dir",
			URI:  dir,
		},
	})
	if err != nil {
		t.Fatalf("registerProject %q: %v", name, err)
	}
	return res
}

// --- tests ---

// TestFullFlowWithAudit proves every successful transition has a project-scoped
// audit event (plan 005 §5 Phase 1 exit criterion).
func TestFullFlowWithAudit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	proj := h.registerProject(t, "demo")

	task, err := h.createT.Execute(ctx, application.CreateTaskInput{
		ProjectID: proj.Project.ID, Title: "build", CreatedBy: "tester",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if task.Status != domain.TaskStatusTriage || task.Version != 1 {
		t.Fatalf("task initial = %s v%d, want triage v1", task.Status, task.Version)
	}

	// Valid transition triage -> ready.
	if _, err := h.transT.Execute(ctx, application.TransitionTaskInput{
		TaskID: task.ID, To: domain.TaskStatusReady, Actor: "tester",
	}); err != nil {
		t.Fatalf("transition triage->ready: %v", err)
	}
	// ready -> running -> review -> done
	for _, to := range []domain.TaskStatus{domain.TaskStatusRunning, domain.TaskStatusReview, domain.TaskStatusDone} {
		if _, err := h.transT.Execute(ctx, application.TransitionTaskInput{TaskID: task.ID, To: to, Actor: "tester"}); err != nil {
			t.Fatalf("transition to %s: %v", to, err)
		}
	}

	got, _ := h.getT.Execute(ctx, task.ID)
	if got.Status != domain.TaskStatusDone || got.Version != 5 {
		t.Fatalf("final task = %s v%d, want done v5", got.Status, got.Version)
	}

	// Every successful transition has an audit event scoped to the project.
	events, err := h.readA.Execute(ctx, application.ReadAuditInput{ProjectID: proj.Project.ID})
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	// Expected: project.registered, task.created, task.transitioned x4 = 6 events.
	if len(events) != 6 {
		t.Fatalf("expected 6 audit events, got %d: %+v", len(events), events)
	}
	for _, e := range events {
		if e.ProjectID != proj.Project.ID {
			t.Errorf("audit event %s not scoped to project: %s", e.Action, e.ProjectID)
		}
	}
	// Verify ledger integrity after the flow.
	if err := h.verifyA.Execute(ctx); err != nil {
		t.Fatalf("verify audit: %v", err)
	}
}

// TestInvalidTransitionRejected asserts all invalid task edges are rejected and
// leave state + audit untouched (plan 005 §5 Phase 1 exit criterion).
func TestInvalidTransitionRejected(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	proj := h.registerProject(t, "demo")
	task, _ := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: proj.Project.ID, Title: "x"})

	for _, bad := range []domain.TaskStatus{
		domain.TaskStatusDone,    // triage -> done invalid
		domain.TaskStatusRunning, // triage -> running invalid
		domain.TaskStatusReview,  // triage -> review invalid
	} {
		_, err := h.transT.Execute(ctx, application.TransitionTaskInput{TaskID: task.ID, To: bad})
		if err == nil {
			t.Errorf("expected invalid transition triage->%s to be rejected", bad)
		}
	}

	// State and version are unchanged.
	got, _ := h.getT.Execute(ctx, task.ID)
	if got.Status != domain.TaskStatusTriage || got.Version != 1 {
		t.Fatalf("task mutated by rejected transitions: %s v%d", got.Status, got.Version)
	}
	// Audit rollback: only project.registered + task.created exist (no transition event).
	events, _ := h.readA.Execute(ctx, application.ReadAuditInput{ProjectID: proj.Project.ID})
	if len(events) != 2 {
		t.Fatalf("expected 2 audit events after rejected transitions, got %d", len(events))
	}
}

// TestConcurrentTransitionConflict proves no lost update at the use-case level:
// several concurrent valid transitions from the same baseline produce exactly
// one successful advance; the rest observe a version conflict.
func TestConcurrentTransitionConflict(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	proj := h.registerProject(t, "demo")
	task, _ := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: proj.Project.ID, Title: "x"})

	const n = 8
	var ok, conflict int64
	var wg sync.WaitGroup
	wg.Add(n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, err := h.transT.Execute(ctx, application.TransitionTaskInput{
				TaskID: task.ID, To: domain.TaskStatusReady, Actor: "tester",
			})
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, ports.ErrVersionConflict):
				atomic.AddInt64(&conflict, 1)
			default:
				// A loser that re-read a later version may also hit an invalid
				// transition error once the task already left triage; count it
				// as a non-success.
				atomic.AddInt64(&conflict, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if ok != 1 {
		t.Fatalf("expected exactly 1 successful transition, got %d", ok)
	}
	if conflict != n-1 {
		t.Fatalf("expected %d non-successes, got %d", n-1, conflict)
	}
	got, _ := h.getT.Execute(ctx, task.ID)
	if got.Status != domain.TaskStatusReady || got.Version != 2 {
		t.Fatalf("final = %s v%d, want ready v2", got.Status, got.Version)
	}
}

// TestSessionLifecycleIntentCancelRetry exercises session intent (no spawn),
// cancel-before-launch, and retry-of-terminal-predecessor (ADR-007).
func TestSessionLifecycleIntentCancelRetry(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	proj := h.registerProject(t, "demo")
	task, _ := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: proj.Project.ID, Title: "x"})

	// Intent: create a queued session with a snapshot. No runner spawned.
	res, err := h.createS.Execute(ctx, application.CreateSessionInput{TaskID: task.ID, Actor: "tester"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if res.Session.Status != domain.SessionStatusQueued {
		t.Fatalf("session status = %s, want queued (intent, no spawn)", res.Session.Status)
	}
	if res.Snapshot.SessionID != res.Session.ID || res.Snapshot.RunnerType != domain.RunnerTypeShell {
		t.Fatalf("snapshot not bound to session: %+v", res.Snapshot)
	}
	if res.Snapshot.ResourceRef == "" {
		t.Fatalf("snapshot resource ref should be populated from the project resource")
	}
	if !filepath.IsAbs(res.Snapshot.ResourceRef) {
		t.Fatalf("snapshot resource ref must be canonical absolute, got %q", res.Snapshot.ResourceRef)
	}

	first := res.Session

	// Cancel before launch: queued -> canceled (plan 005 §3.4).
	canceled, err := h.cancelS.Execute(ctx, application.CancelSessionInput{SessionID: first.ID, Actor: "tester"})
	if err != nil {
		t.Fatalf("cancel session: %v", err)
	}
	if canceled.Status != domain.SessionStatusCanceled || canceled.Version != 2 {
		t.Fatalf("canceled = %s v%d, want canceled v2", canceled.Status, canceled.Version)
	}

	// Retry the canceled predecessor: a NEW session referencing it.
	retry, err := h.retryS.Execute(ctx, application.RetrySessionInput{PredecessorID: first.ID, Actor: "tester"})
	if err != nil {
		t.Fatalf("retry session: %v", err)
	}
	if retry.PredecessorID == nil || *retry.PredecessorID != first.ID {
		t.Fatalf("retry predecessor = %v, want %s", retry.PredecessorID, first.ID)
	}
	if retry.ID == first.ID {
		t.Fatal("retry must create a NEW session id, not overwrite the predecessor")
	}
	if retry.Status != domain.SessionStatusQueued {
		t.Fatalf("retry status = %s, want queued", retry.Status)
	}

	// Predecessor is unchanged by the retry (no logs/result/audit overwritten).
	pred, _ := h.getS.Execute(ctx, first.ID)
	if pred.Status != domain.SessionStatusCanceled {
		t.Fatalf("predecessor mutated by retry: %s", pred.Status)
	}

	// Retry of a non-terminal session must be rejected.
	queued, _ := h.createS.Execute(ctx, application.CreateSessionInput{TaskID: task.ID, Actor: "tester"})
	if _, err := h.retryS.Execute(ctx, application.RetrySessionInput{PredecessorID: queued.Session.ID}); err == nil {
		t.Fatal("expected retry of non-terminal (queued) session to fail, got nil")
	}
}

func TestRetryCopiesImmutableRunnableSnapshot(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	project := h.registerProject(t, "retry")
	task, err := h.createT.Execute(ctx, application.CreateTaskInput{ProjectID: project.Project.ID, Title: "task"})
	if err != nil {
		t.Fatal(err)
	}
	pred := domain.Session{ID: "predecessor", TaskID: task.ID, ProjectID: project.Project.ID, RunnerType: domain.RunnerTypeShell, Status: domain.SessionStatusFailed, CreatedAt: h.clock.Now(), UpdatedAt: h.clock.Now(), Version: 1}
	original := domain.ExecutionSnapshot{ID: "snapshot-original", SessionID: pred.ID, RunnerType: domain.RunnerTypeShell, ResourceRef: project.Resource.URI, SecretRefs: []domain.SecretRef{{ID: "key", Scope: "project:" + string(project.Project.ID)}}, Command: []string{"/bin/echo", "fixed-contract"}, Environment: []string{"TOKEN"}, BaseRef: "HEAD", Branch: "agents/fixed", Policy: "allow:local-shell-project-scoped-secrets", CreatedAt: h.clock.Now()}
	if err := h.store.Atomic(ctx, func(tx ports.Tx) error {
		if err := tx.CreateSession(ctx, pred); err != nil {
			return err
		}
		return tx.CreateSnapshot(ctx, original)
	}); err != nil {
		t.Fatal(err)
	}
	retry, err := h.retryS.Execute(ctx, application.RetrySessionInput{PredecessorID: pred.ID, Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	copy, err := h.store.GetSnapshot(ctx, retry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if copy.ID == original.ID || copy.SessionID != retry.ID || copy.CreatedAt != h.clock.Now() || copy.RunnerType != original.RunnerType || copy.ResourceRef != original.ResourceRef || copy.BaseRef != original.BaseRef || copy.Branch != original.Branch || copy.Policy != original.Policy || fmt.Sprint(copy.Command) != fmt.Sprint(original.Command) || fmt.Sprint(copy.Environment) != fmt.Sprint(original.Environment) || fmt.Sprint(copy.SecretRefs) != fmt.Sprint(original.SecretRefs) {
		t.Fatalf("retry snapshot did not preserve runnable contract: got=%+v want=%+v", copy, original)
	}
}

// TestCanonicalPathRejection verifies that a local resource URI is canonicalized
// to an absolute path at registration, that empty URIs are rejected, and that
// the domain invariant rejects non-absolute local URIs (canonical-path
// rejection, ADR-009).
func TestCanonicalPathRejection(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// A relative local path is resolved to canonical absolute at registration.
	rel := filepath.Join("some", "nested", "relative")
	res, err := h.reg.Execute(ctx, application.RegisterProjectInput{
		Name: "rel", CreatedBy: "tester",
		Resource: application.ResourceInput{Type: domain.ResourceTypeLocalDir, Name: "d", URI: rel},
	})
	if err != nil {
		t.Fatalf("register relative: %v", err)
	}
	if !filepath.IsAbs(res.Resource.URI) {
		t.Fatalf("relative local URI not canonicalized to absolute: %q", res.Resource.URI)
	}
	if filepath.Clean(res.Resource.URI) != res.Resource.URI {
		t.Fatalf("resource URI not cleaned: %q", res.Resource.URI)
	}

	// Empty URI is rejected.
	if _, err := h.reg.Execute(ctx, application.RegisterProjectInput{
		Name: "empty", CreatedBy: "tester",
		Resource: application.ResourceInput{Type: domain.ResourceTypeLocalDir, Name: "d", URI: ""},
	}); err == nil {
		t.Fatal("expected empty resource URI to be rejected")
	}

	// A git remote URI is stored as-is.
	gitRes, err := h.reg.Execute(ctx, application.RegisterProjectInput{
		Name: "git", CreatedBy: "tester",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "d", URI: "https://example.com/x/y"},
	})
	if err != nil {
		t.Fatalf("register git: %v", err)
	}
	if gitRes.Resource.URI != "https://example.com/x/y" {
		t.Fatalf("git URI altered: %q", gitRes.Resource.URI)
	}

	// Domain invariant: a non-absolute local URI is rejected directly.
	if err := domain.ValidateResource(domain.Resource{
		ID: "r", ProjectID: "p", Type: domain.ResourceTypeLocalDir, Name: "d", URI: "not/absolute",
	}); !errors.Is(err, domain.ErrRelativeLocalURI) {
		t.Fatalf("expected ErrRelativeLocalURI, got %v", err)
	}
}

// TestCreateTaskRejectsUnknownProject ensures a task cannot attach to a
// non-existent project.
func TestCreateTaskRejectsUnknownProject(t *testing.T) {
	h := newHarness(t)
	_, err := h.createT.Execute(context.Background(), application.CreateTaskInput{
		ProjectID: "does-not-exist", Title: "x",
	})
	if !errors.Is(err, application.ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}
}

// TestSnapshotPersistsAcrossOpen proves the durable core survives a store close
// and reopen (state restart-survives contract, plan 005 §2.5).
func TestSnapshotPersistsAcrossOpen(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "persist.db")

	ctx := context.Background()
	s1, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open s1: %v", err)
	}
	clk := &fakeClock{t: time.Now().UTC()}
	ids := &counterGen{}
	reg := application.NewRegisterProject(s1, ids, clk, pathcanon.New())
	proj, err := reg.Execute(ctx, application.RegisterProjectInput{
		Name: "p", CreatedBy: "t",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "r", URI: "https://e/x"},
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("close s1: %v", err)
	}

	// Reopen: state and audit survived.
	s2, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open s2: %v", err)
	}
	defer s2.Close()
	readA := application.NewReadAudit(s2)
	events, err := readA.Execute(ctx, application.ReadAuditInput{ProjectID: proj.Project.ID})
	if err != nil {
		t.Fatalf("read audit after reopen: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 audit event after reopen, got %d", len(events))
	}
}
