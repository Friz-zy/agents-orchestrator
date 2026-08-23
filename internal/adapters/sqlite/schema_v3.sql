-- Bind persisted runtime state to a non-reusable process identity rather than
-- a PID alone. Existing active rows are deliberately unverified on restart.
ALTER TABLE sessions ADD COLUMN runtime_identity TEXT NOT NULL DEFAULT '';
