-- +goose Up
-- Media files per site. pid is the public id in /_media/<pid>/<name>: 12 lowercase hex characters. name is
-- the display name as uploaded; the URL uses its safe form. Bytes equal to a live file of the site are refused unless
-- kept on purpose as a copy ("Upload copy" takes the next copy_n). Times are UTC text.
CREATE TABLE core_media (
    id INTEGER PRIMARY KEY,
    pid TEXT NOT NULL UNIQUE,
    site_id INTEGER NOT NULL REFERENCES core_sites(id),
    kind TEXT NOT NULL CHECK (kind IN ('image', 'gif', 'svg', 'pdf', 'video')),
    mime TEXT NOT NULL,
    name TEXT NOT NULL,
    size INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    copy_n INTEGER NOT NULL DEFAULT 0,
    width INTEGER,
    height INTEGER,
    pages INTEGER,
    color TEXT,
    focal_x REAL NOT NULL DEFAULT 0.5,
    focal_y REAL NOT NULL DEFAULT 0.5,
    poster_id INTEGER REFERENCES core_media(id) ON DELETE SET NULL,
    storage_key TEXT NOT NULL,
    hidden INTEGER NOT NULL DEFAULT 0,
    trashed_at TEXT,
    created_at TEXT NOT NULL,
    created_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
    updated_at TEXT NOT NULL,
    updated_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX core_media_sha256 ON core_media (site_id, sha256, copy_n) WHERE trashed_at IS NULL;
-- Alt text, caption and credit per language.
CREATE TABLE core_media_text (
    media_id INTEGER NOT NULL REFERENCES core_media(id) ON DELETE CASCADE,
    locale TEXT NOT NULL,
    alt TEXT NOT NULL DEFAULT '',
    caption TEXT NOT NULL DEFAULT '',
    credit TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (media_id, locale)
);
-- Where each file is used: an entry field (owner 'entry') or a settings value (owner 'setting'). The key columns are
-- NOT NULL with '' for "none": SQLite lets NULLs repeat in a primary key of a rowid table.
CREATE TABLE core_media_uses (
    site_id INTEGER NOT NULL REFERENCES core_sites(id),
    media_id INTEGER NOT NULL REFERENCES core_media(id) ON DELETE CASCADE,
    owner TEXT NOT NULL CHECK (owner IN ('entry', 'setting')),
    type TEXT NOT NULL DEFAULT '',
    doc_id TEXT NOT NULL DEFAULT '',
    entry_id TEXT NOT NULL DEFAULT '',
    locale TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL,
    in_draft INTEGER NOT NULL DEFAULT 0,
    in_live INTEGER NOT NULL DEFAULT 0,
    alt_empty INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (media_id, owner, entry_id, path)
);
CREATE INDEX core_media_uses_entry ON core_media_uses (site_id, owner, entry_id);
-- +goose Down
DROP TABLE core_media_uses;
DROP TABLE core_media_text;
DROP TABLE core_media;
