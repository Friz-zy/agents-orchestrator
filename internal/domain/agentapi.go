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
	ToolMetadataTool             = "tool"
	ToolMetadataVersion          = "tool_version"
	ToolMetadataAgent            = "agent_type"
	ToolMetadataPort             = "port"
	ToolMetadataProvider         = "provider"
	ToolMetadataModel            = "model"
	ToolMetadataProfile          = "profile"
	ToolMetadataContainerProfile = "container_profile"
	ToolMetadataContainerImage   = "container_image"
	ToolMetadataProtocol         = "protocol"
	ToolMetadataSetupHook        = "setup_hook"
	ToolMetadataNetworkMode      = "network_mode"
	ToolMetadataUserNSMode       = "userns_mode"
	ToolMetadataAgentAPIPort     = "agentapi_port"
	ToolMetadataAgentAPIHostPort = "agentapi_host_port"
)

// WorktreeSetupHook is the approved default setup contract for projectless
// launches. It is metadata only; provisioning remains owned by the worktree
// port and never executes repository-controlled hook code.
const WorktreeSetupHook = "worktree-first"

// ValidReferenceToken reports whether s is an acceptable provider/model-style
// reference: letters, digits and the separators . _ - / only, at most 128
// bytes, never empty when checked by callers.
func ValidReferenceToken(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-' || r == '/':
		default:
			return false
		}
	}
	return true
}
