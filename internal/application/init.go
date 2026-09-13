// Package application implements the use cases (ADR-006). Only this layer can
// change task/session/approval state — through domain transitions, never around
// them. Phase 0 implements the init and config-validate use cases.
package application

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// InitDataDir creates a valid data directory, key material, and example config
// (plan 005 section 2, exit criterion: init succeeds in a fresh isolated HOME).
type InitDataDir struct {
	dataDir ports.DataDirManager
	config  ports.ConfigWriter
}

// NewInitDataDir composes the init use case with its dependencies.
func NewInitDataDir(dd ports.DataDirManager, cw ports.ConfigWriter) *InitDataDir {
	return &InitDataDir{dataDir: dd, config: cw}
}

// InitResult describes what was initialized.
type InitResult struct {
	DataDir    string
	ConfigPath string
	KeyPath    string
	DBPath     string
}

// Execute creates the data directory layout, the restrictive key file, and
// writes the generated example YAML config. It validates the config in-process
// before committing it to disk — the YAML and its JSON representation must
// pass schema validation (plan 005 section 5).
func (uc *InitDataDir) Execute(ctx context.Context) (InitResult, error) {
	if err := uc.dataDir.Ensure(ctx); err != nil {
		return InitResult{}, fmt.Errorf("init: ensure data dir: %w", err)
	}

	if err := uc.dataDir.EnsureKeyFile(); err != nil {
		return InitResult{}, fmt.Errorf("init: ensure key file: %w", err)
	}

	yaml, err := v1.ExampleYAML()
	if err != nil {
		return InitResult{}, fmt.Errorf("init: generate example config: %w", err)
	}

	// Validate the generated config in-process before writing it to disk.
	if err := ValidateYAML(yaml); err != nil {
		return InitResult{}, fmt.Errorf("init: generated config failed validation: %w", err)
	}

	if existing, readErr := uc.config.ReadConfig(ctx); readErr == nil {
		// Init is safe to repeat: a valid operator config is preserved rather
		// than silently reset to defaults. Revalidate it so a partial/corrupt
		// data directory fails closed instead of appearing initialized.
		if err := ValidateYAML(existing); err != nil {
			return InitResult{}, fmt.Errorf("init: existing config failed validation: %w", err)
		}
		if err := uc.config.WriteConfig(ctx, existing); err != nil {
			return InitResult{}, fmt.Errorf("init: secure existing config: %w", err)
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return InitResult{}, fmt.Errorf("init: read existing config: %w", readErr)
	} else if err := uc.config.WriteConfig(ctx, yaml); err != nil {
		return InitResult{}, fmt.Errorf("init: write config: %w", err)
	}

	return InitResult{
		DataDir:    uc.dataDir.Root(),
		ConfigPath: uc.dataDir.ConfigPath(),
		KeyPath:    uc.dataDir.KeyPath(),
		DBPath:     uc.dataDir.DBPath(),
	}, nil
}
