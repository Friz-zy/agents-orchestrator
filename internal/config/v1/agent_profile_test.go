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

func TestProfileRunnerOptionalInheritance(t *testing.T) {
	yamlBytes := []byte(`
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
run:
  profiles:
    inherit-default:
      command: ["/bin/echo"]
`)
	cfg, err := DecodeYAMLStrict(yamlBytes)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Empty runner inherits the node default; interactive consistency for that
	// combination is enforced at composition time (ADR-014).
	p := cfg.Run.Profiles["inherit-default"]
	if p.Runner != "" {
		t.Fatalf("runner not optional: %q", p.Runner)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("inherited-runner profile rejected: %v", err)
	}

	// An EXPLICIT non-tmux runner with interactive stays a config error.
	bad := strings.Replace(string(yamlBytes),
		`    inherit-default:
      command: ["/bin/echo"]
`,
		`    inherit-default:
      runner: shell
      interactive: true
      command: ["/bin/echo"]
`, 1)
	cfgBad, err := DecodeYAMLStrict([]byte(bad))
	if err != nil {
		t.Fatalf("bad decode: %v", err)
	}
	if err := Validate(cfgBad); err == nil || !strings.Contains(err.Error(), "interactive requires the tmux runner") {
		t.Fatalf("explicit shell+interactive accepted: %v", err)
	}
}

func TestProfileProviderModelReferences(t *testing.T) {
	base := `
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
run:
  profiles:
    p:
      runner: shell
      command: ["/bin/echo"]
      provider: __PROVIDER__
      model: __MODEL__
`
	valid := strings.NewReplacer("__PROVIDER__", "anthropic", "__MODEL__", "claude-sonnet-4/20260210").Replace(base)
	cfg, err := DecodeYAMLStrict([]byte(valid))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("valid references rejected: %v", err)
	}

	rejected := map[string]string{
		"space":       "open ai",
		"secret-like": "sk-live-abc!123",
	}
	for name, model := range rejected {
		yamlBytes := []byte(strings.NewReplacer("__PROVIDER__", "anthropic", "__MODEL__", model).Replace(base))
		cfg, err := DecodeYAMLStrict(yamlBytes)
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		if err := Validate(cfg); err == nil {
			t.Fatalf("%s: invalid reference accepted", name)
		}
	}
}

func TestContainerRunnerConfig(t *testing.T) {
	base := `
version: 1
node:
  operator: local
runner:
  type: container
  timeout: 30m
  container:
    binary: podman
    mount_target: /workspace
`
	// Missing image with the container runner selected must fail.
	cfg, err := DecodeYAMLStrict([]byte(base))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "container.image is required") {
		t.Fatalf("missing image accepted: %v", err)
	}

	valid := base + "    image: localhost/agents@sha256:1111111111111111111111111111111111111111111111111111111111111111\n"
	cfg, err = DecodeYAMLStrict([]byte(valid))
	if err != nil {
		t.Fatalf("valid decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("valid container config rejected: %v", err)
	}

	badBinary := strings.Replace(base, "binary: podman", "binary: nerdctl", 1)
	cfg, _ = DecodeYAMLStrict([]byte(badBinary))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "docker or podman") {
		t.Fatalf("unsupported engine accepted: %v", err)
	}

	badTarget := strings.Replace(base, "mount_target: /workspace", "mount_target: ../escape", 1)
	cfg, _ = DecodeYAMLStrict([]byte(badTarget))
	if err := Validate(cfg); err == nil {
		t.Fatalf("escaping mount target accepted")
	}

	// A profile may select the container runner explicitly.
	withProfile := strings.Replace(valid, "run:", "", 1) // no-op guard
	_ = withProfile
	profileCfg, err := DecodeYAMLStrict([]byte(`
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 30m
  container:
    binary: docker
    image: alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111
run:
  profiles:
    in-container:
      runner: container
      command: ["/bin/sh", "-c"]
      mode: isolated_worktree
`))
	if err != nil {
		t.Fatalf("profile decode: %v", err)
	}
	if err := Validate(profileCfg); err != nil {
		t.Fatalf("container profile rejected: %v", err)
	}
	if p := profileCfg.Run.Profiles["in-container"]; p.Runner != "container" {
		t.Fatalf("profile runner = %q", p.Runner)
	}
}
