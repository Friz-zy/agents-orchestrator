-- Migration v8: gateway client API keys (ROADMAP Phase 5.2).
-- Only verifier material (SHA-256 of the raw key) is stored; plaintext is
-- shown exactly once at issuance and never persisted anywhere.
CREATE TABLE IF NOT EXISTS proxy_client_keys (
    id            TEXT PRIMARY KEY,
    principal     TEXT NOT NULL,
    key_hash      TEXT NOT NULL UNIQUE,
    prefix        TEXT NOT NULL,
    aliases       TEXT NOT NULL DEFAULT '*',
    project_scope TEXT,
    rate_per_min  INTEGER NOT NULL DEFAULT 60,
    status        TEXT NOT NULL DEFAULT 'active',
    created_at    TEXT NOT NULL,
    revoked_at    TEXT
);

CREATE INDEX IF NOT EXISTS idx_pck_principal ON proxy_client_keys(principal);
