-- Migration v10: optional redacted prompt/response records (ROADMAP Phase
-- 5.4). Rows exist only when operator enables content retention; contents
-- pass the streaming secret redactor with dispatch-time credential values
-- BEFORE persistence, so a leaked upstream echo never stores plaintext.
CREATE TABLE IF NOT EXISTS proxy_records (
    seq            INTEGER PRIMARY KEY AUTOINCREMENT,
    correlation_id TEXT NOT NULL UNIQUE,
    principal      TEXT NOT NULL,
    provider       TEXT NOT NULL,
    model          TEXT NOT NULL,
    alias          TEXT NOT NULL DEFAULT '',
    request_text   TEXT NOT NULL,
    response_text  TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_proxy_records_principal ON proxy_records(principal, created_at);
