package application

import (
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// ComposeAgentAPIArgv wraps the agent command for external coder/agentapi
// mode (ADR-012): the shell runner spawns `agentapi server --port N --type T
// -- <agent argv>`; agentapi owns the PTY and exposes its HTTP surface on the
// given port with a localhost-only host allowlist by default.
//
// Pure function: the caller allocates the free loopback port so composition
// stays deterministic and testable.
func ComposeAgentAPIArgv(binaryPath, agentType string, port int, agentArgv []string) ([]string, error) {
	binaryPath = strings.TrimSpace(binaryPath)
	if binaryPath == "" {
		binaryPath = "agentapi"
	}
	if strings.ContainsRune(binaryPath, '\x00') {
		return nil, fmt.Errorf("agentapi: binary path contains NUL")
	}
	if !domain.ValidAgentType(agentType) {
		return nil, fmt.Errorf("agentapi: unknown agent type %q", agentType)
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("agentapi: port %d out of range", port)
	}
	if len(agentArgv) == 0 || strings.TrimSpace(agentArgv[0]) == "" {
		return nil, fmt.Errorf("agentapi: agent command is required")
	}
	for _, arg := range agentArgv {
		if strings.ContainsRune(arg, '\x00') {
			return nil, fmt.Errorf("agentapi: agent argv contains NUL")
		}
	}
	argv := make([]string, 0, len(agentArgv)+9)
	argv = append(argv,
		binaryPath,
		"server",
		"--port", fmt.Sprintf("%d", port),
		"--type", agentType,
	)
	argv = append(argv, "--")
	argv = append(argv, agentArgv...)
	return argv, nil
}

// AgentAPIToolMetadata builds the snapshot tool metadata for an agentapi
// launch: reproducibility facts only — never secret material.
func AgentAPIToolMetadata(version, agentType string, port int) map[string]string {
	return map[string]string{
		domain.ToolMetadataTool:    "coder/agentapi",
		domain.ToolMetadataVersion: strings.TrimSpace(version),
		domain.ToolMetadataAgent:   agentType,
		domain.ToolMetadataPort:    fmt.Sprintf("%d", port),
	}
}

// copyToolMetadata returns a defensive copy so later caller mutations cannot
// alter an already-persisted snapshot.
func copyToolMetadata(meta map[string]string) map[string]string {
	if len(meta) == 0 {
		return nil
	}
	out := make(map[string]string, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	return out
}
