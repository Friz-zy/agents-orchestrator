-- Migration v11: atomic budget reservations (ROADMAP Phase 5.3 follow-up).
-- A reservation holds an ESTIMATED cost between dispatch and confirmation so
-- concurrent requests cannot collectively overshoot a client budget. Rows are
-- short-lived: confirmed on completion, released on failure.
CREATE TABLE IF NOT EXISTS proxy_budget_reservations (
    correlation_id TEXT PRIMARY KEY,
    principal      TEXT NOT NULL,
    amount_nano    INTEGER NOT NULL,
    created_at     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_pbr_principal ON proxy_budget_reservations(principal);
