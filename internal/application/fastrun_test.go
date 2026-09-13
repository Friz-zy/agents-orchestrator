package application_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/pathcanon"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/adapters/workspace"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type fastFixture struct {
	fast  *application.FastRun
	reg   *application.RegisterProject
	store ports.Store
	root  string
}

// errInspector is a hermetic stub for negative discovery tests: it always
// reports "outside any git repository" regardless of the host checkout.
type errInspector struct{}

func (errInspector) GitToplevel(context.Context, string) (string, error) {
	return "", fmt.Errorf("stub: %w", ports.ErrNotGitRepository)
}

func newFastRunFixture(t *testing.T) fastFixture {
	return newFastRunWithInspector(t, workspace.New())
}

func newFastRunWithInspector(t *testing.T, insp ports.WorkspaceInspector) fastFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ids := idgen.NewGenerator()
	clock := idgen.NewClock()
	canon := pathcanon.New()
	reg := application.NewRegisterProject(store, ids, clock, canon)
	fast := application.NewFastRun(store, ids, clock, canon, insp,
		reg, application.NewCreateTask(store, ids, clock), application.NewTransitionTask(store, ids, clock))
	return fastFixture{fast: fast, reg: reg, store: store, root: t.TempDir()}
}

// registerProject registers name with one git_repo resource at uri.
func (f fastFixture) registerProject(t *testing.T, ctx context.Context, name, uri string) application.RegisterProjectResult {
	t.Helper()
	res, err := f.reg.Execute(ctx, application.RegisterProjectInput{
		Name:      name,
		CreatedBy: "op",
		Resource:  application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: name, URI: uri},
	})
	if err != nil {
		t.Fatalf("register %s: %v", name, err)
	}
	return res
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}
	if out, err := exec.Command("git", "-C", dir, "commit", "-m", "init").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
}

func TestFastRunDiscoversLongestPrefix(t *testing.T) {
	f := newFastRunFixture(t)
	parent := filepath.Join(f.root, "parent")
	child := filepath.Join(f.root, "child")
	for _, dir := range []string{parent, child} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		initRepo(t, dir)
	}
	ctx := context.Background()

	// Register child first so insertion order cannot accidentally produce the
	// right answer through iteration order.
	childProject := f.registerProject(t, ctx, "child-project", child)
	f.registerProject(t, ctx, "parent-project", parent)

	deep := filepath.Join(child, "pkg", "deep")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: deep, Request: "fix tests", Actor: "op"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Project.ID != childProject.Project.ID || res.DiscoveryKind != "discovered" {
		t.Fatalf("discovery chose %s (%s), want child project discovered", res.Project.ID, res.DiscoveryKind)
	}
	if res.Task.ID == "" || res.Task.Status != domain.TaskStatusRunning {
		t.Fatalf("auto task not prepared: %+v", res.Task)
	}
}

func TestFastRunCreatesDynamicProjectInsideGitRepo(t *testing.T) {
	f := newFastRunFixture(t)
	repo := filepath.Join(f.root, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	initRepo(t, repo)
	ctx := context.Background()

	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: sub, Request: "do work"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !res.DynamicProj || res.DiscoveryKind != "created" {
		t.Fatalf("expected dynamic creation, got kind=%s dynamic=%v", res.DiscoveryKind, res.DynamicProj)
	}
	if res.Mode != string(domain.ExecutionModeIsolated) || res.Resource.Type != domain.ResourceTypeGitRepo {
		t.Fatalf("git projectless mode/resource = %q/%q, want isolated_worktree/git_repo", res.Mode, res.Resource.Type)
	}
	if !strings.HasPrefix(res.Resource.URI, repo+string(filepath.Separator)) && res.Resource.URI != repo {
		t.Fatalf("dynamic resource uri %q not rooted at repo %q", res.Resource.URI, repo)
	}
	// Second resolve must discover the dynamic project instead of recreating.
	res2, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: repo, Request: "again"})
	if err != nil {
		t.Fatal(err)
	}
	if res2.DynamicProj || res2.Project.ID != res.Project.ID {
		t.Fatalf("second resolve did not reuse dynamic project: %s vs %s", res2.Project.ID, res.Project.ID)
	}
	events, err := application.NewReadAudit(f.store).Execute(ctx, application.ReadAuditInput{ProjectID: res.Project.ID})
	if err != nil {
		t.Fatal(err)
	}
	var sawResolved bool
	for _, e := range events {
		if e.Action == "run.resolved" && strings.Contains(e.Detail, "kind=created") {
			sawResolved = true
		}
	}
	if !sawResolved {
		t.Fatal("audit does not record dynamic resolution")
	}
}

func TestFastRunCreatesAndReusesManagedNonGitProject(t *testing.T) {
	f := newFastRunWithInspector(t, errInspector{})
	plain := filepath.Join(f.root, "plain")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	first, err := f.fast.Resolve(ctx, application.FastRunInput{
		WorkingDir:   plain,
		Request:      "work in a plain directory",
		Mode:         string(domain.ExecutionModeCurrent),
		ModeExplicit: true,
		Actor:        "operator",
	})
	if err != nil {
		t.Fatalf("non-git resolve: %v", err)
	}
	if !first.DynamicProj || first.DiscoveryKind != "created" {
		t.Fatalf("non-git discovery = created=%v kind=%q", first.DynamicProj, first.DiscoveryKind)
	}
	if first.Resource.Type != domain.ResourceTypeLocalDir || first.Mode != string(domain.ExecutionModeCurrent) {
		t.Fatalf("non-git resource/mode = %q/%q, want local_dir/current_worktree", first.Resource.Type, first.Mode)
	}

	child := filepath.Join(plain, "nested")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: child, Request: "continue", Mode: string(domain.ExecutionModeCurrent), ModeExplicit: true, Actor: "operator"})
	if err != nil {
		t.Fatalf("non-git reuse: %v", err)
	}
	if second.DynamicProj || second.Project.ID != first.Project.ID {
		t.Fatalf("non-git project was not reused: first=%s second=%s dynamic=%v", first.Project.ID, second.Project.ID, second.DynamicProj)
	}
	if second.Resource.Type != domain.ResourceTypeLocalDir || second.Mode != string(domain.ExecutionModeCurrent) {
		t.Fatalf("reused non-git resource/mode = %q/%q", second.Resource.Type, second.Mode)
	}
	events, err := f.store.ReadAudit(ctx, first.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var resolved bool
	for _, event := range events {
		if event.Action == "run.resolved" && strings.Contains(event.Detail, "workspace=non-git") && strings.Contains(event.Detail, "mode=current_worktree") {
			resolved = true
		}
	}
	if !resolved {
		t.Fatalf("non-git resolution was not auditable: %+v", events)
	}
}

func TestFastRunRejectsExplicitIsolationForNonGitWithoutCreatingProject(t *testing.T) {
	f := newFastRunWithInspector(t, errInspector{})
	plain := filepath.Join(f.root, "plain")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := f.fast.Resolve(context.Background(), application.FastRunInput{
		WorkingDir:   plain,
		Request:      "must not persist",
		Mode:         string(domain.ExecutionModeIsolated),
		ModeExplicit: true,
	})
	if err == nil || !strings.Contains(err.Error(), "non-Git") {
		t.Fatalf("explicit isolated non-git launch = %v", err)
	}
	projects, err := f.store.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 0 {
		t.Fatalf("rejected non-git launch persisted %d projects", len(projects))
	}
}

func TestFastRunResolveOrCreateIsAtomicForConcurrentNonGitLaunches(t *testing.T) {
	f := newFastRunWithInspector(t, errInspector{})
	plain := filepath.Join(f.root, "parallel")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	const launches = 6
	results := make(chan application.FastRunResult, launches)
	errors := make(chan error, launches)
	var wg sync.WaitGroup
	for i := 0; i < launches; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := f.fast.Resolve(context.Background(), application.FastRunInput{WorkingDir: plain, Request: "parallel", Mode: string(domain.ExecutionModeCurrent), ModeExplicit: true})
			if err != nil {
				errors <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Fatalf("concurrent resolve failed: %v", err)
	}
	var first domain.ID
	for result := range results {
		if first == "" {
			first = result.Project.ID
		}
		if result.Project.ID != first || result.Resource.Type != domain.ResourceTypeLocalDir {
			t.Fatalf("concurrent result project/resource = %s/%s, first=%s", result.Project.ID, result.Resource.Type, first)
		}
	}
	projects, err := f.store.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 {
		t.Fatalf("concurrent resolve created %d projects, want 1", len(projects))
	}
}

func TestFastRunAllowsOutsideGitRepository(t *testing.T) {
	// Hermetic: the real inspector would find this repository's own root
	// because test temp dirs live inside the checkout (GOTMPDIR). The stub
	// pins the non-Git contract instead of the environment.
	f := newFastRunWithInspector(t, errInspector{})
	plain := filepath.Join(f.root, "plain")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := f.fast.Resolve(context.Background(), application.FastRunInput{WorkingDir: plain, Request: "work", Mode: string(domain.ExecutionModeCurrent), ModeExplicit: true})
	if err != nil {
		t.Fatalf("non-git projectless run failed: %v", err)
	}
	if result.Resource.Type != domain.ResourceTypeLocalDir || result.Mode != string(domain.ExecutionModeCurrent) {
		t.Fatalf("non-git result = resource %s mode %s", result.Resource.Type, result.Mode)
	}
}

func TestFastRunRejectsImplicitNonGitExecution(t *testing.T) {
	f := newFastRunWithInspector(t, errInspector{})
	plain := filepath.Join(f.root, "implicit-non-git")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := f.fast.Resolve(context.Background(), application.FastRunInput{WorkingDir: plain, Request: "must choose a mode"})
	if err == nil || !strings.Contains(err.Error(), "explicit") {
		t.Fatalf("implicit non-Git execution was accepted: %v", err)
	}
}

func TestFastRunExplicitTaskSkipsAutoCreation(t *testing.T) {
	f := newFastRunFixture(t)
	repo := filepath.Join(f.root, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	initRepo(t, repo)
	ctx := context.Background()
	first, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: repo, Request: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.fast.Resolve(ctx, application.FastRunInput{WorkingDir: repo, TaskID: first.Task.ID})
	if err != nil {
		t.Fatalf("explicit task resolve: %v", err)
	}
	if second.Task.ID != first.Task.ID {
		t.Fatalf("explicit task not reused: %s vs %s", second.Task.ID, first.Task.ID)
	}
}
