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
	runners map[domain.RunnerType]ports.Runner
	def     ports.Runner
}

func NewStaticRunnerResolver(defaultType domain.RunnerType, runners map[domain.RunnerType]ports.Runner) (*StaticRunnerResolver, error) {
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
	return &StaticRunnerResolver{runners: copied, def: def}, nil
}

func (r *StaticRunnerResolver) RunnerFor(t domain.RunnerType) (ports.Runner, error) {
	runner, ok := r.runners[t]
	if !ok {
		return nil, fmt.Errorf("resolver: runner %q is not configured on this node", string(t))
	}
	return runner, nil
}

func (r *StaticRunnerResolver) Default() ports.Runner { return r.def }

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
