-- +goose Up
-- Per-site module switches. No row means on: existing and new sites get every module of the build.
CREATE TABLE core_site_modules (
    site_id INTEGER NOT NULL,
    module TEXT NOT NULL,
    enabled INTEGER NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by INTEGER,
    PRIMARY KEY (site_id, module)
);
-- +goose Down
DROP TABLE core_site_modules;
