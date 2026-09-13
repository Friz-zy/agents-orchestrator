package application_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/datadir"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

// newIsolatedManager creates a datadir.Manager rooted in a fresh temporary
// directory, simulating an isolated HOME. This is the hermetic setup required
// by the Phase-0 exit criterion: "init -> validate succeeds in a fresh
// isolated HOME".
func newIsolatedManager(t *testing.T) *datadir.Manager {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	return datadir.New(root)
}

// TestInitThenValidate is the primary Phase-0 acceptance test: init creates a
// valid data directory with a config, and validate confirms the config passes
// strict YAML decode, business rules, and JSON Schema validation.
func TestInitThenValidate(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)
	validateUC := application.NewValidateConfig(dd)

	result, err := initUC.Execute(ctx)
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// Verify the data directory layout was created securely.
	for _, check := range []struct {
		path string
		dir  bool
	}{
		{result.DataDir, true},
		{result.ConfigPath, false},
		{result.KeyPath, false},
	} {
		info, err := os.Stat(check.path)
		if err != nil {
			t.Fatalf("expected %s to exist: %v", check.path, err)
		}
		if check.dir != info.IsDir() {
			t.Errorf("%s dir=%v, want %v", check.path, info.IsDir(), check.dir)
		}
	}

	// The config file must be 0600.
	info, _ := os.Stat(result.ConfigPath)
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("config mode %o, want 0600", mode)
	}

	// The key file must be 0600.
	keyInfo, _ := os.Stat(result.KeyPath)
	if mode := keyInfo.Mode().Perm(); mode != 0o600 {
		t.Errorf("key mode %o, want 0600", mode)
	}

	// Now validate the config that init wrote.
	if err := validateUC.Execute(ctx); err != nil {
		t.Fatalf("validate after init failed: %v", err)
	}
}

// TestInitIdempotent verifies that running init twice does not error and
// preserves the existing key material.
func TestInitIdempotent(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)

	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("first init: %v", err)
	}
	firstKey, _ := os.ReadFile(dd.KeyPath())

	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("second init: %v", err)
	}
	secondKey, _ := os.ReadFile(dd.KeyPath())

	if string(firstKey) != string(secondKey) {
		t.Error("idempotent init changed the key file")
	}
}

func TestInitDoesNotOverwriteExistingValidConfig(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)
	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("first init: %v", err)
	}
	custom := []byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: shell\n  timeout: 5m\n")
	if err := os.WriteFile(dd.ConfigPath(), custom, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("second init: %v", err)
	}
	got, err := os.ReadFile(dd.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(custom) {
		t.Fatalf("init overwrote existing config:\n%s", got)
	}
}

// TestValidateRejectsTamperedConfig verifies that modifying the config after
// init causes validation to fail — confirming the validation pipeline is real.
func TestValidateRejectsTamperedConfig(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)
	validateUC := application.NewValidateConfig(dd)

	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}

	// Tamper: set an unsupported runner type.
	tampered := []byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: kubernetes\n  timeout: 1h\n")
	if err := os.WriteFile(dd.ConfigPath(), tampered, 0o600); err != nil {
		t.Fatalf("write tampered config: %v", err)
	}

	if err := validateUC.Execute(ctx); err == nil {
		t.Fatal("expected validation to fail for tampered config, got nil")
	}
}

// TestValidateRejectsLegacyKey verifies that a config with a superseded key
// is rejected with a clear message.
func TestValidateRejectsLegacyKey(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)
	validateUC := application.NewValidateConfig(dd)

	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}

	legacy := []byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: shell\n  timeout: 1h\napprovals: []\n")
	if err := os.WriteFile(dd.ConfigPath(), legacy, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	if err := validateUC.Execute(ctx); err == nil {
		t.Fatal("expected validation to fail for legacy key 'approvals', got nil")
	}
}

// TestGeneratedSchemaMatchesWrittenConfig confirms the round-trip: the example
// written by init, when parsed and re-serialized to JSON, passes the generated
// JSON Schema.
func TestGeneratedSchemaMatchesWrittenConfig(t *testing.T) {
	ctx := context.Background()
	dd := newIsolatedManager(t)
	initUC := application.NewInitDataDir(dd, dd)

	if _, err := initUC.Execute(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}

	raw, err := dd.ReadConfig(ctx)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	cfg, err := v1.DecodeYAMLStrict(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	jsonDoc, err := v1.MarshalJSON(cfg)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	if err := v1.ValidateAgainstSchema(jsonDoc); err != nil {
		t.Fatalf("written config JSON failed schema validation: %v", err)
	}
}
