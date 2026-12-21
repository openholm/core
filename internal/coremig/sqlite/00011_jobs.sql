-- +goose Up
-- Background jobs: queued runs and scheduled ones alike, one row per run. status is queued, running, done,
-- failed or skipped (module off on the site, or superseded by a newer run of its key). site_id 0 = installation-wide.
-- dedupe keeps one waiting row per (name, key); the runner never starts a key that is running. Scheduled runs use the
-- key 'schedule'. Times are UTC text.
CREATE TABLE core_jobs (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    site_id INTEGER NOT NULL DEFAULT 0,
    dedupe TEXT,
    payload TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    run_at TEXT NOT NULL,
    started_at TEXT,
    finished_at TEXT,
    last_error TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX core_jobs_due ON core_jobs (status, run_at);
CREATE INDEX core_jobs_history ON core_jobs (name, finished_at);
CREATE UNIQUE INDEX core_jobs_dedupe ON core_jobs (name, dedupe)
    WHERE status = 'queued' AND dedupe IS NOT NULL;
-- +goose Down
DROP TABLE core_jobs;
