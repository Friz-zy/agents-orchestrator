package v2

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

func TestParentChildMerge(t *testing.T) {
	base := &ProjectConfig{
		Project: ProjectMeta{Name: "parent", Description: "base desc"},
		Resources: []ResourceConfig{
			{Type: "git_repo", Name: "repo1", URI: "parent-uri"},
		},
		Worktree: &WorktreePolicy{
			Strategy: WorktreeStrategyNone,
			Cleanup:  CleanupKeep,
		},
	}

	override := &ProjectConfig{
		Project: ProjectMeta{Name: "child", Description: "child desc"},
		Resources: []ResourceConfig{
			{Type: "git_repo", Name: "repo1", URI: "child-uri"},
		},
		Worktree: &WorktreePolicy{
			Strategy: WorktreeStrategyProjectWorktree,
			Cleanup:  CleanupOnSuccess,
		},
		Policy: &PolicyConfig{AutoDone: true},
	}

	deepMerge(base, override)

	if base.Project.Name != "child" {
		t.Errorf("Name = %q, want child", base.Project.Name)
	}
	if base.Project.Description != "child desc" {
		t.Errorf("Description = %q, want child desc", base.Project.Description)
	}
	if len(base.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(base.Resources))
	}
	if base.Resources[0].URI != "child-uri" {
		t.Errorf("Resources[0].URI = %q, want child-uri", base.Resources[0].URI)
	}
	if base.Worktree.Strategy != WorktreeStrategyProjectWorktree {
		t.Errorf("Worktree.Strategy = %q, want project_worktree", base.Worktree.Strategy)
	}
	if base.Worktree.Cleanup != CleanupOnSuccess {
		t.Errorf("Worktree.Cleanup = %q, want cleanup_on_success", base.Worktree.Cleanup)
	}
	if base.Policy == nil || !base.Policy.AutoDone {
		t.Error("Policy.AutoDone should be true from child override")
	}
}

func TestParentChildMergePreservesInheritedFields(t *testing.T) {
	base := &ProjectConfig{
		Project: ProjectMeta{Name: "parent", Description: "parent desc"},
		RunnerProfile: &RunnerProfile{
			Type:     "docker",
			Timeout:  "30s",
		},
		Policy: &PolicyConfig{AutoDone: false},
	}

	override := &ProjectConfig{
		Project: ProjectMeta{Name: "child"},
	}

	deepMerge(base, override)

	if base.Project.Name != "child" {
		t.Errorf("Name = %q, want child", base.Project.Name)
	}
	if base.Project.Description != "parent desc" {
		t.Errorf("Description = %q, want parent desc (inherited)", base.Project.Description)
	}
	if base.RunnerProfile == nil {
		t.Fatal("RunnerProfile should be preserved from parent")
	}
	if base.RunnerProfile.Type != "docker" {
		t.Errorf("RunnerProfile.Type = %q, want docker", base.RunnerProfile.Type)
	}
	if base.Policy == nil || base.Policy.AutoDone {
		t.Error("Policy.AutoDone should remain false from base")
	}
}

func TestDeprecatedKeyRejection(t *testing.T) {
	tests := []string{
		"tasks_branch",
		"pipeline",
		"watchdog",
	}

	for _, key := range tests {
		t.Run(key, func(t *testing.T) {
			raw := []byte(key + ":\n  foo: bar\n")
			err := ValidateDeprecatedKeys(raw)
			if err == nil {
				t.Errorf("ValidateDeprecatedKeys for %q should return error", key)
			}
			if !strings.Contains(err.Error(), key) {
				t.Errorf("error %q should contain deprecated key %q", err.Error(), key)
			}
		})
	}

	raw := []byte("project:\n  name: test\n")
	if err := ValidateDeprecatedKeys(raw); err != nil {
		t.Errorf("ValidateDeprecatedKeys for valid config should not error: %v", err)
	}
}

func TestUnknownKeyRejection(t *testing.T) {
	raw := []byte(`
project:
  name: test
unknown_top_level_key: foo
another_unknown: bar
`)
	err := ValidateKnownFields(raw)
	if err == nil {
		t.Fatal("ValidateKnownFields should return error for unknown keys")
	}
	if !strings.Contains(err.Error(), "unknown_top_level_key") &&
		!strings.Contains(err.Error(), "another_unknown") &&
		!strings.Contains(err.Error(), "not found") {
		t.Errorf("error %q should mention unknown key", err.Error())
	}

	validRaw := []byte(`project:
  name: test
  description: sample
`)
	if err := ValidateKnownFields(validRaw); err != nil {
		t.Errorf("ValidateKnownFields for valid config should not error: %v", err)
	}
}

func TestEmptyBinaryRejection(t *testing.T) {
	cfg := &ProjectConfig{
		CLIProfiles: []CLIProfile{
			{
				Kind:   CLIKindKilo,
				Binary: "",
				Launch: CLIProfileLaunch{Template: "{{binary}}"},
			},
		},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("validate should reject empty binary in CLIProfile")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "empty binary") {
		t.Errorf("error %q should mention empty binary", err.Error())
	}
}

func TestEmptyBinaryRejectionWhitespaceOnly(t *testing.T) {
	cfg := &ProjectConfig{
		CLIProfiles: []CLIProfile{
			{
				Kind:   CLIKindKilo,
				Binary: "   ",
				Launch: CLIProfileLaunch{Template: "{{binary}}"},
			},
		},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("validate should reject whitespace-only binary in CLIProfile")
	}
}

func TestMissingResultCollectorInAutonomousMode(t *testing.T) {
	cfg := &ProjectConfig{
		AgentProfile: &AgentProfileConfig{DefaultMode: "autonomous"},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("validate should reject autonomous agent profile without result collector")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "result_collector") {
		t.Errorf("error %q should mention result collector", err.Error())
	}
}

func TestAutonomousModeWithResultCollectorPasses(t *testing.T) {
	cfg := &ProjectConfig{
		AgentProfile: &AgentProfileConfig{DefaultMode: "autonomous"},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Errorf("validate should pass with result collector: %v", err)
	}
}

func TestInteractiveModeWithoutResultCollectorPasses(t *testing.T) {
	cfg := &ProjectConfig{
		AgentProfile: &AgentProfileConfig{DefaultMode: "interactive"},
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Errorf("validate should pass for interactive mode without result collector: %v", err)
	}
}

func TestFullHomeMountRejection(t *testing.T) {
	tests := []string{"/", "/home", "/home/user", "$HOME"}

	for _, mnt := range tests {
		t.Run("mount="+mnt, func(t *testing.T) {
			cfg := &ProjectConfig{
				RunnerProfile: &RunnerProfile{
					Type:   "docker",
					Mounts: []string{mnt},
				},
			}
			err := ValidateConfig(cfg)
			if err == nil {
				t.Fatalf("validate should reject full-home mount %q", mnt)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "full-home") {
				t.Errorf("error %q should mention full-home mount", err.Error())
			}
		})
	}
}

func TestCredentialDirectoryMountRejection(t *testing.T) {
	home := os.Getenv("HOME")
	credPaths := []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".aws"),
		filepath.Join(home, ".docker"),
	}

	for _, credPath := range credPaths {
		t.Run(credPath, func(t *testing.T) {
			cfg := &ProjectConfig{
				RunnerProfile: &RunnerProfile{
					Type:   "docker",
					Mounts: []string{credPath},
				},
			}
			err := ValidateConfig(cfg)
			if err == nil {
				t.Fatalf("validate should reject credential mount %q", credPath)
			}
		})
	}
}

func TestWorktreeResourceReference(t *testing.T) {
	cfg := &ProjectConfig{
		Worktree: &WorktreePolicy{
			Strategy: WorktreeStrategyProjectWorktree,
			Resource: "missing-resource",
			Cleanup:  CleanupKeep,
		},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("validate should reject worktree with missing resource reference")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error %q should mention resource not found", err.Error())
	}

	cfg.Resources = append(cfg.Resources, ResourceConfig{
		Type: "git_repo",
		Name: "missing-resource",
		URI:  "https://example.com/repo.git",
	})
	if err := ValidateConfig(cfg); err != nil {
		t.Errorf("validate should pass when resource exists: %v", err)
	}
}

func TestWorktreeReusePolicyValidation(t *testing.T) {
	tests := []struct {
		name    string
		policy  ReusePolicy
		wantErr bool
	}{
		{"empty_defaults_to_deny_dirty", "", false},
		{"deny_dirty", ReusePolicyDenyDirty, false},
		{"warn_dirty", ReusePolicyWarnDirty, false},
		{"allow", ReusePolicyAllow, false},
		{"invalid", ReusePolicy("unknown"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &ProjectConfig{
				Resources: []ResourceConfig{
					{Type: "git_repo", Name: "repo", URI: "."},
				},
				Worktree: &WorktreePolicy{
					Strategy:    WorktreeStrategyProjectWorktree,
					Resource:    "repo",
					Cleanup:     CleanupKeep,
					ReusePolicy: tt.policy,
				},
			}
			err := ValidateConfig(cfg)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for reuse_policy %q, got nil", tt.policy)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for reuse_policy %q: %v", tt.policy, err)
			}
		})
	}
}

func TestSecretNotInSnapshotJSON(t *testing.T) {
	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"secret/API_KEY", "secret/DB_PASSWORD"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}

	sanitized := cfg.sanitizeForSnapshot()
	configJSON, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}

	jsonStr := string(configJSON)

	if !strings.Contains(jsonStr, "secret/API_KEY") {
		t.Error("snapshot JSON should contain secret reference metadata (secret/API_KEY)")
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(configJSON, &parsed); err != nil {
		t.Fatalf("unmarshal snapshot JSON: %v", err)
	}

	forbiddenPlaintextSecrets := []string{
		"ghp_",
		"sk-",
		"AKIA",
		"api_key_",
	}
	for _, pattern := range forbiddenPlaintextSecrets {
		if strings.Contains(jsonStr, pattern) {
			t.Errorf("snapshot JSON must not contain secret pattern: %s", pattern)
		}
	}
}

func TestSecretRefURIPreservedInSnapshot(t *testing.T) {
	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "ref-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"secret://project/GITHUB_TOKEN", "secret://project/DB_PASSWORD"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}

	sanitized := cfg.sanitizeForSnapshot()
	configJSON, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	jsonStr := string(configJSON)

	for _, ref := range []string{"secret://project/GITHUB_TOKEN", "secret://project/DB_PASSWORD"} {
		if !strings.Contains(jsonStr, ref) {
			t.Errorf("snapshot JSON should contain secret reference URI %q", ref)
		}
	}

	var parsed struct {
		AgentProfile *struct {
			SecretRefs []string `json:"SecretRefs"`
		} `json:"AgentProfile"`
	}
	if err := json.Unmarshal(configJSON, &parsed); err != nil {
		t.Fatalf("unmarshal snapshot JSON: %v", err)
	}

	for _, ref := range parsed.AgentProfile.SecretRefs {
		if !strings.HasPrefix(ref, "secret://") {
			t.Errorf("SecretRefs entry %q should use secret:// URI prefix, not a plaintext value", ref)
		}
	}

	cfgWithPlaintext := &ProjectConfig{
		Project: ProjectMeta{Name: "leak-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"ghp_abcdef123456"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}

	sanitizedPlaintext := cfgWithPlaintext.sanitizeForSnapshot()
	leakJSON, err := json.Marshal(sanitizedPlaintext)
	if err != nil {
		t.Fatalf("marshal config with plaintext secret: %v", err)
	}
	if strings.Contains(string(leakJSON), "ghp_abcdef123456") {
		t.Error("snapshot JSON must not contain plaintext GitHub token; SecretRefs should only hold secret:// references, not raw values")
	}
}

func TestSecretPatternsNotInSnapshotJSON(t *testing.T) {
	secretPatterns := []struct {
		name    string
		pattern string
	}{
		{"github_pat", "ghp_"},
		{"openai_sk", "sk-"},
		{"aws_access_key", "AKIA0MGDSHUFLEGL7MXT"},
		{"generic_api_key", "api_key_"},
	}

	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "pattern-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"secret://project/GITHUB_TOKEN", "secret://project/OPENAI_KEY"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}

	sanitized := cfg.sanitizeForSnapshot()
	configJSON, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	jsonStr := string(configJSON)

	for _, sp := range secretPatterns {
		if strings.Contains(jsonStr, sp.pattern) {
			t.Errorf("snapshot JSON must not contain %s pattern %q", sp.name, sp.pattern)
		}
	}

	cfgLeaked := &ProjectConfig{
		Project: ProjectMeta{Name: "leak-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"secret://project/GITHUB_TOKEN"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
		RunnerProfile: &RunnerProfile{
			Type: "docker",
			Env: RunnerEnvConfig{
				Injected: map[string]string{
					"GITHUB_TOKEN": "ghp_leaked_token_value_12345",
				},
			},
		},
	}

	sanitizedLeak := cfgLeaked.sanitizeForSnapshot()
	leakedJSON, err := json.Marshal(sanitizedLeak)
	if err != nil {
		t.Fatalf("marshal config with leaked secret: %v", err)
	}

	leakedStr := string(leakedJSON)
	if strings.Contains(leakedStr, "ghp_") {
		t.Error("snapshot JSON must not contain plaintext GitHub token patterns in injected env vars")
	}
	if strings.Contains(leakedStr, "ghp_leaked_token_value_12345") {
		t.Error("snapshot JSON must not contain the actual leaked secret value")
	}
}

func TestSecretSnapshotImmutability(t *testing.T) {
	store := &snapshotTestStore{
		snapshots: make(map[string]*domain.EffectiveConfigSnapshot),
		sources:   make(map[string]*domain.ConfigSource),
	}

	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "immut-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "autonomous",
			SecretRefs:  []string{"secret://project/GITHUB_TOKEN"},
		},
		ResultCollectors: []ResultCollectorConfig{
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}

	sources := []domain.ConfigSource{
		{ID: "src-immut-001", SourceType: domain.ConfigSourceTypeFile, SourcePath: "/test/path"},
	}

	id, err := SnapshotConfig(context.Background(), store, "proj-immut", sources, cfg)
	if err != nil {
		t.Fatalf("SnapshotConfig: %v", err)
	}

	saved := store.snapshots[id]
	originalJSON := saved.ResolvedConfig

	cfg.Project.Name = "mutated-name"
	cfg.AgentProfile.SecretRefs = []string{"secret://project/MODIFIED_SECRET"}

	id2, err := SnapshotConfig(context.Background(), store, "proj-immut", sources, cfg)
	if err != nil {
		t.Fatalf("SnapshotConfig after modification: %v", err)
	}
	if id2 == id {
		t.Error("snapshot IDs should differ when config changes")
	}

	reRead := store.snapshots[id]
	if reRead.ResolvedConfig != originalJSON {
		t.Error("original snapshot must remain unchanged after config mutation")
	}

	if strings.Contains(originalJSON, "mutated-name") {
		t.Error("original snapshot must not contain mutations applied after snapshot creation")
	}
	if strings.Contains(originalJSON, "MODIFIED_SECRET") {
		t.Error("original snapshot must not contain secret ref changes applied after snapshot creation")
	}
}

func TestSecretRefsStoredAsReferences(t *testing.T) {
	refs := []string{
		"secret://project/GITHUB_TOKEN",
		"secret://project/OPENAI_API_KEY",
		"secret://vault/prod/db_password",
	}

	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "ref-format-test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "interactive",
			SecretRefs:  refs,
		},
	}

	sanitized := cfg.sanitizeForSnapshot()
	configJSON, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}

	var parsed struct {
		AgentProfile *struct {
			SecretRefs []string `json:"SecretRefs"`
		} `json:"AgentProfile"`
	}
	if err := json.Unmarshal(configJSON, &parsed); err != nil {
		t.Fatalf("unmarshal snapshot JSON: %v", err)
	}

	if parsed.AgentProfile == nil {
		t.Fatal("AgentProfile should not be nil in snapshot")
	}

	if len(parsed.AgentProfile.SecretRefs) != len(refs) {
		t.Fatalf("SecretRefs count = %d, want %d", len(parsed.AgentProfile.SecretRefs), len(refs))
	}

	for i, ref := range parsed.AgentProfile.SecretRefs {
		if ref != refs[i] {
			t.Errorf("SecretRefs[%d] = %q, want %q", i, ref, refs[i])
		}
		if !strings.HasPrefix(ref, "secret://") {
			t.Errorf("SecretRefs[%d] = %q, must start with secret:// URI scheme", i, ref)
		}
	}

	jsonStr := string(configJSON)
	for _, ref := range refs {
		if !strings.Contains(jsonStr, ref) {
			t.Errorf("snapshot JSON must contain exact secret reference URI %q", ref)
		}
	}
}

func TestValidateDeprecatedKeysValidConfig(t *testing.T) {
	raw := []byte(`project:
  name: valid-project
resources:
  - type: git_repo
    name: my-repo
    uri: https://github.com/example/repo.git
`)
	if err := ValidateDeprecatedKeys(raw); err != nil {
		t.Errorf("ValidateDeprecatedKeys for valid config should not error: %v", err)
	}
}

func TestSnapshotImmutable(t *testing.T) {
	store := &snapshotTestStore{
		snapshots: make(map[string]*domain.EffectiveConfigSnapshot),
		sources:   make(map[string]*domain.ConfigSource),
	}

	cfg := &ProjectConfig{
		Project: ProjectMeta{Name: "test-proj"},
		AgentProfile: &AgentProfileConfig{
			DefaultMode: "interactive",
			Permissions:  []string{"read", "write"},
		},
	}

	sources := []domain.ConfigSource{
		{ID: "src-001", SourceType: domain.ConfigSourceTypeFile, SourcePath: "/test/path"},
	}

	id, err := SnapshotConfig(context.Background(), store, "proj-1", sources, cfg)
	if err != nil {
		t.Fatalf("SnapshotConfig: %v", err)
	}
	if id == "" {
		t.Fatal("snapshot ID should not be empty")
	}

	saved, ok := store.snapshots[id]
	if !ok {
		t.Fatalf("snapshot %q not found in store", id)
	}

	originalConfigJSON := saved.ResolvedConfig

	cfg.Project.Name = "modified-name"
	cfg.AgentProfile.Permissions = []string{"admin"}

	id2, err := SnapshotConfig(context.Background(), store, "proj-1", sources, cfg)
	if err != nil {
		t.Fatalf("SnapshotConfig after modification: %v", err)
	}
	if id2 == id {
		t.Error("snapshot IDs should differ when config changes")
	}

	saved2 := store.snapshots[id2]
	if saved2.ResolvedConfig == originalConfigJSON {
		t.Error("new snapshot should differ from original")
	}

	reRead, ok := store.snapshots[id]
	if !ok {
		t.Fatalf("original snapshot %q should still exist", id)
	}
	if reRead.ResolvedConfig != originalConfigJSON {
		t.Error("original snapshot content should be immutable")
	}
}

func TestWorkflowEmptyIDRejection(t *testing.T) {
	cfg := &ProjectConfig{
		Workflows: []WorkflowConfig{
			{ID: "", Name: "no-id-workflow"},
		},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("validate should reject workflow with empty id")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "empty id") {
		t.Errorf("error %q should mention empty id", err.Error())
	}
}

func TestValidateResultCollectorConfigUnknownType(t *testing.T) {
	rc := &ResultCollectorConfig{Type: "unknown_type"}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject unknown collector type")
	}
	if !strings.Contains(err.Error(), "unknown collector type") {
		t.Errorf("error %q should mention unknown collector type", err.Error())
	}
}

func TestValidateResultCollectorConfigEmptyType(t *testing.T) {
	rc := &ResultCollectorConfig{}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject empty collector type")
	}
	if !strings.Contains(err.Error(), "collector type is required") {
		t.Errorf("error %q should mention type is required", err.Error())
	}
}

func TestValidateResultCollectorConfigResultFileRequiresPath(t *testing.T) {
	rc := &ResultCollectorConfig{Type: "result_file"}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject result_file without path")
	}
	if !strings.Contains(err.Error(), "result_file collector requires path") {
		t.Errorf("error %q should mention path required", err.Error())
	}
}

func TestValidateResultCollectorConfigResultFileWithPath(t *testing.T) {
	rc := &ResultCollectorConfig{Type: "result_file", Path: "/tmp/result.json"}
	if err := ValidateResultCollectorConfig(rc, "result_collectors[0]"); err != nil {
		t.Errorf("should accept result_file with path: %v", err)
	}
}

func TestValidateResultCollectorConfigChainRequiresCollectors(t *testing.T) {
	rc := &ResultCollectorConfig{Type: "chain"}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject chain without nested collectors")
	}
	if !strings.Contains(err.Error(), "chain collector must have at least one nested collector") {
		t.Errorf("error %q should mention chain requires collectors", err.Error())
	}
}

func TestValidateResultCollectorConfigChainWithNestedCollectors(t *testing.T) {
	rc := &ResultCollectorConfig{
		Type: "chain",
		Collectors: []ResultCollectorConfig{
			{Type: "exit_code"},
			{Type: "result_file", Path: "/tmp/result.json"},
		},
	}
	if err := ValidateResultCollectorConfig(rc, "result_collectors[0]"); err != nil {
		t.Errorf("should accept chain with valid nested collectors: %v", err)
	}
}

func TestValidateResultCollectorConfigChainRejectsInvalidNested(t *testing.T) {
	rc := &ResultCollectorConfig{
		Type: "chain",
		Collectors: []ResultCollectorConfig{
			{Type: "invalid_type"},
		},
	}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject chain with invalid nested collector type")
	}
	if !strings.Contains(err.Error(), "unknown collector type") {
		t.Errorf("error %q should mention unknown collector type", err.Error())
	}
}

func TestValidateResultCollectorConfigInvalidRequiredForModes(t *testing.T) {
	rc := &ResultCollectorConfig{
		Type:             "exit_code",
		RequiredForModes: []string{"autonomous", "invalid_mode"},
	}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject invalid required_for_modes value")
	}
	if !strings.Contains(err.Error(), "invalid mode") {
		t.Errorf("error %q should mention invalid mode", err.Error())
	}
}

func TestValidateResultCollectorConfigInvalidOptionalForModes(t *testing.T) {
	rc := &ResultCollectorConfig{
		Type:             "exit_code",
		OptionalForModes: []string{"interactive", "bad_mode"},
	}
	err := ValidateResultCollectorConfig(rc, "result_collectors[0]")
	if err == nil {
		t.Fatal("should reject invalid optional_for_modes value")
	}
	if !strings.Contains(err.Error(), "invalid mode") {
		t.Errorf("error %q should mention invalid mode", err.Error())
	}
}

func TestValidateResultCollectorConfigValidModes(t *testing.T) {
	rc := &ResultCollectorConfig{
		Type:             "exit_code",
		RequiredForModes: []string{"autonomous"},
		OptionalForModes: []string{"interactive"},
	}
	if err := ValidateResultCollectorConfig(rc, "result_collectors[0]"); err != nil {
		t.Errorf("should accept valid modes: %v", err)
	}
}

func TestValidateResultCollectorConfigAllValidTypes(t *testing.T) {
	for _, typ := range []string{"result_file", "json_stdout", "exit_code", "protocol", "export"} {
		rc := &ResultCollectorConfig{Type: typ}
		if typ == "result_file" {
			rc.Path = "/tmp/result.json"
		}
		if err := ValidateResultCollectorConfig(rc, "result_collectors[0]"); err != nil {
			t.Errorf("type %q should be valid: %v", typ, err)
		}
	}
}

type snapshotTestStore struct {
	storage.Store
	snapshots map[string]*domain.EffectiveConfigSnapshot
	sources   map[string]*domain.ConfigSource
}

func (s *snapshotTestStore) CreateConfigSnapshot(ctx context.Context, snapshot *domain.EffectiveConfigSnapshot) error {
	s.snapshots[snapshot.ID] = snapshot
	return nil
}

func (s *snapshotTestStore) CreateConfigSource(ctx context.Context, source *domain.ConfigSource) error {
	s.sources[source.ID] = source
	return nil
}
