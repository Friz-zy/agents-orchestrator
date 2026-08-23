-- Phase 2 execution metadata. These fields contain only process identifiers,
-- owned worktree paths, and non-secret immutable runner metadata.
ALTER TABLE sessions ADD COLUMN runtime_pid INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN runtime_pgid INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN worktree_path TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN command_argv TEXT NOT NULL DEFAULT '[]';
ALTER TABLE snapshots ADD COLUMN environment_names TEXT NOT NULL DEFAULT '[]';
ALTER TABLE snapshots ADD COLUMN base_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN branch TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN policy_decision TEXT NOT NULL DEFAULT '';
