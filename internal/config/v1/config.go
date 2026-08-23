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
	Type string `yaml:"type" json:"type" schemaEnum:"shell,tmux"`
	// Timeout is a Go duration string applied to one session attempt.
	Timeout string `yaml:"timeout" json:"timeout"`
}

// PolicyConfig defines the Phase-3 local approval gate.
type PolicyConfig struct {
	// ApprovalRequired creates a durable single-user approval gate before spawn.
	ApprovalRequired bool `yaml:"approval_required,omitempty" json:"approval_required,omitempty"`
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
