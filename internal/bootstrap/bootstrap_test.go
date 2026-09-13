package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

func TestBuildContainerRuntimeOptionsPreservesPreExistingReadOnlyDefaultConfigDir(t *testing.T) {
	dataRoot := t.TempDir()
	configDir := filepath.Join(dataRoot, "sandbox-config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatalf("create read-only config directory: %v", err)
	}
	markerPath := filepath.Join(configDir, "settings")
	if err := os.WriteFile(markerPath, []byte("keep\n"), 0o600); err != nil {
		t.Fatalf("seed read-only config directory: %v", err)
	}
	if err := os.Chmod(configDir, 0o500); err != nil {
		t.Fatalf("make config directory read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0o700) })

	options, err := buildContainerRuntimeOptions(v1.ContainerConfig{}, dataRoot)
	if err != nil {
		t.Fatalf("build runtime options: %v", err)
	}
	if options.ConfigDir != configDir {
		t.Fatalf("config dir = %q, want %q", options.ConfigDir, configDir)
	}

	info, err := os.Stat(configDir)
	if err != nil {
		t.Fatalf("stat config directory: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o500 {
		t.Fatalf("pre-existing config directory mode = %o, want 0500", mode)
	}
	contents, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read preserved config entry: %v", err)
	}
	if string(contents) != "keep\n" {
		t.Fatalf("pre-existing config entry changed: %q", contents)
	}
}

func TestBuildContainerRuntimeOptionsCreatesSecureDefaultConfigDir(t *testing.T) {
	dataRoot := t.TempDir()
	configDir := filepath.Join(dataRoot, "sandbox-config")

	options, err := buildContainerRuntimeOptions(v1.ContainerConfig{}, dataRoot)
	if err != nil {
		t.Fatalf("build runtime options: %v", err)
	}
	if options.ConfigDir != configDir {
		t.Fatalf("config dir = %q, want %q", options.ConfigDir, configDir)
	}

	info, err := os.Stat(configDir)
	if err != nil {
		t.Fatalf("stat config directory: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("default config path is not a directory")
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Fatalf("fresh config directory mode = %o, want 0700", mode)
	}
}
