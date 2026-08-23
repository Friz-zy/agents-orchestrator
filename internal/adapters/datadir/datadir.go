// Package datadir implements the filesystem data-directory adapter for the
// execution control plane (ADR-010). It creates the secure directory layout
// and the restrictive key material file.
//
// Security: all directories are created with 0700 permissions; the key file
// with 0600. No implicit $HOME path is used outside bootstrap configuration.
package datadir

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Manager is the filesystem-backed DataDirManager + ConfigWriter.
// It owns a single data_dir root and its secure layout.
type Manager struct {
	root string
}

// Compile-time interface checks.
var (
	_ ports.DataDirManager = (*Manager)(nil)
	_ ports.ConfigWriter   = (*Manager)(nil)
)

// keyBytes is the number of random bytes written to the key file (32 = 256-bit).
const keyBytes = 32

// New returns a Manager rooted at the given absolute data directory. The path
// must already be resolved to absolute form by bootstrap.
func New(root string) *Manager {
	return &Manager{root: root}
}

// Root returns the absolute data directory root.
func (m *Manager) Root() string {
	return m.root
}

// ConfigPath returns the absolute path to the YAML config file.
func (m *Manager) ConfigPath() string {
	return filepath.Join(m.root, "config.yaml")
}

// KeyPath returns the absolute path to the restrictive key file.
func (m *Manager) KeyPath() string {
	return filepath.Join(m.root, "key")
}

// DBPath returns the absolute path to the SQLite database file (Phase 1).
func (m *Manager) DBPath() string {
	return filepath.Join(m.root, "db", "agents.db")
}

// Ensure creates the data directory tree if it does not exist. Directories are
// created with 0700 permissions. It is idempotent.
func (m *Manager) Ensure(ctx context.Context) error {
	// Root and all sub-directories: 0700 — owner-only access.
	dirs := []string{
		m.root,
		filepath.Join(m.root, "db"),
		filepath.Join(m.root, "logs"),
		filepath.Join(m.root, "artifacts"),
		filepath.Join(m.root, "state"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create dir %s: %w", d, err)
		}
		// MkdirAll honors the process umask; enforce the mode explicitly
		// so the directory is not accidentally group/world readable.
		if err := os.Chmod(d, 0o700); err != nil {
			return fmt.Errorf("chmod dir %s: %w", d, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// EnsureKeyFile creates the restrictive key file if it does not exist. The file
// is written with 0600 permissions and contains keyBytes of cryptographic
// random data encoded as hex. If the file already exists it is left untouched.
func (m *Manager) EnsureKeyFile() error {
	path := m.KeyPath()
	if _, err := os.Stat(path); err == nil {
		// File exists; verify it is not group/world readable.
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat key file: %w", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("key file %s is group/world accessible (mode %o); expected 0600", path, info.Mode().Perm())
		}
		return nil
	}
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate key material: %w", err)
	}
	hexKey := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(hexKey+"\n"), 0o600); err != nil {
		return fmt.Errorf("write key file: %w", err)
	}
	// Enforce 0600 explicitly (honors process umask otherwise).
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod key file: %w", err)
	}
	return nil
}

// WriteConfig persists the YAML config bytes to the config file (0600).
func (m *Manager) WriteConfig(ctx context.Context, yaml []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := m.ConfigPath()
	if err := os.WriteFile(path, yaml, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod config: %w", err)
	}
	return nil
}

// ReadConfig reads the YAML config bytes from the config file.
func (m *Manager) ReadConfig(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(m.ConfigPath())
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return data, nil
}
