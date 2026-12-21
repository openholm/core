-- +goose Up
-- Several copies of Openholm on one database. Every serve process registers here and refreshes seen_at; a copy
-- unseen for 30 s is dead (package instances). versions: JSON object owner → latest migration version of its build.
CREATE TABLE core_instances (
    id TEXT PRIMARY KEY,
    release TEXT NOT NULL,
    hostname TEXT NOT NULL,
    versions TEXT NOT NULL DEFAULT '{}',
    started_at TEXT NOT NULL,
    seen_at TEXT NOT NULL
);
-- Installation secrets every copy must share (package secrets): the preview and forms keys, created once.
CREATE TABLE core_secrets (
    name TEXT PRIMARY KEY,
    value BLOB NOT NULL,
    created_at TEXT NOT NULL
);
-- Background jobs across copies: instance_id is the copy whose run holds a running row, cleared when it
-- ends; a pinned row is held by the copy that enqueued it from queued to its end (only that copy runs it).
ALTER TABLE core_jobs ADD COLUMN instance_id TEXT;
ALTER TABLE core_jobs ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
-- The change log of the caches (package changes): a copy appends a row after a committed change that drops
-- cached data, the other copies poll the last seconds of it and drop the same. kind: event (event holds the JSON of an
-- events.Event), sites (the site store's cache) or flush (everything, after a CLI write). instance_id: the copy that
-- wrote it, '' for a process that is not one (a CLI command). at: the writer's clock.
CREATE TABLE core_changes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at TEXT NOT NULL,
    instance_id TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    event TEXT NOT NULL DEFAULT ''
);
CREATE INDEX core_changes_at ON core_changes (at);
-- Named row locks (db.Lock): a transaction locks the row of a name to order read-then-write work across
-- copies; a row is made on first use and never removed.
CREATE TABLE core_locks (
    name TEXT PRIMARY KEY
);
-- The sign-in, token and reset-mail throttles (auth.Throttle), shared by every copy: one row per counted
-- failure. key: throttle name, then e:<email> or i:<address>. at: UTC time with nanoseconds, fixed width so it sorts
-- as text. Rows older than the window go when a failure is written.
CREATE TABLE core_throttle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    key TEXT NOT NULL,
    at TEXT NOT NULL
);
CREATE INDEX core_throttle_key_at ON core_throttle (key, at);
CREATE INDEX core_throttle_at ON core_throttle (at);
-- The contract marks of the migrations (migrate.MarksTable): contract is 1 for a file whose first line is
-- "-- openholm:contract" (it breaks the previous release). An older build starts on a newer schema only when no version
-- above its own is marked.
CREATE TABLE core_migration_marks (
    owner TEXT NOT NULL,
    version INTEGER NOT NULL,
    contract INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (owner, version)
);
-- +goose Down
DROP TABLE core_migration_marks;
DROP TABLE core_throttle;
DROP TABLE core_locks;
DROP TABLE core_changes;
ALTER TABLE core_jobs DROP COLUMN pinned;
ALTER TABLE core_jobs DROP COLUMN instance_id;
DROP TABLE core_secrets;
DROP TABLE core_instances;
