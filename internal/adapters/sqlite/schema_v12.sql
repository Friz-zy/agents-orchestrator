-- Migration v12: client key roles (RBAC).
ALTER TABLE proxy_client_keys ADD COLUMN role TEXT NOT NULL DEFAULT 'operator';
