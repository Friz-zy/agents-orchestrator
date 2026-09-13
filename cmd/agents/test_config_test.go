package main

import (
	"os"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

func rewriteTestConfig(t *testing.T, path string, mutate func(*v1.Config)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := v1.DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatal(err)
	}
	mutate(&cfg)
	updated, err := v1.MarshalYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatal(err)
	}
}
