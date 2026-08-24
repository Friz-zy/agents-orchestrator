package v1

import (
	"strings"
	"testing"
)

func validAgentProfileYAML() string {
	return `
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
run:
  default_profile: claude-current
  profiles:
    claude-current:
      runner: shell
      command: ["claude", "--dangerously-skip-permissions"]
      mode: current_worktree
      agent_type: claude
      agentapi_path: /usr/local/bin/agentapi
      agentapi_version: v0.4.2
`
}

func TestAgentProfileAcceptsValidConfig(t *testing.T) {
	cfg, err := DecodeYAMLStrict([]byte(validAgentProfileYAML()))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("validate: %v", err)
	}
	p := cfg.Run.Profiles["claude-current"]
	if p.AgentType != "claude" || p.AgentAPIVersion != "v0.4.2" || p.Mode != "current_worktree" {
		t.Fatalf("profile parsed wrong: %+v", p)
	}
}

func TestAgentProfileRejectsInvalidConfigs(t *testing.T) {
	base := validAgentProfileYAML()
	mutations := []struct {
		name    string
		old     string
		new     string
		wantErr string
	}{
		{"missing version", "agentapi_version: v0.4.2", "agentapi_version:", "agentapi_version is required"},
		{"unknown agent type", "agent_type: claude", "agent_type: skynet", "unknown agent_type"},
		{"interactive", "      mode: current_worktree\n", "      mode: current_worktree\n      interactive: true\n", "interactive is not available for agent profiles"},
		{"tmux runner", "runner: shell", "runner: tmux", "requires the shell runner"},
	}
	for _, m := range mutations {
		yamlBytes := []byte(strings.Replace(base, m.old, m.new, 1))
		cfg, err := DecodeYAMLStrict(yamlBytes)
		if err != nil {
			t.Fatalf("%s: decode: %v (yaml=%s)", m.name, err, yamlBytes)
		}
		err = Validate(cfg)
		if err == nil || !strings.Contains(err.Error(), m.wantErr) {
			t.Fatalf("%s: expected error containing %q, got %v", m.name, m.wantErr, err)
		}
	}

	// agentapi fields without agent_type are a confusing half-configuration.
	orphan := strings.Replace(base, "      agent_type: claude\n", "", 1)
	cfg, err := DecodeYAMLStrict([]byte(orphan))
	if err != nil {
		t.Fatalf("orphan decode: %v", err)
	}
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "require agent_type") {
		t.Fatalf("orphan agentapi fields accepted: %v", err)
	}
}
