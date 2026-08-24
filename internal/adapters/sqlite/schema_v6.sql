-- Migration v6: tool metadata on snapshots (ADR-012, coder/agentapi adapter).
-- Opaque JSON object of non-secret tool facts recorded at launch time.
ALTER TABLE snapshots ADD COLUMN tool_metadata TEXT NOT NULL DEFAULT '{}';
