-- +goose Up
CREATE TABLE core_users (
    id INTEGER PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    is_owner INTEGER NOT NULL DEFAULT 0,
    disabled_at TEXT,
    created_at TEXT NOT NULL,
    last_active_at TEXT
);
-- id is the sha256 hex of the session token.
CREATE TABLE core_sessions (
    id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    user_agent TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT ''
);
CREATE INDEX core_sessions_user ON core_sessions(user_id);
-- id is the sha256 hex of the link token; role_id gets its meaning with the roles table.
CREATE TABLE core_tokens (
    id TEXT PRIMARY KEY,
    purpose TEXT NOT NULL CHECK (purpose IN ('reset', 'invite')),
    user_id INTEGER REFERENCES core_users(id) ON DELETE CASCADE,
    email TEXT,
    site_id INTEGER REFERENCES core_sites(id) ON DELETE CASCADE,
    role_id INTEGER,
    created_by INTEGER,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT
);
-- +goose Down
DROP TABLE core_tokens;
DROP TABLE core_sessions;
DROP TABLE core_users;
