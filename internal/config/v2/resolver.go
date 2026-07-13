package v2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
	"gopkg.in/yaml.v3"
)

var knownCredentialPaths = []string{
	".ssh",
	".gnupg",
	".aws",
	".gcloud",
	".azure",
	".config/gh",
	".docker",
	".gitconfig",
	".git-credentials",
}

// DataDir returns the only root used for local orchestrator state. Tests and
// service deployments may override it with AGENTS_DATA_DIR; callers must not
// derive state paths from the process working directory.
func DataDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("AGENTS_DATA_DIR")); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".agents"), nil
}

func ResolveProjectConfig(ctx context.Context, store storage.Store, projectID string) (*ProjectConfig, []domain.ConfigSource, error) {
	chain, err := store.GetProjectChain(ctx, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve project chain: %w", err)
	}

	seen := make(map[string]bool)
	for _, project := range chain {
		if seen[project.ID] {
			return nil, nil, fmt.Errorf("config loop detected: project %s appears twice in chain", project.ID)
		}
		seen[project.ID] = true
	}

	maxDepth := domain.MaxParentDepth
	cfg := &ProjectConfig{}
	var sources []domain.ConfigSource

	for _, project := range chain {
		projectCfg, src, err := loadProjectConfig(project.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("load config for project %q: %w", project.ID, err)
		}
		if projectCfg == nil {
			continue
		}
		if projectCfg.Project.MaxParentDepth > 0 && projectCfg.Project.MaxParentDepth < maxDepth {
			maxDepth = projectCfg.Project.MaxParentDepth
		}
		sources = append(sources, src)
		deepMerge(cfg, projectCfg)
	}

	if len(chain) > maxDepth+1 {
		return nil, sources, fmt.Errorf("parent chain depth %d exceeds max_parent_depth %d", len(chain)-1, maxDepth)
	}

	if err := ValidateConfig(cfg); err != nil {
		return nil, sources, fmt.Errorf("validate resolved config: %w", err)
	}

	return cfg, sources, nil
}

func loadProjectConfig(projectID string) (*ProjectConfig, domain.ConfigSource, error) {
	dataDir, err := DataDir()
	if err != nil {
		return nil, domain.ConfigSource{}, err
	}

	path := filepath.Join(dataDir, "projects", projectID, "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, domain.ConfigSource{}, nil
		}
		return nil, domain.ConfigSource{}, fmt.Errorf("read config: %w", err)
	}

	if err := ValidateDeprecatedKeys(data); err != nil {
		return nil, domain.ConfigSource{}, err
	}
	if err := ValidateKnownFields(data); err != nil {
		return nil, domain.ConfigSource{}, err
	}

	hash := sha256.Sum256(data)
	id, err := idpkg.New()
	if err != nil {
		return nil, domain.ConfigSource{}, fmt.Errorf("generate source id: %w", err)
	}

	source := domain.ConfigSource{
		ID:          id,
		SourceType:  domain.ConfigSourceTypeFile,
		SourcePath:  path,
		ContentHash: hex.EncodeToString(hash[:]),
		CreatedAt:   time.Now(),
	}

	var cfg ProjectConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, source, fmt.Errorf("parse config: %w", err)
	}
	return &cfg, source, nil
}

func SnapshotConfig(ctx context.Context, store storage.Store, projectID string, sources []domain.ConfigSource, cfg *ProjectConfig) (string, error) {
	sanitized := cfg.sanitizeForSnapshot()
	configJSON, err := json.Marshal(sanitized)
	if err != nil {
		return "", fmt.Errorf("marshal config: %w", err)
	}

	sourceIDs := make([]string, len(sources))
	for i, src := range sources {
		sourceIDs[i] = src.ID
	}

	sourceIDsJSON, _ := json.Marshal(sourceIDs)

	snapshotID, err := idpkg.New()
	if err != nil {
		return "", fmt.Errorf("generate snapshot id: %w", err)
	}

	snapshot := &domain.EffectiveConfigSnapshot{
		ID:             snapshotID,
		ProjectID:      projectID,
		SourceIDs:      string(sourceIDsJSON),
		ResolvedConfig: string(configJSON),
		CreatedAt:      time.Now(),
	}

	if err := store.CreateConfigSnapshot(ctx, snapshot); err != nil {
		return "", fmt.Errorf("persist snapshot: %w", err)
	}

	for _, src := range sources {
		src.ProjectID = projectID
		if err := store.CreateConfigSource(ctx, &src); err != nil {
			return snapshot.ID, fmt.Errorf("persist source %q: %w", src.ID, err)
		}
	}

	return snapshot.ID, nil
}

func deepMerge(base, override *ProjectConfig) {
	if override == nil {
		return
	}

	if override.Project.Name != "" {
		base.Project.Name = override.Project.Name
	}
	if override.Project.Description != "" {
		base.Project.Description = override.Project.Description
	}
	if override.Project.ParentID != "" {
		base.Project.ParentID = override.Project.ParentID
	}

	if len(override.Resources) > 0 {
		base.Resources = override.Resources
	}
	if len(override.Workflows) > 0 {
		base.Workflows = override.Workflows
	}
	if len(override.CLIProfiles) > 0 {
		base.CLIProfiles = override.CLIProfiles
	}
	if len(override.ResultCollectors) > 0 {
		base.ResultCollectors = override.ResultCollectors
	}

	if override.Worktree != nil {
		base.Worktree = override.Worktree
	}
	if override.RunnerProfile != nil {
		base.RunnerProfile = override.RunnerProfile
	}
	if override.AgentProfile != nil {
		base.AgentProfile = override.AgentProfile
	}
	if override.Policy != nil {
		base.Policy = override.Policy
	}

	if len(override.AgentRoleTemplates) > 0 {
		if base.AgentRoleTemplates == nil {
			base.AgentRoleTemplates = make(map[string]AgentRoleTemplateRef)
		}
		for k, v := range override.AgentRoleTemplates {
			base.AgentRoleTemplates[k] = v
		}
	}
}

func ValidateConfig(cfg *ProjectConfig) error {
	for _, cli := range cfg.CLIProfiles {
		if strings.TrimSpace(cli.Binary) == "" {
			return fmt.Errorf("cli_profile %q has empty binary", cli.Kind)
		}
	}

	if cfg.RunnerProfile != nil {
		for _, mnt := range cfg.RunnerProfile.Mounts {
			if mnt == "/" || mnt == "/home" || strings.HasPrefix(mnt, "/home/") || mnt == "$HOME" {
				return fmt.Errorf("runner_profile mount %q is an implicit full-home mount; rejected", mnt)
			}
			for _, credPath := range knownCredentialPaths {
				fullPath := filepath.Join(os.Getenv("HOME"), credPath)
				if mnt == fullPath || strings.HasPrefix(mnt, fullPath+"/") {
					return fmt.Errorf("runner_profile mount %q includes known credential directory %q; rejected", mnt, credPath)
				}
				if mnt == credPath || strings.Contains(mnt, credPath) {
					return fmt.Errorf("runner_profile mount %q references known credential path %q; rejected", mnt, credPath)
				}
			}
		}
	}

	if cfg.AgentProfile != nil && cfg.AgentProfile.DefaultMode == "autonomous" {
		hasCollector := false
		if len(cfg.ResultCollectors) > 0 {
			for _, rc := range cfg.ResultCollectors {
				if rc.Type != "" {
					hasCollector = true
					break
				}
			}
		}
		if !hasCollector {
			return fmt.Errorf("autonomous agent profile requires at least one result_collector with a type")
		}
	}

	for i := range cfg.ResultCollectors {
		if err := ValidateResultCollectorConfig(&cfg.ResultCollectors[i], fmt.Sprintf("result_collectors[%d]", i)); err != nil {
			return err
		}
	}

	if cfg.Worktree != nil {
		if cfg.Worktree.ReusePolicy != "" {
			valid := false
			for _, rp := range []ReusePolicy{ReusePolicyDenyDirty, ReusePolicyWarnDirty, ReusePolicyAllow} {
				if cfg.Worktree.ReusePolicy == rp {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("worktree reuse_policy %q is not valid; valid values: deny_dirty, warn_dirty, allow", cfg.Worktree.ReusePolicy)
			}
		}
		if cfg.Worktree.Resource != "" {
			found := false
			for _, res := range cfg.Resources {
				if res.Name == cfg.Worktree.Resource {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("worktree resource %q not found in resources", cfg.Worktree.Resource)
			}
		}
	}

	for _, wf := range cfg.Workflows {
		if wf.ID == "" {
			return fmt.Errorf("workflow has empty id")
		}
	}

	return nil
}

func ValidateDeprecatedKeys(raw []byte) error {
	var topLevel map[string]interface{}
	if err := yaml.Unmarshal(raw, &topLevel); err != nil {
		return fmt.Errorf("parse for deprecated key check: %w", err)
	}
	deprecated := map[string]bool{
		"tasks_branch": true,
		"pipeline":     true,
		"watchdog":     true,
	}
	for key := range topLevel {
		if deprecated[key] {
			return fmt.Errorf("deprecated key %q found in config", key)
		}
	}
	return nil
}

func ValidateKnownFields(raw []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var cfg ProjectConfig
	return dec.Decode(&cfg)
}

func ValidateResultCollectorConfig(rc *ResultCollectorConfig, path string) error {
	if rc.Type == "" {
		return fmt.Errorf("%s: collector type is required", path)
	}

	valid := false
	for _, t := range validCollectorTypes {
		if rc.Type == t {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("%s: unknown collector type %q; valid types: %v", path, rc.Type, validCollectorTypes)
	}

	validModes := map[string]bool{"autonomous": true, "interactive": true}
	for _, m := range rc.RequiredForModes {
		if !validModes[m] {
			return fmt.Errorf("%s: required_for_modes contains invalid mode %q; valid modes: autonomous, interactive", path, m)
		}
	}
	for _, m := range rc.OptionalForModes {
		if !validModes[m] {
			return fmt.Errorf("%s: optional_for_modes contains invalid mode %q; valid modes: autonomous, interactive", path, m)
		}
	}

	if rc.Type == "chain" {
		if len(rc.Collectors) == 0 {
			return fmt.Errorf("%s: chain collector must have at least one nested collector", path)
		}
		for i := range rc.Collectors {
			if err := ValidateResultCollectorConfig(&rc.Collectors[i], fmt.Sprintf("%s.collectors[%d]", path, i)); err != nil {
				return err
			}
		}
	}

	if rc.Type == "result_file" && rc.Path == "" {
		return fmt.Errorf("%s: result_file collector requires path", path)
	}

	return nil
}

var secretPatterns = []struct {
	prefix string
	label  string
}{
	{"ghp_", "github_pat"},
	{"gho_", "github_oauth"},
	{"ghu_", "github_user"},
	{"ghs_", "github_app"},
	{"ghr_", "github_refresh"},
	{"sk-", "openai_key"},
	{"AKIA", "aws_access_key"},
	{"api_key_", "generic_api_key"},
}

func isPlaintextSecret(value string) bool {
	for _, sp := range secretPatterns {
		if strings.HasPrefix(value, sp.prefix) {
			return true
		}
	}
	return false
}

func redactPlaintextSecrets(value string) string {
	if isPlaintextSecret(value) {
		return "[REDACTED]"
	}
	return value
}

func (cfg *ProjectConfig) sanitizeForSnapshot() *ProjectConfig {
	cp := *cfg

	if cfg.AgentProfile != nil {
		ap := *cfg.AgentProfile
		if len(ap.SecretRefs) > 0 {
			ap.SecretRefs = make([]string, len(cfg.AgentProfile.SecretRefs))
			for i, ref := range cfg.AgentProfile.SecretRefs {
				if strings.HasPrefix(ref, "secret://") || strings.HasPrefix(ref, "secret/") {
					ap.SecretRefs[i] = ref
				} else {
					ap.SecretRefs[i] = redactPlaintextSecrets(ref)
				}
			}
		}
		cp.AgentProfile = &ap
	}

	if cfg.RunnerProfile != nil {
		rp := *cfg.RunnerProfile
		if len(rp.Env.Injected) > 0 {
			rp.Env.Injected = make(map[string]string, len(cfg.RunnerProfile.Env.Injected))
			for k, v := range cfg.RunnerProfile.Env.Injected {
				rp.Env.Injected[k] = redactPlaintextSecrets(v)
			}
		}
		cp.RunnerProfile = &rp
	}

	if len(cfg.Resources) > 0 {
		cp.Resources = make([]ResourceConfig, len(cfg.Resources))
		for i, res := range cfg.Resources {
			cp.Resources[i] = res
			if res.Config != nil {
				cp.Resources[i].Config = make(map[string]interface{}, len(res.Config))
				for k, v := range res.Config {
					if s, ok := v.(string); ok {
						cp.Resources[i].Config[k] = redactPlaintextSecrets(s)
					} else {
						cp.Resources[i].Config[k] = v
					}
				}
			}
		}
	}

	return &cp
}
