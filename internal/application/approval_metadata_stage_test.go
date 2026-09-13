package application_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestApprovalAndCancellationRetainRunMetadata(t *testing.T) {
	h := newHarness(t)
	project, err := h.reg.Execute(context.Background(), application.RegisterProjectInput{
		Name:     "metadata",
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "repo", URI: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := h.createT.Execute(context.Background(), application.CreateTaskInput{ProjectID: project.Project.ID, Title: "metadata"})
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{typ: domain.RunnerTypeShell, runtime: domain.SessionRuntime{ProcessIdentity: "metadata"}}
	start := application.NewStartSession(h.store, h.ids, h.clock,
		application.MustStaticRunnerResolver(runner.Type(), map[domain.RunnerType]ports.Runner{runner.Type(): runner}),
		&fakeWorktree{path: t.TempDir()}, &fakeVault{values: map[string][]byte{}}, &fakeLogs{}, time.Second,
		application.StartSessionOptions{ApprovalRequired: true})
	created, err := start.Execute(context.Background(), application.StartSessionInput{
		TaskID:        task.ID,
		Actor:         "operator",
		Argv:          []string{"/bin/echo", "metadata"},
		ExecutionMode: string(domain.ExecutionModeCurrent),
		Profile:       "opencode-min",
		ToolMetadata: map[string]string{
			domain.ToolMetadataProvider:         "opencode",
			domain.ToolMetadataModel:            "free",
			domain.ToolMetadataContainerProfile: "min",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Session.Status != domain.SessionStatusWaitingApproval {
		t.Fatalf("status = %s, want waiting_approval", created.Session.Status)
	}
	snapshot, err := h.store.GetSnapshot(context.Background(), created.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ExecutionMode != domain.ExecutionModeCurrent ||
		snapshot.ToolMetadata[domain.ToolMetadataProfile] != "opencode-min" ||
		snapshot.ToolMetadata[domain.ToolMetadataContainerProfile] != "min" {
		t.Fatalf("approval snapshot lost metadata: %+v", snapshot)
	}

	canceled, err := application.NewCancelSession(h.store, h.ids, h.clock).Execute(context.Background(), application.CancelSessionInput{
		SessionID: created.Session.ID,
		Actor:     "operator",
	})
	if err != nil {
		t.Fatal(err)
	}
	if canceled.Status != domain.SessionStatusCanceled {
		t.Fatalf("canceled status = %s", canceled.Status)
	}
	events, err := h.store.ReadAudit(context.Background(), project.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawApproval, sawCancel bool
	for _, event := range events {
		if event.Action == "session.approval_required" && strings.Contains(event.Detail, "mode=current_worktree") {
			sawApproval = true
		}
		if event.Action == "session.canceled" && strings.Contains(event.Detail, "profile=opencode-min") {
			sawCancel = true
		}
	}
	if !sawApproval || !sawCancel {
		t.Fatalf("approval/cancellation metadata missing: %+v", events)
	}
}
