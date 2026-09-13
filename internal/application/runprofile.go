package application

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

// ResolvedRunProfile is the transport-neutral profile decision shared by CLI
// and HTTP adapters. The profile remains configuration-owned; callers only
// receive the selected immutable values.
type ResolvedRunProfile struct {
	Name       string
	Profile    v1.RunProfile
	RunnerType domain.RunnerType
}

// ResolveRunProfile selects a configured profile deterministically. Explicit
// names win, followed by default_profile, followed by exactly one interactive
// tmux profile. Ambiguous or absent configuration fails closed.
func ResolveRunProfile(cfg v1.Config, explicit string) (ResolvedRunProfile, error) {
	name := strings.TrimSpace(explicit)
	if name == "" {
		name = strings.TrimSpace(cfg.Run.DefaultProfile)
	}
	if name == "" {
		var candidates []string
		for candidate, profile := range cfg.Run.Profiles {
			runner := profile.Runner
			if runner == "" {
				runner = cfg.Runner.Type
			}
			if profile.Interactive && runner == string(domain.RunnerTypeTmux) {
				candidates = append(candidates, candidate)
			}
		}
		if len(candidates) == 1 {
			name = candidates[0]
		} else if len(cfg.Run.Profiles) > 0 {
			sort.Strings(candidates)
			return ResolvedRunProfile{}, fmt.Errorf("run: pass --profile or set run.default_profile; interactive-capable profiles: %v", candidates)
		}
	}
	if name == "" {
		return ResolvedRunProfile{}, fmt.Errorf("run: no execution profile configured; add run.profiles and run.default_profile to config.yaml or pass --profile")
	}
	profile, ok := cfg.Run.Profiles[name]
	if !ok {
		return ResolvedRunProfile{}, fmt.Errorf("run: profile %q is not defined in config.yaml", name)
	}
	runnerType := profile.Runner
	if runnerType == "" {
		runnerType = cfg.Runner.Type
	}
	return ResolvedRunProfile{Name: name, Profile: profile, RunnerType: domain.RunnerType(runnerType)}, nil
}

// RunProfileToolMetadata returns only non-secret execution facts. In
// particular, OpenCode's credentialless free mode is represented as metadata;
// no provider credential is synthesized or persisted here.
func RunProfileToolMetadata(name string, profile v1.RunProfile) map[string]string {
	meta := map[string]string{}
	if name != "" {
		meta[domain.ToolMetadataProfile] = name
	}
	if profile.Provider != "" {
		meta[domain.ToolMetadataProvider] = profile.Provider
	}
	if profile.Model != "" {
		meta[domain.ToolMetadataModel] = profile.Model
	}
	if profile.ContainerProfile != "" {
		meta[domain.ToolMetadataContainerProfile] = profile.ContainerProfile
		meta[domain.ToolMetadataProtocol] = "coder-agentapi"
	}
	if profile.ContainerImage != "" {
		meta[domain.ToolMetadataProtocol] = "coder-agentapi"
	}
	if profile.ContainerProfile != "" || profile.ContainerImage != "" {
		meta[domain.ToolMetadataSetupHook] = domain.WorktreeSetupHook
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

// RunProfileToolMetadataForRunner adds the protocol facts that depend on the
// inherited node runner, while retaining the same secret-free metadata shape.
func RunProfileToolMetadataForRunner(name string, profile v1.RunProfile, runnerType domain.RunnerType) map[string]string {
	meta := RunProfileToolMetadata(name, profile)
	if runnerType != domain.RunnerTypeContainer {
		return meta
	}
	if meta == nil {
		meta = map[string]string{}
	}
	meta[domain.ToolMetadataProtocol] = "coder-agentapi"
	meta[domain.ToolMetadataSetupHook] = domain.WorktreeSetupHook
	return meta
}
