-- Migration v7: immutable history bundles (ADR-013).
-- One bundle per continuation launch; links a terminal source session to the
-- successor session that received its redacted log tail. Insert-only at the
-- database level, mirroring the audit ledger guarantees.
CREATE TABLE IF NOT EXISTS history_bundles (
    id                TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL REFERENCES projects(id),
    source_session_id TEXT NOT NULL REFERENCES sessions(id),
    target_session_id TEXT NOT NULL UNIQUE REFERENCES sessions(id),
    request_text      TEXT NOT NULL,
    log_tail          TEXT NOT NULL,
    log_tail_bytes    INTEGER NOT NULL,
    artifact_count    INTEGER NOT NULL DEFAULT 0,
    created_at        TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_history_bundles_target ON history_bundles(target_session_id);

CREATE TRIGGER IF NOT EXISTS history_bundles_no_update
BEFORE UPDATE ON history_bundles
BEGIN
    SELECT RAISE(ABORT, 'history_bundles are insert-only');
END;

CREATE TRIGGER IF NOT EXISTS history_bundles_no_delete
BEFORE DELETE ON history_bundles
BEGIN
    SELECT RAISE(ABORT, 'history_bundles are insert-only');
END;
