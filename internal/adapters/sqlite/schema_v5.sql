-- Migration v5: execution modes (ADR-011).
-- Legacy rows default to the isolated worktree mode.
ALTER TABLE snapshots ADD COLUMN execution_mode TEXT NOT NULL DEFAULT '';
