package application_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/container"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// TestStartSessionContainerRunnerEndToEnd drives ADR-016 through StartSession
// on a live engine when the environment permits container creation: the
// session executes inside alpine with the resource directory mounted at
// /workspace, and the durable state records the container runner.
func TestStartSessionContainerRunnerEndToEnd(t *testing.T) {
	const image = "alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	if out, err := exec.Command("docker", "info").CombinedOutput(); err != nil {
		t.Skipf("no reachable docker engine: %s", out)
	}
	if out, err := exec.Command("docker", "image", "inspect", image).CombinedOutput(); err != nil {
		t.Skipf("image unavailable: %s", out)
	}
	if out, err := exec.Command("docker", "run", "--rm", image, "/bin/true").CombinedOutput(); err != nil {
		t.Skipf("environment cannot create containers: %s", strings.TrimSpace(string(out)))
	}

	h := newHarness(t)
	project, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:     "container-e2e",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "r", URI: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := h.clock.Now()
	taskID := domain.ID("task_ctr")
	err = h.store.Atomic(context.Background(), func(tx ports.Tx) error {
		return tx.CreateTask(context.Background(), domain.Task{ID: taskID,
			ProjectID: project.Project.ID, Title: "t", Status: domain.TaskStatusTriage,
			CreatedAt: now, UpdatedAt: now, Version: 1})
	})
	if err != nil {
		t.Fatal(err)
	}

	containerRunner, err := container.New("docker", image, "")
	if err != nil {
		t.Fatal(err)
	}
	fakeShell := &fakeRunner{typ: domain.RunnerTypeShell}
	start := application.NewStartSession(h.store, h.ids, h.clock,
		application.MustStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{
			domain.RunnerTypeShell:     fakeShell,
			domain.RunnerTypeContainer: containerRunner,
		}),
		&fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}},
		&fakeLogs{}, 5*time.Minute)

	res, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID:        taskID,
		Actor:         "op",
		Argv:          []string{"/bin/sh", "-c", "echo written-by-container > /workspace/ctr-marker"},
		ExecutionMode: string(domain.ExecutionModeCurrent),
		RunnerType:    string(domain.RunnerTypeContainer),
	})
	if err != nil {
		t.Fatalf("container launch: %v", err)
	}
	if res.Session.Status != domain.SessionStatusSucceeded || res.Session.RunnerType != domain.RunnerTypeContainer {
		t.Fatalf("session = %+v", res.Session)
	}
	marker := filepath.Join(project.Resource.URI, "ctr-marker")
	b, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(b), "written-by-container") {
		t.Fatalf("host resource directory was not mounted into the container (%s): %v %q", marker, err, b)
	}
	snapshot, err := h.store.GetSnapshot(context.Background(), res.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.RunnerType != domain.RunnerTypeContainer {
		t.Fatalf("snapshot runner = %q", snapshot.RunnerType)
	}
}
