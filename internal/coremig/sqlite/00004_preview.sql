-- +goose Up
-- token_hash is the sha256 hex of the preview token; the token itself is never stored.
-- A token grants only "render the current draft of this entry" on its site's hosts.
CREATE TABLE core_preview_tokens (
    token_hash TEXT PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    coll_type TEXT NOT NULL,
    entry_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('panel', 'share')),
    created_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT
);
CREATE INDEX core_preview_tokens_entry ON core_preview_tokens(site_id, coll_type, entry_id);
-- +goose Down
DROP TABLE core_preview_tokens;
