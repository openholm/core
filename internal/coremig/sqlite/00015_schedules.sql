-- +goose Up
-- Scheduled publishing: one pending publish and one pending unpublish per entry at most (unique site_id, type,
-- entry_id, action: entry ids are a collection's own, so the key never reaches across sites or types),
-- each run by the core.scheduled_publish job. status is queued, or failed when the run could not be done (error and
-- failed_at say why and when); a failed row stays until the person reschedules or dismisses it. created_by is the
-- user the run acts as. Times are UTC text.
CREATE TABLE core_schedules (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL,
    type TEXT NOT NULL,
    entry_id TEXT NOT NULL,
    action TEXT NOT NULL,
    run_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'queued',
    error TEXT,
    failed_at TEXT,
    UNIQUE (site_id, type, entry_id, action)
);
CREATE INDEX core_schedules_site_run ON core_schedules (site_id, run_at);
-- +goose Down
DROP TABLE core_schedules;
