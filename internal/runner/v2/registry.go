package v2

import (
	"fmt"
	"sync"
)

type RunnerRegistry struct {
	mu      sync.RWMutex
	runners map[string]Runner
}

func NewRunnerRegistry() *RunnerRegistry {
	return &RunnerRegistry{
		runners: make(map[string]Runner),
	}
}

func (r *RunnerRegistry) Add(name string, runner Runner) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "" {
		return fmt.Errorf("runner name is required")
	}
	if runner == nil {
		return fmt.Errorf("runner is required")
	}
	if _, exists := r.runners[name]; exists {
		return fmt.Errorf("runner %q already registered", name)
	}
	r.runners[name] = runner
	return nil
}

func (r *RunnerRegistry) Get(name string) (Runner, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	runner, ok := r.runners[name]
	if !ok {
		return nil, fmt.Errorf("runner %q not found", name)
	}
	return runner, nil
}

func (r *RunnerRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.runners))
	for name := range r.runners {
		names = append(names, name)
	}
	return names
}

func (r *RunnerRegistry) Remove(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.runners[name]; !ok {
		return fmt.Errorf("runner %q not found", name)
	}
	delete(r.runners, name)
	return nil
}