package v1

import (
	"fmt"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"

	"gopkg.in/yaml.v3"
)

// legacyKeys are superseded config keys (ADR-004/005, checkpoint ff6319b).
// They produce a clear rejection rather than a generic unknown-field error.
var legacyKeys = map[string]string{
	"tasks_branch":   "superseded by SQLite/audit state only (plan 005)",
	"pipeline":       "superseded; workflow DAG is a Phase-5 deferral",
	"watchdog":       "superseded by reconciler/liveness supervision",
	"approvals":      "v1 uses singular noun: agents approval (not approvals)",
	"agent_profiles": "superseded by runner/node config (ADR-010)",
	"cli_profiles":   "superseded by runner/node config (ADR-010)",
	"worktree":       "superseded; worktree provisioning is a Phase-2 concern",
}

// Validate checks the decoded Config against v1 business rules. It assumes the
// YAML has already passed strict decode (DecodeYAMLStrict).
func Validate(cfg Config) error {
	if cfg.Version != Version {
		return fmt.Errorf("version must be %d, got %d", Version, cfg.Version)
	}

	if err := validateNode(cfg.Node); err != nil {
		return fmt.Errorf("node: %w", err)
	}
	if err := validateRunner(cfg.Runner); err != nil {
		return fmt.Errorf("runner: %w", err)
	}
	if err := validateRun(cfg.Run); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if err := validateProxy(cfg.Proxy); err != nil {
		return fmt.Errorf("provider_proxy: %w", err)
	}
	return nil
}

func validateRun(r RunConfig) error {
	if len(r.Profiles) == 0 {
		if strings.TrimSpace(r.DefaultProfile) != "" {
			return fmt.Errorf("default_profile %q set without profiles", r.DefaultProfile)
		}
		return nil
	}
	for name, profile := range r.Profiles {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("profile name must not be empty")
		}
		switch profile.Runner {
		case "", "shell", "tmux", "container": // empty inherits the node default (ADR-014)/016
		default:
			return fmt.Errorf("profile %q: runner %q is not supported; only shell and tmux", name, profile.Runner)
		}
		if len(profile.Command) == 0 {
			return fmt.Errorf("profile %q: command argv is required", name)
		}
		for _, arg := range profile.Command {
			if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, '\x00') {
				return fmt.Errorf("profile %q: command contains an empty or NUL-bearing argument", name)
			}
		}
		for field, value := range map[string]string{"provider": profile.Provider, "model": profile.Model} {
			if value == "" {
				continue // optional reference
			}
			if !domain.ValidReferenceToken(value) {
				return fmt.Errorf("profile %q: %s %q must be a reference token (letters, digits, . _ - /; max 128)", name, field, value)
			}
		}
		// Agent-profile rules come first so their precise messages win over
		// the generic interactive/runner pair below.
		if err := validateAgentProfile(name, profile); err != nil {
			return err
		}
		// Interactive consistency is enforced here only when the profile pins
		// an explicit runner; inherited defaults are checked at composition
		// time where the node default is known (ADR-014).
		if profile.Interactive && profile.Runner != "" && profile.Runner != "tmux" {
			return fmt.Errorf("profile %q: interactive requires the tmux runner", name)
		}
		switch profile.Mode {
		case "", "current_worktree", "isolated_worktree":
		default:
			return fmt.Errorf("profile %q: mode %q is not supported; use current_worktree or isolated_worktree", name, profile.Mode)
		}
	}
	if strings.TrimSpace(r.DefaultProfile) != "" {
		if _, ok := r.Profiles[r.DefaultProfile]; !ok {
			return fmt.Errorf("default_profile %q does not reference a defined profile", r.DefaultProfile)
		}
	}
	if r.HistoryTailLimit < 0 || r.HistoryTailLimit > domain.MaxHistoryTailBytes {
		return fmt.Errorf("history_tail_limit %d out of range [0, %d]", r.HistoryTailLimit, domain.MaxHistoryTailBytes)
	}
	return nil
}

func validateNode(n NodeConfig) error {
	if n.Operator != "local" {
		return fmt.Errorf("operator %q is not supported in Phase 0; only \"local\" (single-user); multi-user OIDC/RBAC is deferred", n.Operator)
	}
	return nil
}

func validateRunner(r RunnerConfig) error {
	switch r.Type {
	case "shell", "tmux", "container":
	default:
		return fmt.Errorf("type %q is not supported; only local shell, tmux and container are available; k8s/scion are deferred", r.Type)
	}

	if strings.TrimSpace(r.Timeout) == "" {
		return fmt.Errorf("timeout is required")
	}
	if _, err := time.ParseDuration(r.Timeout); err != nil {
		return fmt.Errorf("timeout %q is not a valid Go duration: %w", r.Timeout, err)
	}
	return validateContainer(r.Container, r.Type == "container")
}

func validateContainer(c ContainerConfig, required bool) error {
	switch c.Binary {
	case "", "docker", "podman":
	default:
		return fmt.Errorf("container.binary %q is not supported; use docker or podman", c.Binary)
	}
	if required && strings.TrimSpace(c.Image) == "" {
		return fmt.Errorf("container.image is required when the container runner is selected")
	}
	if strings.TrimSpace(c.Image) != "" && !validImageToken(c.Image) {
		return fmt.Errorf("container.image %q contains characters outside [A-Za-z0-9.:/_-@]", c.Image)
	}
	if strings.TrimSpace(c.MountTarget) != "" &&
		(!strings.HasPrefix(c.MountTarget, "/") || strings.Contains(c.MountTarget, "..")) {
		return fmt.Errorf("container.mount_target %q must be an absolute in-container path without '..'", c.MountTarget)
	}
	return nil
}

// isLoopbackHTTPBase accepts plain-http base URLs only when the host is the
// local machine, matching the openaicompat adapter rule without importing it
// into the config layer.
func isLoopbackHTTPBase(raw string) bool {
	if !strings.HasPrefix(raw, "http://") {
		return false
	}
	host := strings.TrimPrefix(raw, "http://")
	if i := strings.IndexAny(host, "/"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	switch strings.Trim(host, "[]") {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// validImageToken mirrors the adapter's image reference charset at config
// validation time so misconfiguration fails before bootstrap.
func validImageToken(image string) bool {
	if image == "" || len(image) > 512 {
		return false
	}
	for _, c := range image {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == ':' || c == '/' || c == '_' || c == '-' || c == '@':
		default:
			return false
		}
	}
	return true
}

// CheckLegacyKeys scans raw YAML top-level keys for superseded entries and
// returns a descriptive error. This gives a clearer message than the generic
// strict-decode unknown-field error for well-known legacy keys.
func CheckLegacyKeys(raw []byte) error {
	var topLevel map[string]any
	if err := yaml.Unmarshal(raw, &topLevel); err != nil {
		return fmt.Errorf("parse for legacy key check: %w", err)
	}
	for key := range topLevel {
		if reason, ok := legacyKeys[key]; ok {
			return fmt.Errorf("legacy key %q is not supported: %s", key, reason)
		}
	}
	return nil
}

// validateAgentProfile enforces the cli_agent profile contract (ADR-012):
// agentapi runs as an external process under the shell runner, owns its own
// PTY, and must be version-pinned for reproducible snapshots and audit.
func validateAgentProfile(name string, p RunProfile) error {
	if p.AgentType == "" {
		if p.AgentAPIPath != "" || p.AgentAPIVersion != "" {
			return fmt.Errorf("profile %q: agentapi_path/agentapi_version require agent_type", name)
		}
		return nil
	}
	if !domain.ValidAgentType(p.AgentType) {
		return fmt.Errorf("profile %q: unknown agent_type %q; supported: claude, codex, gemini, aider, goose, opencode, amp, cursor, copilot, q, amazonq, auggie, custom", name, p.AgentType)
	}
	if p.Runner != "shell" {
		return fmt.Errorf("profile %q: agent_type requires the shell runner; agentapi owns its own PTY", name)
	}
	if p.Interactive {
		return fmt.Errorf("profile %q: interactive is not available for agent profiles; conversation happens over the agentapi HTTP surface or attach", name)
	}
	if strings.TrimSpace(p.AgentAPIVersion) == "" {
		return fmt.Errorf("profile %q: agentapi_version is required (pin the tool version for reproducible snapshots)", name)
	}
	if len(p.Command) == 0 {
		return fmt.Errorf("profile %q: command argv (the agent command) is required", name)
	}
	return nil
}

func validateProxy(p ProxyConfig) error {
	// OAuth profiles are declared before providers reference them.
	profileNames := map[string]bool{}
	for _, prof := range p.OAuthProfiles {
		name := strings.TrimSpace(prof.Name)
		if name == "" {
			return fmt.Errorf("oauth_profiles: name must not be empty")
		}
		if profileNames[name] {
			return fmt.Errorf("oauth_profiles: duplicate profile %q", name)
		}
		profileNames[name] = true
		switch prof.Grant {
		case "device", "code_local_callback":
		default:
			return fmt.Errorf("oauth_profiles: profile %q: grant %q is not supported", name, prof.Grant)
		}
		for _, u := range []string{prof.AuthURL, prof.TokenURL} {
			if !strings.HasPrefix(u, "https://") && !isLoopbackHTTPBase(u) {
				return fmt.Errorf("oauth_profiles: profile %q: urls must use https (or loopback http)", name)
			}
		}
		if strings.TrimSpace(prof.ClientID) == "" {
			return fmt.Errorf("oauth_profiles: profile %q: client_id is required", name)
		}
	}

	names := map[string]bool{}
	for _, provider := range p.Providers {
		if strings.TrimSpace(provider.Name) == "" {
			return fmt.Errorf("provider_proxy: provider name must not be empty")
		}
		if names[provider.Name] {
			return fmt.Errorf("provider_proxy: duplicate provider %q", provider.Name)
		}
		names[provider.Name] = true

		// Kind templates fill an omitted base_url; any number of instances
		// per kind is allowed because every entry carries its own credential.
		effectiveURL, urlErr := EffectiveBaseURL(provider.Kind, provider.BaseURL)
		if urlErr != nil {
			return fmt.Errorf("provider_proxy: provider %q: %w", provider.Name, urlErr)
		}
		schemeOK := strings.HasPrefix(effectiveURL, "https://") || isLoopbackHTTPBase(effectiveURL)
		if effectiveURL != "" && !schemeOK {
			return fmt.Errorf("provider_proxy: provider %q base_url must use https (or http on a loopback host)", provider.Name)
		}
		if effectiveURL == "" {
			return fmt.Errorf("provider_proxy: provider %q requires base_url for its kind", provider.Name)
		}
		usingOAuth := strings.TrimSpace(provider.OAuthProfile) != ""
		hasCredRef := strings.TrimSpace(provider.CredentialRef.Scope) != "" &&
			strings.TrimSpace(provider.CredentialRef.ID) != ""
		switch {
		case usingOAuth && !profileNames[provider.OAuthProfile]:
			return fmt.Errorf("provider_proxy: provider %q references unknown oauth profile %q",
				provider.Name, provider.OAuthProfile)
		case !usingOAuth && !hasCredRef:
			return fmt.Errorf("provider_proxy: provider %q needs credential_ref or oauth_profile", provider.Name)
		case hasCredRef && usingOAuth:
			return fmt.Errorf("provider_proxy: provider %q must use either credential_ref or oauth_profile, not both",
				provider.Name)
		}
		for _, model := range provider.Models {
			if !domain.ValidReferenceToken(model) {
				return fmt.Errorf("provider_proxy: provider %q has invalid model reference %q", provider.Name, model)
			}
		}
	}
	// Aliases resolve to configured providers only.
	for alias, aliasCfg := range p.Aliases {
		if !domain.ValidReferenceToken(alias) {
			return fmt.Errorf("provider_proxy: alias %q must be a reference token", alias)
		}
		if len(aliasCfg.Candidates) == 0 {
			return fmt.Errorf("provider_proxy: alias %q requires at least one candidate", alias)
		}
		for _, cand := range aliasCfg.Candidates {
			if !names[cand.Provider] {
				return fmt.Errorf("provider_proxy: alias %q references unknown provider %q", alias, cand.Provider)
			}
			if !domain.ValidReferenceToken(cand.Model) {
				return fmt.Errorf("provider_proxy: alias %q has invalid model reference %q", alias, cand.Model)
			}
		}
	}
	if err := validatePricingBlock(p.Pricing); err != nil {
		return err
	}
	serverNames := map[string]bool{}
	for _, srv := range p.MCPServers {
		if err := validateMCPServer(srv, serverNames); err != nil {
			return err
		}
	}
	return nil
}

func validatePricingBlock(pr ProxyPricingConfig) error {
	if !pr.Enabled {
		return nil
	}
	u := strings.TrimSpace(pr.URL)
	if u == "" {
		return nil
	}
	if !strings.HasPrefix(u, "https://") && !isLoopbackHTTPBase(u) {
		return fmt.Errorf("pricing.url must use https (or http on a loopback host)")
	}
	return nil
}

func validateMCPServer(srv ProxyMCPServerConfig, known map[string]bool) error {
	name := strings.TrimSpace(srv.Name)
	if name == "" {
		return fmt.Errorf("mcp_servers: name must not be empty")
	}
	if known[name] {
		return fmt.Errorf("mcp_servers: duplicate server %q", name)
	}
	known[name] = true
	switch srv.Transport {
	case "stdio":
		if len(srv.Command) == 0 || strings.TrimSpace(srv.Command[0]) == "" {
			return fmt.Errorf("mcp_servers: server %q: command argv is required for stdio transport", name)
		}
		for _, arg := range srv.Command {
			if strings.ContainsRune(arg, '\x00') {
				return fmt.Errorf("mcp_servers: server %q: command contains NUL", name)
			}
		}
		if srv.URL != "" {
			return fmt.Errorf("mcp_servers: server %q: url is invalid for stdio transport", name)
		}
	case "http":
		if len(srv.Command) > 0 {
			return fmt.Errorf("mcp_servers: server %q: command is invalid for http transport", name)
		}
		if !strings.HasPrefix(srv.URL, "https://") && !isLoopbackHTTPBase(srv.URL) {
			return fmt.Errorf("mcp_servers: server %q: url must use https (or http on a loopback host)", name)
		}
	default:
		return fmt.Errorf("mcp_servers: server %q: transport %q is not supported; use stdio or http", name, srv.Transport)
	}
	for _, tool := range srv.AllowedTools {
		if !domain.ValidReferenceToken(tool) {
			return fmt.Errorf("mcp_servers: server %q: tool reference %q invalid", name, tool)
		}
	}
	if srv.CredentialRef != nil && srv.Transport != "http" {
		return fmt.Errorf("mcp_servers: server %q: credential_ref requires the http transport", name)
	}
	return nil
}
