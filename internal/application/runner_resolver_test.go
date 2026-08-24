package application

import (
	"context"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type stubRunner struct{ typ domain.RunnerType }

func (r stubRunner) Type() domain.RunnerType { return r.typ }
func (r stubRunner) Run(context.Context, ports.RunRequest) (ports.RunResult, error) {
	return ports.RunResult{}, nil
}
func (r stubRunner) Cancel(context.Context, domain.SessionRuntime) error { return nil }
func (r stubRunner) IsRunning(domain.SessionRuntime) bool                { return false }

func TestStaticRunnerResolverContract(t *testing.T) {
	shellR := stubRunner{typ: domain.RunnerTypeShell}
	tmuxR := stubRunner{typ: domain.RunnerTypeTmux}
	resolver, err := NewStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: shellR,
		domain.RunnerTypeTmux:  tmuxR,
	})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	got, err := resolver.RunnerFor(domain.RunnerTypeTmux)
	if err != nil || got != tmuxR {
		t.Fatalf("RunnerFor(tmux) = %v, %v", got, err)
	}
	if _, err := resolver.RunnerFor("docker"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("unknown type accepted: %v", err)
	}
	if resolver.Default() != shellR {
		t.Fatal("default mismatch")
	}

	// Default type must be among the configured runners.
	if _, err := NewStaticRunnerResolver(domain.RunnerTypeTmux, map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: shellR,
	}); err == nil {
		t.Fatal("default not in map accepted")
	}
	// Nil runners fail construction.
	if _, err := NewStaticRunnerResolver(domain.RunnerTypeShell, map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: nil,
	}); err == nil {
		t.Fatal("nil runner accepted")
	}
}
