package v1

import (
	"strings"
	"testing"
)

func TestDefaultIsImmediatelyUsableForOpenCodeContainerRuns(t *testing.T) {
	cfg := Default()

	if cfg.Runner.Type != "container" {
		t.Fatalf("default runner = %q, want container", cfg.Runner.Type)
	}
	if cfg.Runner.Container.Binary != "docker" {
		t.Fatalf("default container binary = %q, want docker", cfg.Runner.Container.Binary)
	}
	if cfg.Runner.Container.Image == "" {
		t.Fatal("default container image is empty")
	}
	if !strings.Contains(cfg.Runner.Container.Image, "@sha256:") || strings.Contains(cfg.Runner.Container.Image, ":latest") {
		t.Fatalf("default container image is not an immutable digest reference: %q", cfg.Runner.Container.Image)
	}
	if cfg.Runner.Container.MountTarget != "/workspace" ||
		cfg.Runner.Container.NetworkMode != DefaultContainerNetwork ||
		cfg.Runner.Container.UserNSMode != DefaultContainerUserNS ||
		cfg.Runner.Container.StorageVolume != DefaultContainerVolume ||
		cfg.Runner.Container.AgentAPIPort != DefaultAgentAPIPort ||
		cfg.Runner.Container.AgentAPIHostPort != DefaultAgentAPIPort {
		t.Fatalf("default sandbox contract is incomplete: %+v", cfg.Runner.Container)
	}
	for name, wantImage := range map[string]string{
		"min": DefaultSandboxMinImage,
		"max": DefaultSandboxMaxImage,
	} {
		profile, ok := cfg.Runner.Container.Profiles[name]
		if !ok {
			t.Fatalf("default container profile %q is missing", name)
		}
		if profile.Image != wantImage {
			t.Fatalf("container profile %q image = %q, want %q", name, profile.Image, wantImage)
		}
	}
	if cfg.Run.DefaultProfile != DefaultRunProfile {
		t.Fatalf("default run profile = %q, want %q", cfg.Run.DefaultProfile, DefaultRunProfile)
	}
	for name, wantContainerProfile := range map[string]string{
		"opencode-min": "min",
		"opencode-max": "max",
	} {
		profile, ok := cfg.Run.Profiles[name]
		if !ok {
			t.Fatalf("default run profile %q is missing", name)
		}
		if profile.Runner != "container" || profile.ContainerProfile != wantContainerProfile {
			t.Fatalf("run profile %q = %+v", name, profile)
		}
		if len(profile.Command) != 2 || profile.Command[0] != "opencode" || profile.Command[1] != "run" {
			t.Fatalf("run profile %q command = %v, want [opencode run]", name, profile.Command)
		}
		if profile.Provider != "opencode" || profile.Model != "free" {
			t.Fatalf("run profile %q provider/model = %q/%q, want opencode/free", name, profile.Provider, profile.Model)
		}
		if profile.Mode != "isolated_worktree" {
			t.Fatalf("run profile %q mode = %q, want isolated_worktree", name, profile.Mode)
		}
	}
	if len(cfg.Proxy.Providers) != 0 {
		t.Fatalf("default provider proxy unexpectedly contains providers: %+v", cfg.Proxy.Providers)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("default config is invalid: %v", err)
	}
}

func TestContainerContractFieldsAreDecodedAndValidated(t *testing.T) {
	raw := []byte(`version: 1
node:
  operator: local
runner:
  type: container
  timeout: 1h
  container:
    binary: docker
    image: alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111
    network_mode: bridge
    userns_mode: host
    agentapi_port: 3284
    agentapi_host_port: 3284
    storage_volume: podman-storage
run:
  default_profile: opencode
  profiles:
    opencode:
      runner: container
      command: [opencode, run]
      mode: isolated_worktree
`)
	cfg, err := DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatalf("decode container contract: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("validate container contract: %v", err)
	}
	doc, err := MarshalJSON(cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	for _, marker := range []string{`"network_mode":"bridge"`, `"userns_mode":"host"`, `"agentapi_port":3284`, `"storage_volume":"podman-storage"`} {
		if !strings.Contains(text, marker) {
			t.Fatalf("JSON config omitted contract field %s: %s", marker, text)
		}
	}
}

func TestContainerContractRejectsImplicitHostFallbackAndInvalidUserNamespace(t *testing.T) {
	cfg := Default()
	cfg.Runner.Container.NetworkMode = "host"
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "allow_host_network") {
		t.Fatalf("host network without explicit fallback was accepted: %v", err)
	}
	cfg = Default()
	cfg.Runner.Container.UserNSMode = "keep-id"
	if err := Validate(cfg); err == nil || !strings.Contains(strings.ToLower(err.Error()), "docker") {
		t.Fatalf("Docker keep-id mismatch was accepted: %v", err)
	}

	cfg = Default()
	cfg.Runner.Container.AgentAPIHostPort = cfg.Runner.Container.AgentAPIPort + 1
	cfg.Runner.Container.NetworkMode = "host"
	cfg.Runner.Container.AllowHostNetwork = true
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("host port mismatch was accepted: %v", err)
	}
}

func TestValidateRejectsMutableContainerImageIdentity(t *testing.T) {
	cfg := Default()
	cfg.Runner.Container.Image = "ghcr.io/example/sandbox:latest"
	if err := Validate(cfg); err == nil || !strings.Contains(strings.ToLower(err.Error()), "digest") {
		t.Fatalf("mutable container image was accepted: %v", err)
	}
}

func TestDefaultExampleContainsNoCredentialMaterial(t *testing.T) {
	raw, err := ExampleYAML()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(raw))
	for _, marker := range []string{"api_key", "password", "secret", "token", "credential_ref"} {
		if strings.Contains(text, marker) {
			t.Fatalf("generated defaults contain credential marker %q:\n%s", marker, raw)
		}
	}
}

func TestValidateRejectsUnsafeOrMismatchedContainerProfiles(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{
			name: "unknown container profile",
			mutate: func(cfg *Config) {
				cfg.Run.Profiles[DefaultRunProfile] = RunProfile{
					Runner:           "container",
					Command:          []string{"opencode"},
					ContainerProfile: "missing",
				}
			},
			wantErr: "unknown container profile",
		},
		{
			name: "container image traversal",
			mutate: func(cfg *Config) {
				cfg.Run.Profiles[DefaultRunProfile] = RunProfile{
					Runner:         "container",
					Command:        []string{"opencode"},
					ContainerImage: "../escape",
				}
			},
			wantErr: "image",
		},
		{
			name: "container profile on shell",
			mutate: func(cfg *Config) {
				cfg.Run.Profiles[DefaultRunProfile] = RunProfile{
					Runner:           "shell",
					Command:          []string{"opencode"},
					ContainerProfile: "min",
				}
			},
			wantErr: "requires the container runner",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			err := Validate(cfg)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}
