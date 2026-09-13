package v1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := Validate(cfg); err != nil {
		t.Fatalf("Default() config should be valid: %v", err)
	}
}

func TestDecodeYAMLStrictExample(t *testing.T) {
	raw, err := ExampleYAML()
	if err != nil {
		t.Fatalf("ExampleYAML: %v", err)
	}
	cfg, err := DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatalf("decode example yaml: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("validate decoded example: %v", err)
	}
	if cfg.Version != Version {
		t.Errorf("version = %d, want %d", cfg.Version, Version)
	}
	if cfg.Node.Operator != "local" {
		t.Errorf("operator = %q, want local", cfg.Node.Operator)
	}
	if cfg.Runner.Type != "container" {
		t.Errorf("runner type = %q, want container", cfg.Runner.Type)
	}
}

func TestDecodeRejectsUnknownField(t *testing.T) {
	// Legacy key should be rejected by strict decode.
	raw := []byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: shell\n  timeout: 1h\npipeline: true\n")
	if _, err := DecodeYAMLStrict(raw); err == nil {
		t.Fatal("expected error for unknown field 'pipeline', got nil")
	}
}

func TestCheckLegacyKeys(t *testing.T) {
	cases := []struct {
		key   string
		yesno bool
	}{
		{"tasks_branch", true},
		{"pipeline", true},
		{"watchdog", true},
		{"approvals", true},
		{"agent_profiles", true},
		{"cli_profiles", true},
		{"worktree", true},
		{"version", false},
		{"node", false},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			raw := []byte(tc.key + ": foo\n")
			err := CheckLegacyKeys(raw)
			if tc.yesno && err == nil {
				t.Errorf("expected legacy key %q to be rejected", tc.key)
			}
			if !tc.yesno && err != nil {
				t.Errorf("key %q should not be rejected: %v", tc.key, err)
			}
		})
	}
}

func TestValidateRejectsWrongVersion(t *testing.T) {
	cfg := Default()
	cfg.Version = 2
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for version 2")
	}
}

func TestValidateRejectsUnsupportedOperator(t *testing.T) {
	cfg := Default()
	cfg.Node.Operator = "multi-user"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for non-local operator")
	}
}

func TestValidateRejectsUnsupportedRunnerType(t *testing.T) {
	for _, rt := range []string{"kubernetes", "scion", ""} {
		t.Run(rt, func(t *testing.T) {
			cfg := Default()
			cfg.Runner.Type = rt
			if err := Validate(cfg); err == nil {
				t.Errorf("expected error for runner type %q", rt)
			}
		})
	}
}

func TestValidateRejectsInvalidTimeout(t *testing.T) {
	cfg := Default()
	cfg.Runner.Timeout = "not-a-duration"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for invalid timeout")
	}
}

func TestValidateRejectsEmptyTimeout(t *testing.T) {
	cfg := Default()
	cfg.Runner.Timeout = ""
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for empty timeout")
	}
}

func TestValidateRejectsUnboundedContainerTimeout(t *testing.T) {
	for _, timeout := range []string{"0s", "25h"} {
		t.Run(timeout, func(t *testing.T) {
			cfg := Default()
			cfg.Runner.Timeout = timeout
			if err := Validate(cfg); err == nil {
				t.Fatalf("container timeout %q was accepted", timeout)
			}
		})
	}
}

func TestValidateAcceptsApprovalRequired(t *testing.T) {
	cfg := Default()
	cfg.Policy.ApprovalRequired = true
	if err := Validate(cfg); err != nil {
		t.Fatalf("approval policy must be enforced rather than rejected: %v", err)
	}
}

func TestJSONSchemaRoundTrip(t *testing.T) {
	// The generated example's JSON representation must pass the generated
	// JSON Schema — this is the Phase-0 exit criterion.
	raw, err := ExampleYAML()
	if err != nil {
		t.Fatalf("ExampleYAML: %v", err)
	}
	cfg, err := DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	jsonDoc, err := MarshalJSON(cfg)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	if err := ValidateAgainstSchema(jsonDoc); err != nil {
		t.Fatalf("json representation failed schema validation: %v", err)
	}
}

func TestJSONSchemaRejectsUnknownProperty(t *testing.T) {
	// Inject an unknown key into the JSON and verify the schema validator
	// rejects it (additionalProperties: false).
	raw, err := ExampleYAML()
	if err != nil {
		t.Fatalf("ExampleYAML: %v", err)
	}
	cfg, err := DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	jsonDoc, err := MarshalJSON(cfg)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(jsonDoc, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	m["pipeline"] = true
	tampered, _ := json.Marshal(m)
	if err := ValidateAgainstSchema(tampered); err == nil {
		t.Fatal("expected schema validation to reject unknown property 'pipeline'")
	}
}

func TestJSONSchemaRejectsInvalidEnum(t *testing.T) {
	cfg := Default()
	cfg.Runner.Type = "kubernetes"
	jsonDoc, err := MarshalJSON(cfg)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	err = ValidateAgainstSchema(jsonDoc)
	if err == nil || !strings.Contains(err.Error(), "shell") {
		t.Fatalf("expected schema validation to reject enum 'docker', got: %v", err)
	}
}

func TestMarshalJSONSchemaProducesValidJSON(t *testing.T) {
	doc, err := MarshalJSONSchema()
	if err != nil {
		t.Fatalf("MarshalJSONSchema: %v", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(doc, &schema); err != nil {
		t.Fatalf("generated schema is not valid JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Errorf("schema root type = %v, want object", schema["type"])
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema has no properties")
	}
	if _, ok := props["version"]; !ok {
		t.Error("schema missing 'version' property")
	}
	if _, ok := props["node"]; !ok {
		t.Error("schema missing 'node' property")
	}
}
