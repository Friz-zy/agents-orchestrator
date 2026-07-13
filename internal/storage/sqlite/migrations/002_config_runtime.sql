CREATE TABLE IF NOT EXISTS config_sources (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id),
    source_type TEXT NOT NULL,
    source_path TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    validation_status TEXT NOT NULL DEFAULT 'pending',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_config_sources_project ON config_sources(project_id);

CREATE TABLE IF NOT EXISTS effective_config_snapshots (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id),
    source_ids TEXT NOT NULL,
    resolved_config TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshots_project ON effective_config_snapshots(project_id);

CREATE TABLE IF NOT EXISTS session_invocations (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id),
    project_id TEXT NOT NULL REFERENCES projects(id),
    runner_id TEXT NOT NULL,
    harness_version TEXT NOT NULL,
    cli_profile_ref TEXT NOT NULL,
    agent_profile_ref TEXT NOT NULL,
    effective_config_snapshot_id TEXT REFERENCES effective_config_snapshots(id),
    worktree_path TEXT,
    worktree_ref TEXT,
    resource_id TEXT,
    base_ref TEXT,
    cleanup_status TEXT,
    generated_config_refs TEXT,
    generated_config_hashes TEXT,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_invocations_session ON session_invocations(session_id);
CREATE INDEX IF NOT EXISTS idx_invocations_project ON session_invocations(project_id);

CREATE TABLE IF NOT EXISTS session_results (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id),
    project_id TEXT NOT NULL REFERENCES projects(id),
    collector_type TEXT NOT NULL,
    status TEXT NOT NULL,
    summary TEXT,
    result_data TEXT,
    exit_code INTEGER,
    started_at TEXT,
    ended_at TEXT,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_results_session ON session_results(session_id);
CREATE INDEX IF NOT EXISTS idx_results_project ON session_results(project_id);

CREATE TABLE IF NOT EXISTS stream_records (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id),
    project_id TEXT,
    stream_type TEXT NOT NULL,
    sequence INTEGER NOT NULL,
    content TEXT NOT NULL,
    redacted BOOLEAN NOT NULL DEFAULT 0,
    byte_offset_start INTEGER,
    byte_offset_end INTEGER,
    log_ref TEXT,
    timestamp TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_stream_session_seq ON stream_records(session_id, sequence);
CREATE INDEX IF NOT EXISTS idx_stream_type ON stream_records(stream_type);
CREATE INDEX IF NOT EXISTS idx_stream_project ON stream_records(project_id);

ALTER TABLE agent_sessions ADD COLUMN effective_config_snapshot_id TEXT REFERENCES effective_config_snapshots(id);
ALTER TABLE agent_sessions ADD COLUMN worktree_ref TEXT;
ALTER TABLE agent_sessions ADD COLUMN result_ref TEXT;
ALTER TABLE agent_sessions ADD COLUMN runner_phase TEXT;
ALTER TABLE agent_sessions ADD COLUMN agent_activity TEXT;
ALTER TABLE agent_sessions ADD COLUMN status_detail TEXT;

UPDATE secrets SET project_id = 'default' WHERE project_id IS NULL;

DROP INDEX IF EXISTS idx_secrets_workspace;
-- ALTER TABLE secrets DROP COLUMN workspace_id; -- modernc.org/sqlite v1.52.0 supports DROP COLUMN but deferred for safety
