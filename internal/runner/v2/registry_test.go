package v2_test

import (
	"context"
	"io"
	"testing"

	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

type mockRunner struct {
	name string
	typ  v2.RunnerType
	caps v2.RunnerCapabilities
}

func (r *mockRunner) Type() v2.RunnerType          { return r.typ }
func (r *mockRunner) Capabilities() v2.RunnerCapabilities { return r.caps }
func (r *mockRunner) Start(ctx context.Context, req *v2.StartRequest) (*v2.Session, error) {
	return nil, nil
}
func (r *mockRunner) StartV2(ctx context.Context, req *v2.StartRequestV2) (*v2.Session, error) {
	return v2.StartWithV2(ctx, r, req)
}
func (r *mockRunner) Status(ctx context.Context, sessionID string) (*v2.SessionStatus, error) {
	return nil, nil
}
func (r *mockRunner) Reconcile(ctx context.Context, sessionID string) (*v2.ReconcileResult, error) {
	return &v2.ReconcileResult{Found: false, Status: v2.ReconcileStatusUnknown}, nil
}
func (r *mockRunner) Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error) {
	return nil, nil
}
func (r *mockRunner) Cancel(ctx context.Context, sessionID string, signal string) error { return nil }
func (r *mockRunner) Attach(ctx context.Context, sessionID string) (v2.TTYConn, error) {
	return nil, nil
}
func (r *mockRunner) Cleanup(ctx context.Context, sessionID string) error { return nil }

func TestRegistryAddAndGet(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	mock := &mockRunner{name: "shell", typ: v2.RunnerTypeShell}

	err := registry.Add("shell", mock)
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	got, err := registry.Get("shell")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != mock {
		t.Error("Get() returned wrong runner")
	}
}

func TestRegistryAddDuplicate(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	mock := &mockRunner{name: "shell", typ: v2.RunnerTypeShell}

	_ = registry.Add("shell", mock)
	err := registry.Add("shell", mock)
	if err == nil {
		t.Fatal("expected error for duplicate, got nil")
	}
}

func TestRegistryAddEmptyName(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	mock := &mockRunner{name: "shell", typ: v2.RunnerTypeShell}

	err := registry.Add("", mock)
	if err == nil {
		t.Fatal("expected error for empty name, got nil")
	}
}

func TestRegistryAddNilRunner(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	err := registry.Add("shell", nil)
	if err == nil {
		t.Fatal("expected error for nil runner, got nil")
	}
}

func TestRegistryGetMissing(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	_, err := registry.Get("nonexistent")
	if err == nil {
		t.Fatal("expected error for missing runner, got nil")
	}
}

func TestRegistryList(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	mock1 := &mockRunner{name: "shell", typ: v2.RunnerTypeShell}
	mock2 := &mockRunner{name: "docker", typ: v2.RunnerTypeDocker}
	mock3 := &mockRunner{name: "tmux", typ: v2.RunnerTypeTmux}

	_ = registry.Add("shell", mock1)
	_ = registry.Add("docker", mock2)
	_ = registry.Add("tmux", mock3)

	names := registry.List()
	if len(names) != 3 {
		t.Fatalf("List() returned %d runners, want 3", len(names))
	}

	seen := make(map[string]bool)
	for _, name := range names {
		seen[name] = true
	}
	for _, expected := range []string{"shell", "docker", "tmux"} {
		if !seen[expected] {
			t.Errorf("expected runner %q in list", expected)
		}
	}
}

func TestRegistryListEmpty(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	names := registry.List()
	if len(names) != 0 {
		t.Fatalf("List() returned %d runners, want 0", len(names))
	}
}

func TestRegistryRemove(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	mock := &mockRunner{name: "shell", typ: v2.RunnerTypeShell}

	_ = registry.Add("shell", mock)
	err := registry.Remove("shell")
	if err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	names := registry.List()
	if len(names) != 0 {
		t.Fatalf("List() returned %d runners after remove, want 0", len(names))
	}
}

func TestRegistryRemoveMissing(t *testing.T) {
	registry := v2.NewRunnerRegistry()
	err := registry.Remove("nonexistent")
	if err == nil {
		t.Fatal("expected error for removing missing runner, got nil")
	}
}

func TestRegistryMultipleTypes(t *testing.T) {
	registry := v2.NewRunnerRegistry()

	runners := []struct {
		name string
		typ  v2.RunnerType
		caps v2.RunnerCapabilities
	}{
		{"shell", v2.RunnerTypeShell, v2.RunnerCapabilities{MaxConcurrent: 0}},
		{"tmux", v2.RunnerTypeTmux, v2.RunnerCapabilities{SupportsTTY: true}},
		{"docker", v2.RunnerTypeDocker, v2.RunnerCapabilities{SupportsTTY: true, SupportsWorktree: true, MaxConcurrent: 5}},
		{"scion", v2.RunnerTypeScion, v2.RunnerCapabilities{SupportsWorktree: true}},
		{"k8s", v2.RunnerTypeKubernetes, v2.RunnerCapabilities{SupportsTTY: true, SupportsPortForward: true}},
	}

	for _, r := range runners {
		t.Run(r.name, func(t *testing.T) {
			mock := &mockRunner{name: r.name, typ: r.typ, caps: r.caps}
			if err := registry.Add(r.name, mock); err != nil {
				t.Errorf("Add(%q) error = %v", r.name, err)
				return
			}

			got, err := registry.Get(r.name)
			if err != nil {
				t.Errorf("Get(%q) error = %v", r.name, err)
				return
			}

			if got.Type() != r.typ {
				t.Errorf("Type() = %q, want %q", got.Type(), r.typ)
			}
			if got.Capabilities().MaxConcurrent != r.caps.MaxConcurrent {
				t.Errorf("MaxConcurrent = %d, want %d", got.Capabilities().MaxConcurrent, r.caps.MaxConcurrent)
			}
		})
	}
}