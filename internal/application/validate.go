package application

import (
	"context"
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// ValidateConfig reads a YAML config file and validates it in-process:
//   - rejects legacy/superseded keys with a clear message
//   - strict-decodes the YAML (rejects unknown fields)
//   - validates business rules
//   - validates the JSON representation against the generated JSON Schema
//
// This is the Phase-0 exit criterion: "fresh init YAML и его JSON representation
// проходят generated schema validation" (plan 005 section 5).
type ValidateConfig struct {
	config ports.ConfigWriter
}

// NewValidateConfig composes the validate use case.
func NewValidateConfig(cw ports.ConfigWriter) *ValidateConfig {
	return &ValidateConfig{config: cw}
}

// Execute reads and validates the config file at the configured path.
func (uc *ValidateConfig) Execute(ctx context.Context) error {
	raw, err := uc.config.ReadConfig(ctx)
	if err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	return ValidateYAML(raw)
}

// ValidateYAML performs the full in-process validation pipeline on raw YAML
// bytes. It is exported so the init use case can validate generated config
// before writing it, and so tests can exercise it directly.
func ValidateYAML(raw []byte) error {
	if err := v1.CheckLegacyKeys(raw); err != nil {
		return err
	}

	cfg, err := v1.DecodeYAMLStrict(raw)
	if err != nil {
		return err
	}

	if err := v1.Validate(cfg); err != nil {
		return err
	}

	// Validate the JSON representation against the generated JSON Schema.
	jsonDoc, err := v1.MarshalJSON(cfg)
	if err != nil {
		return fmt.Errorf("marshal json for schema validation: %w", err)
	}
	if err := v1.ValidateAgainstSchema(jsonDoc); err != nil {
		return fmt.Errorf("json schema validation: %w", err)
	}

	return nil
}
