// Package v1 defines the single configuration contract for the execution
// control plane (ADR-010). There is no legacy compatibility: this schema is a
// clean break from checkpoint ff6319b and from superseded ADR-001-005.
//
// The Config struct is the source of truth. From it we derive:
//   - the example YAML emitted by `agents init`
//   - the JSON Schema validation artifact
//   - the in-process business-rule validation performed by `agents config validate`
//
// No plaintext secret values are permitted in any field.
package v1

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Version is the only accepted config schema version.
const Version = 1

// Config is the root v1 node configuration. It is the single config contract.
type Config struct {
	Version int          `yaml:"version" json:"version"`
	Node    NodeConfig   `yaml:"node" json:"node"`
	Runner  RunnerConfig `yaml:"runner" json:"runner"`
	Policy  PolicyConfig `yaml:"policy,omitempty" json:"policy,omitempty"`
	Run     RunConfig    `yaml:"run,omitempty" json:"run,omitempty"`
	Proxy   ProxyConfig  `yaml:"provider_proxy,omitempty" json:"provider_proxy,omitempty"`
}

// ProxyConfig is the strict schema-first contract for the AI provider
// gateway (ROADMAP Phase 5.0). There are deliberately NO credential fields:
// upstream API keys live only as scoped SecretRef values in the vault
// (ADR-017); unknown fields — including any plaintext key material someone
// attempts to add — are rejected by the strict decoder.
type ProxyConfig struct {
	Enabled         bool                        `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Providers       []ProxyProviderConfig       `yaml:"providers,omitempty" json:"providers,omitempty"`
	Aliases         map[string]ProxyAliasConfig `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	MaxRequestBytes int64                       `yaml:"max_request_bytes,omitempty" json:"max_request_bytes,omitempty"`
	// RetainContent is opt-in full prompt/response retention; the default
	// retains redacted metadata only (ADR-017 retention defaults).
	RetainContent bool `yaml:"retain_content,omitempty" json:"retain_content,omitempty"`
	// MetricsEnabled exposes the opt-in Prometheus /metrics endpoint.
	MetricsEnabled bool `yaml:"metrics_enabled,omitempty" json:"metrics_enabled,omitempty"`
	// Pricing sources per-token costs for budget estimates (Phase 5.3
	// follow-up). Default source: OpenRouter public catalog.
	Pricing ProxyPricingConfig `yaml:"pricing,omitempty" json:"pricing,omitempty"`
	// OAuthProfiles declares operator-driven interactive login flows
	// (Phase 5.1 follow-up). Endpoints and client_id come from vendor docs;
	// refresh/access tokens land in the vault namespace "oauth:<name>".
	OAuthProfiles []ProxyOAuthProfileConfig `yaml:"oauth_profiles,omitempty" json:"oauth_profiles,omitempty"`
	// MCPServers is the STATIC allowlist of project-scoped MCP servers
	// (Phase 5.5). Dynamic plugin loading is out of scope by threat model.
	MCPServers []ProxyMCPServerConfig `yaml:"mcp_servers,omitempty" json:"mcp_servers,omitempty"`
}

// ProxyPricingConfig controls the cost catalog used for budget estimation.
type ProxyPricingConfig struct {
	Enabled bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	URL     string `yaml:"url,omitempty" json:"url,omitempty"`
}

// ProxyOAuthProfileConfig declares one interactive provider login flow.
type ProxyOAuthProfileConfig struct {
	Name string `yaml:"name" json:"name"`
	// Grant selects the flow: device (RFC 8628) or code_local_callback
	// (authorization code + PKCE against a loopback listener).
	Grant    string   `yaml:"grant" json:"grant" schemaEnum:",device,code_local_callback"`
	AuthURL  string   `yaml:"auth_url" json:"auth_url"`
	TokenURL string   `yaml:"token_url" json:"token_url"`
	ClientID string   `yaml:"client_id" json:"client_id"`
	Scopes   []string `yaml:"scopes,omitempty" json:"scopes,omitempty"`
}

// ProxyMCPServerConfig declares one approved MCP server.
type ProxyMCPServerConfig struct {
	Name string `yaml:"name" json:"name"`
	// Transport selects stdio (external argv-only process) or http
	// (stateless JSON-RPC POST endpoint).
	Transport string `yaml:"transport" json:"transport" schemaEnum:",stdio,http"`
	// Command is the stdio server argv (required for stdio; must be empty
	// otherwise).
	Command []string `yaml:"command,omitempty" json:"command,omitempty"`
	// URL is the https (or loopback http) JSON-RPC endpoint for http.
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	// CredentialRef optionally points at vault material sent as Bearer for
	// http servers. Stdio servers receive nothing beyond the allowlisted env.
	CredentialRef *ProxySecretRef `yaml:"credential_ref,omitempty" json:"credential_ref,omitempty"`
	// ProjectScope binds the server to one project when non-empty.
	ProjectScope string `yaml:"project_scope,omitempty" json:"project_scope,omitempty"`
	// AllowedTools is the explicit capability declaration: empty means NO
	// tools may be called (list-only), which keeps allowlisting positive by
	// default.
	AllowedTools []string `yaml:"allowed_tools,omitempty" json:"allowed_tools,omitempty"`
	Enabled      bool     `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

// ProxyProviderConfig describes one upstream connection. CredentialRef points
// at a vault secret; it is a reference, never a value.
type ProxyProviderConfig struct {
	Name string `yaml:"name" json:"name"`
	// Kind selects a built-in OpenAI-compatible template (openai, openrouter,
	// groq, together, deepseek, mistral, xai, ollama, vllm). Empty means a
	// fully custom endpoint. Any number of instances per kind is allowed —
	// each entry carries its own credential_ref or oauth_profile.
	Kind          string         `yaml:"kind,omitempty" json:"kind,omitempty"`
	BaseURL       string         `yaml:"base_url" json:"base_url"`
	CredentialRef ProxySecretRef `yaml:"credential_ref" json:"credential_ref"`
	// OAuthProfile routes credentials through an interactive login flow
	// (Phase 5.1 follow-up) instead of a static API key.
	OAuthProfile string   `yaml:"oauth_profile,omitempty" json:"oauth_profile,omitempty"`
	Models       []string `yaml:"models,omitempty" json:"models,omitempty"`
	Enabled      bool     `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// Provider-side quotas (Phase 5.3 follow-up): zero = unlimited.
	MaxTokensPerMin int64 `yaml:"max_tokens_per_min,omitempty" json:"max_tokens_per_min,omitempty"`
	MaxConcurrent   int   `yaml:"max_concurrent,omitempty" json:"max_concurrent,omitempty"`
}

// ProxySecretRef references vault material by scope and id.
type ProxySecretRef struct {
	Scope string `yaml:"scope" json:"scope"`
	ID    string `yaml:"id" json:"id"`
}

// ProxyAliasConfig maps one alias to an ordered fallback candidate list.
type ProxyAliasConfig struct {
	Candidates []ProxyRoutingCandidate `yaml:"candidates" json:"candidates"`
}

// ProxyRoutingCandidate names one provider/model pair.
type ProxyRoutingCandidate struct {
	Provider string `yaml:"provider" json:"provider"`
	Model    string `yaml:"model" json:"model"`
}

// NodeConfig holds single-node execution control plane settings.
type NodeConfig struct {
	// Operator is the trust model for command initiation.
	// Phase 0 supports only "local" (single trusted user); multi-user
	// OIDC/SSO/RBAC is an explicit deferral (plan 005 section 8).
	Operator string `yaml:"operator" json:"operator" schemaEnum:"local"`
}

// RunnerConfig holds default runner settings. Phase 0 documents the contract
// shell and tmux are local runners. Docker/k8s/scion remain deferred.
type RunnerConfig struct {
	// Type selects the runner adapter.
	Type string `yaml:"type" json:"type" schemaEnum:"shell,tmux,container"`
	// Timeout is a Go duration string applied to one session attempt.
	Timeout string `yaml:"timeout" json:"timeout"`
	// Container configures the docker/podman engine runner (ADR-016).
	Container ContainerConfig `yaml:"container,omitempty" json:"container,omitempty"`
}

// ContainerConfig pins the external engine CLI and image for container runs.
// No SDK dependency is used; supply-chain review reduces to the operator's
// pinned image reference (digest form recommended).
type ContainerConfig struct {
	// Binary is the engine CLI: docker or podman. Default docker.
	Binary string `yaml:"binary,omitempty" json:"binary,omitempty" schemaEnum:",docker,podman"`
	// Image is required when the node default or a profile selects the
	// container runner. Digest-pinned references are recommended.
	Image string `yaml:"image,omitempty" json:"image,omitempty"`
	// MountTarget is the in-container path for the session directory.
	// Default /workspace.
	MountTarget string `yaml:"mount_target,omitempty" json:"mount_target,omitempty"`
}

// PolicyConfig defines the Phase-3 local approval gate.
type PolicyConfig struct {
	// ApprovalRequired creates a durable single-user approval gate before spawn.
	ApprovalRequired bool `yaml:"approval_required,omitempty" json:"approval_required,omitempty"`
}

// RunProfile describes one named execution profile for `agents run`
// (ADR-011 §Run profiles). Command is an argv template: the user request is
// appended as the final argument. No secret values are permitted here; secret
// access stays bound to SecretRefs at session start.
type RunProfile struct {
	// Runner selects the adapter for this profile: shell, tmux or container.
	// Empty inherits the node default (ADR-014).
	Runner string `yaml:"runner,omitempty" json:"runner,omitempty" schemaEnum:",shell,tmux,container"`
	// Command is the argv template to execute. Every element must be
	// non-empty and free of NUL bytes. For agent profiles it is the agent
	// command passed to agentapi after `--`; the user request is appended as
	// its final element.
	Command []string `yaml:"command" json:"command"`
	// Interactive marks tmux profiles that stay attachable after launch.
	Interactive bool `yaml:"interactive,omitempty" json:"interactive,omitempty"`
	// Mode pins the execution mode (ADR-011): current_worktree or
	// isolated_worktree. Empty defers to the launch-time default.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty" schemaEnum:",current_worktree,isolated_worktree"`
	// AgentType turns the profile into a cli_agent profile (ADR-012): the
	// command runs under an external coder/agentapi server. One of claude,
	// codex, gemini, aider, goose, opencode, amp, cursor, copilot, q,
	// amazonq, auggie, custom.
	AgentType string `yaml:"agent_type,omitempty" json:"agent_type,omitempty" schemaEnum:",claude,codex,gemini,aider,goose,opencode,amp,cursor,copilot,q,amazonq,auggie,custom"`
	// AgentAPIPath is the agentapi binary. Default: "agentapi" on PATH.
	AgentAPIPath string `yaml:"agentapi_path,omitempty" json:"agentapi_path,omitempty"`
	// AgentAPIVersion pins the expected agentapi version; required for agent
	// profiles and recorded in the execution snapshot and audit trail.
	AgentAPIVersion string `yaml:"agentapi_version,omitempty" json:"agentapi_version,omitempty"`
	// Provider records the AI provider this profile targets (e.g. anthropic,
	// openai). Optional reproducibility/audit metadata; never a secret.
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"`
	// Model records the model identifier requested from the provider.
	Model string `yaml:"model,omitempty" json:"model,omitempty"`
}

// RunConfig groups fast-run settings. Profiles are optional; when absent,
// `agents run` fails with a clear configuration error instead of guessing.
type RunConfig struct {
	DefaultProfile string                `yaml:"default_profile,omitempty" json:"default_profile,omitempty"`
	Profiles       map[string]RunProfile `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	// HistoryTailLimit bounds the redacted log tail delivered by
	// `agents run --continue` (ADR-013), in bytes. Default 16384; hard cap
	// 65536.
	HistoryTailLimit int `yaml:"history_tail_limit,omitempty" json:"history_tail_limit,omitempty"`
}

// Default returns a valid v1 Config suitable as the generated example.
func Default() Config {
	return Config{
		Version: Version,
		Node: NodeConfig{
			Operator: "local",
		},
		Runner: RunnerConfig{
			Type:    "shell",
			Timeout: "1h",
		},
		Policy: PolicyConfig{
			ApprovalRequired: false,
		},
	}
}

// DecodeYAMLStrict parses YAML into Config rejecting unknown fields. Unknown
// fields are how legacy keys (tasks_branch, pipeline, watchdog, etc.) surface;
// rejecting them is the first line of defense against a parallel legacy model.
func DecodeYAMLStrict(raw []byte) (Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	return cfg, nil
}

// MarshalYAML serializes Config to YAML.
func MarshalYAML(cfg Config) ([]byte, error) {
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal config yaml: %w", err)
	}
	return out, nil
}

// MarshalJSON serializes Config to its canonical JSON representation. This is
// the representation validated against the generated JSON Schema.
func MarshalJSON(cfg Config) ([]byte, error) {
	out, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal config json: %w", err)
	}
	return out, nil
}
