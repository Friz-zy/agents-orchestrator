package datadir

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func newTempManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "data")
	m := New(root)
	return m
}

func TestEnsureCreatesSecureLayout(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	for _, sub := range []string{"", "db", "logs", "artifacts", "state"} {
		p := filepath.Join(m.Root(), sub)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected dir %s to exist: %v", p, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", p)
		}
		if mode := info.Mode().Perm(); mode != 0o700 {
			t.Errorf("dir %s has mode %o, want 0700", p, mode)
		}
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
}

func TestEnsureKeyFile(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := m.EnsureKeyFile(); err != nil {
		t.Fatalf("EnsureKeyFile: %v", err)
	}

	info, err := os.Stat(m.KeyPath())
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("key file mode %o, want 0600", mode)
	}

	data, err := os.ReadFile(m.KeyPath())
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	// 32 bytes = 64 hex chars + newline
	if len(data) != 65 {
		t.Errorf("key file length %d, want 65 (64 hex + newline)", len(data))
	}
}

func TestEnsureKeyFileIsIdempotentAndPreservesExisting(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := m.EnsureKeyFile(); err != nil {
		t.Fatalf("first EnsureKeyFile: %v", err)
	}
	first, _ := os.ReadFile(m.KeyPath())

	// Second call must not overwrite the existing key.
	if err := m.EnsureKeyFile(); err != nil {
		t.Fatalf("second EnsureKeyFile: %v", err)
	}
	second, _ := os.ReadFile(m.KeyPath())
	if string(first) != string(second) {
		t.Error("EnsureKeyFile overwrote an existing key file")
	}
}

func TestEnsureKeyFileRejectsInsecurePermissions(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	// Simulate a key file with group/world read access.
	if err := os.WriteFile(m.KeyPath(), []byte("insecure\n"), 0o644); err != nil {
		t.Fatalf("write insecure key: %v", err)
	}
	if err := m.EnsureKeyFile(); err == nil {
		t.Error("expected error for insecure key file permissions, got nil")
	}
}

func TestConfigWriteReadRoundTrip(t *testing.T) {
	m := newTempManager(t)
	ctx := context.Background()
	if err := m.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	yaml := []byte("version: 1\nnode:\n  operator: local\n")
	if err := m.WriteConfig(ctx, yaml); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}

	info, err := os.Stat(m.ConfigPath())
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("config file mode %o, want 0600", mode)
	}

	got, err := m.ReadConfig(ctx)
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	if string(got) != string(yaml) {
		t.Errorf("config round-trip mismatch")
	}
}
