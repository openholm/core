-- +goose Up
CREATE TABLE core_sites (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    default_locale TEXT NOT NULL,
    theme TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE TABLE core_site_hosts (
    host TEXT PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE
);
-- +goose Down
DROP TABLE core_site_hosts;
DROP TABLE core_sites;
