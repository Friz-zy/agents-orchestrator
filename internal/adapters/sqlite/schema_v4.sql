-- Phase 3: durable approval decisions, artifact metadata, immutable artifact
-- allowlists, and opaque tmux runner session metadata.
ALTER TABLE sessions ADD COLUMN runtime_session TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN artifact_paths TEXT NOT NULL DEFAULT '[]';

CREATE INDEX IF NOT EXISTS idx_approvals_session ON approvals(session_id, created_at);

CREATE TABLE IF NOT EXISTS artifacts (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES sessions(id),
    name        TEXT NOT NULL,
    path_or_uri TEXT NOT NULL,
    size_bytes  INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    preview     TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_artifacts_session ON artifacts(session_id, created_at);
