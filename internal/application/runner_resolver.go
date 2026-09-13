package application

import (
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// StaticRunnerResolver is the deterministic ports.RunnerResolver backed by a
// fixed map of available runners (ADR-014). Bootstrap wires shell and tmux;
// tests wire fakes. Unknown or absent types fail closed.
type StaticRunnerResolver struct {
	runners        map[domain.RunnerType]ports.Runner
	def            ports.Runner
	profileRunners map[string]ports.Runner
}

func NewStaticRunnerResolver(defaultType domain.RunnerType, runners map[domain.RunnerType]ports.Runner) (*StaticRunnerResolver, error) {
	return NewProfileRunnerResolver(defaultType, runners, nil)
}

// NewProfileRunnerResolver extends the static type resolver with a fully
// materialized runner per named profile. This keeps profile-specific container
// images immutable across launch, retry, and reconciliation without changing
// the existing RunnerResolver interface.
func NewProfileRunnerResolver(defaultType domain.RunnerType, runners map[domain.RunnerType]ports.Runner, profileRunners map[string]ports.Runner) (*StaticRunnerResolver, error) {
	if len(runners) == 0 {
		return nil, fmt.Errorf("resolver: no runners configured")
	}
	def, ok := runners[defaultType]
	if !ok {
		return nil, fmt.Errorf("resolver: default runner %q is not among configured runners", string(defaultType))
	}
	copied := make(map[domain.RunnerType]ports.Runner, len(runners))
	for k, v := range runners {
		if v == nil {
			return nil, fmt.Errorf("resolver: nil runner for %q", string(k))
		}
		copied[k] = v
	}
	profiles := make(map[string]ports.Runner, len(profileRunners))
	for name, runner := range profileRunners {
		if name == "" {
			return nil, fmt.Errorf("resolver: profile name must not be empty")
		}
		if runner == nil {
			return nil, fmt.Errorf("resolver: nil profile runner for %q", name)
		}
		profiles[name] = runner
	}
	return &StaticRunnerResolver{runners: copied, def: def, profileRunners: profiles}, nil
}

func (r *StaticRunnerResolver) RunnerFor(t domain.RunnerType) (ports.Runner, error) {
	runner, ok := r.runners[t]
	if !ok {
		return nil, fmt.Errorf("resolver: runner %q is not configured on this node", string(t))
	}
	return runner, nil
}

func (r *StaticRunnerResolver) Default() ports.Runner { return r.def }

// RunnerForProfile resolves a named profile when bootstrap supplied a
// profile-specific runner. A resolver created by NewStaticRunnerResolver keeps
// the legacy type-only behavior for callers that do not need profile images.
func (r *StaticRunnerResolver) RunnerForProfile(profile string, runnerType domain.RunnerType) (ports.Runner, error) {
	if profile == "" {
		return r.RunnerFor(runnerType)
	}
	if len(r.profileRunners) == 0 {
		if runnerType == "" {
			return r.Default(), nil
		}
		return r.RunnerFor(runnerType)
	}
	runner, ok := r.profileRunners[profile]
	if !ok {
		return nil, fmt.Errorf("resolver: profile %q is not configured on this node", profile)
	}
	if runnerType != "" && runner.Type() != runnerType {
		return nil, fmt.Errorf("resolver: profile %q resolves to runner %q, requested %q", profile, runner.Type(), runnerType)
	}
	return runner, nil
}

// RunnerForImage resolves an image identity retained in a snapshot. It scans
// only runners materialized by bootstrap; no retry can introduce a new image
// or silently substitute the node default.
func (r *StaticRunnerResolver) RunnerForImage(image string, runnerType domain.RunnerType) (ports.Runner, error) {
	if image == "" {
		return nil, fmt.Errorf("resolver: image identity is empty")
	}
	for _, runner := range r.profileRunners {
		if runnerType != "" && runner.Type() != runnerType {
			continue
		}
		if imageRunner, ok := runner.(interface{ Image() string }); ok && imageRunner.Image() == image {
			return runner, nil
		}
	}
	for _, runner := range r.runners {
		if runnerType != "" && runner.Type() != runnerType {
			continue
		}
		if imageRunner, ok := runner.(interface{ Image() string }); ok && imageRunner.Image() == image {
			return runner, nil
		}
	}
	return nil, fmt.Errorf("resolver: requested image is not configured")
}

// MustStaticRunnerResolver is NewStaticRunnerResolver for contexts where a
// misconfigured runner map is a programming error (tests, bootstrap
// invariants): it panics instead of returning an error.
func MustStaticRunnerResolver(defaultType domain.RunnerType, runners map[domain.RunnerType]ports.Runner) *StaticRunnerResolver {
	r, err := NewStaticRunnerResolver(defaultType, runners)
	if err != nil {
		panic(fmt.Sprintf("runner resolver: %v", err))
	}
	return r
}
