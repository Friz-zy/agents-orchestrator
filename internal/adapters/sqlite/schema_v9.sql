-- Migration v9: durable usage accounting and client budgets (ROADMAP Phase
-- 5.3). Records are written per attempt; corrections arrive as new rows, so
-- the table is append-only by convention (no UPDATE paths in code).
CREATE TABLE IF NOT EXISTS proxy_usage (
    seq            INTEGER PRIMARY KEY AUTOINCREMENT,
    correlation_id TEXT NOT NULL,
    principal      TEXT NOT NULL,
    provider       TEXT NOT NULL,
    model          TEXT NOT NULL,
    alias          TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL,
    input_tokens   INTEGER NOT NULL DEFAULT 0,
    output_tokens  INTEGER NOT NULL DEFAULT 0,
    cached_tokens  INTEGER NOT NULL DEFAULT 0,
    latency_ms     INTEGER NOT NULL DEFAULT 0,
    cost_nano      INTEGER NOT NULL DEFAULT 0,
    cost_estimated INTEGER NOT NULL DEFAULT 0,
    attempt        INTEGER NOT NULL DEFAULT 1,
    created_at     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_proxy_usage_principal ON proxy_usage(principal, created_at);
CREATE INDEX IF NOT EXISTS idx_proxy_usage_corr ON proxy_usage(correlation_id);

ALTER TABLE proxy_client_keys ADD COLUMN budget_nano INTEGER NOT NULL DEFAULT 0;
