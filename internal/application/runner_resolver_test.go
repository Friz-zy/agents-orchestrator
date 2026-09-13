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

type imageRunner struct {
	stubRunner
	image string
}

func (r imageRunner) Image() string { return r.image }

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

func TestProfileRunnerResolverSelectsContainerImageProfile(t *testing.T) {
	min := imageRunner{stubRunner: stubRunner{typ: domain.RunnerTypeContainer}, image: "sandbox-min"}
	max := imageRunner{stubRunner: stubRunner{typ: domain.RunnerTypeContainer}, image: "sandbox-max"}
	resolver, err := NewProfileRunnerResolver(domain.RunnerTypeShell,
		map[domain.RunnerType]ports.Runner{
			domain.RunnerTypeShell:     stubRunner{typ: domain.RunnerTypeShell},
			domain.RunnerTypeContainer: min,
		},
		map[string]ports.Runner{"opencode-min": min, "opencode-max": max})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := resolver.RunnerForProfile("opencode-max", domain.RunnerTypeContainer)
	if err != nil {
		t.Fatal(err)
	}
	if selected.(imageRunner).Image() != "sandbox-max" {
		t.Fatalf("selected image = %q", selected.(imageRunner).Image())
	}
	byImage, err := resolver.RunnerForImage("sandbox-max", domain.RunnerTypeContainer)
	if err != nil || byImage.(imageRunner).Image() != "sandbox-max" {
		t.Fatalf("snapshot image resolution = %v, %v", byImage, err)
	}
	if _, err := resolver.RunnerForProfile("opencode-max", domain.RunnerTypeShell); err == nil {
		t.Fatal("profile/type mismatch was accepted")
	}
}
