-- +goose Up
-- Personal access tokens. Only the sha256 hex of the secret is stored; prefix is its first 17 characters,
-- shown in lists. all_sites = 1 reaches every site, otherwise core_access_token_sites lists the sites. Times are UTC
-- text. created_by_token / updated_by_token on core_media record the token behind an API write (no FK: history keeps
-- the id after the token is gone).
CREATE TABLE core_access_tokens (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES core_users(id),
    name TEXT NOT NULL,
    prefix TEXT NOT NULL,
    hash TEXT NOT NULL UNIQUE,
    all_sites INTEGER NOT NULL,
    may_publish INTEGER NOT NULL,
    expires_at TEXT,
    last_used_at TEXT,
    last_used_ip TEXT,
    created_at TEXT NOT NULL,
    revoked_at TEXT
);
-- A name is unique among a user's live tokens only: rows are never deleted, so a revoked name can be reused.
CREATE UNIQUE INDEX core_access_tokens_name ON core_access_tokens(user_id, name) WHERE revoked_at IS NULL;
CREATE TABLE core_access_token_sites (
    token_id INTEGER NOT NULL REFERENCES core_access_tokens(id) ON DELETE CASCADE,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    PRIMARY KEY (token_id, site_id)
);
ALTER TABLE core_media ADD COLUMN created_by_token INTEGER;
ALTER TABLE core_media ADD COLUMN updated_by_token INTEGER;
-- +goose Down
ALTER TABLE core_media DROP COLUMN updated_by_token;
ALTER TABLE core_media DROP COLUMN created_by_token;
DROP TABLE core_access_token_sites;
DROP INDEX core_access_tokens_name;
DROP TABLE core_access_tokens;
