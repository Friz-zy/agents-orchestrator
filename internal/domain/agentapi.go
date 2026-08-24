package domain

// AgentTypes mirrors the upstream coder/agentapi --type aliases (ADR-012).
// "custom" is the explicit escape hatch for unlisted CLIs. Single source of
// truth shared by the config schema validator and the argv composer.
var AgentTypes = map[string]bool{
	"claude": true, "codex": true, "gemini": true, "aider": true,
	"goose": true, "opencode": true, "amp": true, "cursor": true,
	"copilot": true, "q": true, "amazonq": true, "auggie": true,
	"custom": true,
}

// ValidAgentType reports whether agentType is one of the known aliases.
func ValidAgentType(agentType string) bool { return AgentTypes[agentType] }

// Tool metadata keys used when recording auxiliary tool facts on execution
// snapshots. Values are non-secret facts (version, agent type, loopback port).
const (
	ToolMetadataTool    = "tool"
	ToolMetadataVersion = "tool_version"
	ToolMetadataAgent   = "agent_type"
	ToolMetadataPort    = "port"
)
