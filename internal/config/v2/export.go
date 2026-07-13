package v2

import (
	"fmt"
	"reflect"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

type ResolvedSource struct {
	SourceID         string `json:"source_id" yaml:"source_id"`
	FilePath         string `json:"file_path" yaml:"file_path"`
	ContentHash      string `json:"content_hash" yaml:"content_hash"`
	ValidationStatus string `json:"validation_status" yaml:"validation_status"`
}

type EffectiveConfigExport struct {
	ProjectID string                      `json:"project_id" yaml:"project_id"`
	Config    *ProjectConfig              `json:"config" yaml:"config"`
	Sources   []ResolvedSource            `json:"sources" yaml:"sources"`
	Warnings  []string                    `json:"warnings" yaml:"warnings"`
	Overrides map[string]string           `json:"overrides" yaml:"overrides"`
}

func ExportEffectiveConfig(cfg *ProjectConfig, sources []domain.ConfigSource) (*EffectiveConfigExport, error) {
	export := &EffectiveConfigExport{
		Config:    cfg,
		Sources:   make([]ResolvedSource, 0, len(sources)),
		Warnings:  []string{},
		Overrides: make(map[string]string),
	}

	for i, src := range sources {
		rs := ResolvedSource{
			SourceID:         src.ID,
			FilePath:         src.SourcePath,
			ContentHash:      src.ContentHash,
			ValidationStatus: string(src.ValidationStatus),
		}
		export.Sources = append(export.Sources, rs)
		overrideLabel := fmt.Sprintf("source[%d]:%s", i, src.SourcePath)
		export.trackOverrides(cfg, overrideLabel)
	}

	export.generateWarnings(cfg, sources)

	return export, nil
}

func (e *EffectiveConfigExport) trackOverrides(cfg *ProjectConfig, sourceLabel string) {
	v := reflect.ValueOf(*cfg)

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		yamlTag := field.Tag.Get("yaml")
		if yamlTag == "" || yamlTag == "-" {
			continue
		}
		keyName := yamlTag
		for idx := 0; idx < len(keyName); idx++ {
			if keyName[idx] == ',' {
				keyName = keyName[:idx]
				break
			}
		}
		if keyName == "" {
			continue
		}

		fieldVal := v.Field(i)
		isNonZero := !fieldVal.IsZero()

		if isNonZero {
			if _, exists := e.Overrides[keyName]; !exists {
				e.Overrides[keyName] = sourceLabel
			} else {
				e.Overrides[keyName] = sourceLabel
			}
		}
	}
}

func (e *EffectiveConfigExport) generateWarnings(cfg *ProjectConfig, sources []domain.ConfigSource) {
	if cfg.AgentProfile != nil && cfg.AgentProfile.DefaultMode == "autonomous" {
		hasCollector := false
		for _, rc := range cfg.ResultCollectors {
			if rc.Type != "" {
				hasCollector = true
				break
			}
		}
		if !hasCollector {
			e.Warnings = append(e.Warnings, "autonomous agent_profile has no result_collectors configured; results may be lost")
		}
	}

	if len(sources) > 1 {
		e.Warnings = append(e.Warnings, fmt.Sprintf("parent override detected: config resolved from %d sources (parent chain)", len(sources)))
	}

	if cfg.AgentProfile != nil && cfg.AgentProfile.RoleTemplate != nil && cfg.AgentProfile.RoleTemplate.Path != "" {
		if _, ok := cfg.AgentRoleTemplates[cfg.AgentProfile.RoleTemplate.Path]; !ok {
			e.Warnings = append(e.Warnings, fmt.Sprintf("agent_profile.role_template references %q not found in agent_role_templates", cfg.AgentProfile.RoleTemplate.Path))
		}
	}

	for name := range cfg.AgentRoleTemplates {
		found := false
		if cfg.AgentProfile != nil && cfg.AgentProfile.RoleTemplate != nil {
			if cfg.AgentProfile.RoleTemplate.Path == name {
				found = true
			}
		}
		if !found {
			e.Warnings = append(e.Warnings, fmt.Sprintf("agent_role_templates.%s defined but not referenced by agent_profile.role_template", name))
		}
	}

	for _, res := range cfg.Resources {
		if res.Type == "" {
			e.Warnings = append(e.Warnings, "resource entry has empty type; implicit default may be applied")
		}
	}

	if cfg.Worktree != nil && cfg.Worktree.Cleanup == "" {
		e.Warnings = append(e.Warnings, "worktree.cleanup is empty; implicit default will be applied")
	}

	if len(cfg.CLIProfiles) > 0 {
		for _, cli := range cfg.CLIProfiles {
			if cli.Launch.Template == "" {
				e.Warnings = append(e.Warnings, fmt.Sprintf("cli_profile %q has empty launch.template; implicit default may be required", cli.Kind))
			}
		}
	}
}