// Package sqlite implements the authoritative SQLite store (ports.Store) and
// the append-only audit ledger (ADR-009). It uses the pure-Go modernc.org/sqlite
// driver so the binary has no cgo dependency.
//
// Design notes:
//   - Fresh embedded schema (schema_v1.sql); no transformation of superseded
//     drafts. A minimal migration bookkeeping table records applied versions.
//   - State mutation + audit append commit in one database transaction
//     (Store.Atomic). Update*Status methods use compare-and-set on the version
//     column (no lost update).
//   - The audit ledger is insert-only: database triggers reject UPDATE/DELETE.
//     A SHA-256 hash chain over (prev_hash, hash) detects offline reordering or
//     modification; it is NOT a substitute for database access control.
package sqlite

import (
	"context"
	_ "embed"
	"fmt"
	"time"
)

//go:embed schema_v1.sql
var schemaV1 string

//go:embed schema_v2.sql
var schemaV2 string

//go:embed schema_v3.sql
var schemaV3 string

//go:embed schema_v4.sql
var schemaV4 string

//go:embed schema_v5.sql
var schemaV5 string

//go:embed schema_v6.sql
var schemaV6 string

//go:embed schema_v7.sql
var schemaV7 string

//go:embed schema_v8.sql
var schemaV8 string

//go:embed schema_v9.sql
var schemaV9 string

//go:embed schema_v10.sql
var schemaV10 string

//go:embed schema_v11.sql
var schemaV11 string

//go:embed schema_v12.sql
var schemaV12 string

// migration is a single, versioned, forward-only schema change.
type migration struct {
	version int
	sql     string
}

// migrations is the ordered list of applied migrations. Phase 1 ships exactly
// one; later phases append. Each is applied at most once, recorded in
// schema_migrations, inside its own transaction.
var migrations = []migration{
	{version: 1, sql: schemaV1},
	{version: 2, sql: schemaV2},
	{version: 3, sql: schemaV3},
	{version: 4, sql: schemaV4},
	{version: 5, sql: schemaV5},
	{version: 6, sql: schemaV6},
	{version: 7, sql: schemaV7},
	{version: 8, sql: schemaV8},
	{version: 9, sql: schemaV9},
	{version: 10, sql: schemaV10},
	{version: 11, sql: schemaV11},
	{version: 12, sql: schemaV12},
}

// appliedMigrations reports which migration versions are recorded.
func (s *Store) appliedMigrations(ctx context.Context) (map[int]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read migrations: %w", err)
	}
	defer rows.Close()
	out := make(map[int]bool)
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("sqlite: scan migration: %w", err)
		}
		out[v] = true
	}
	return out, rows.Err()
}

// migrate applies every not-yet-recorded migration in order. Each migration
// runs in its own transaction and records its version on success. It is
// idempotent: re-running on an already-migrated database is a no-op.
func (s *Store) migrate(ctx context.Context) error {
	// schema_migrations is created by migration v1, so bootstrap it first if
	// absent (CREATE TABLE IF NOT EXISTS makes v1 safe to re-run).
	applied, err := s.appliedMigrations(ctx)
	if err != nil {
		// First run: schema_migrations may not exist yet. Run v1 to create it.
		applied = map[int]bool{}
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("sqlite: begin migration v%d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("sqlite: apply migration v%d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
			m.version, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("sqlite: record migration v%d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("sqlite: commit migration v%d: %w", m.version, err)
		}
	}
	return nil
}

// Migrate is exported for callers (bootstrap/tests) that want to ensure the
// schema is current without performing other work.
func (s *Store) Migrate(ctx context.Context) error { return s.migrate(ctx) }

// SchemaVersion reports the highest applied migration version (0 if none).
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	applied, err := s.appliedMigrations(ctx)
	if err != nil {
		return 0, err
	}
	max := 0
	for v := range applied {
		if v > max {
			max = v
		}
	}
	return max, nil
}
