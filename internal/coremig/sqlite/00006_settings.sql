-- +goose Up
-- One JSON value per settings group. site_id 0 is the installation: it has no core_sites row.
-- The site name is not kept here: the "general" group reads and writes core_sites.name.
CREATE TABLE core_settings (
    site_id INTEGER NOT NULL,
    grp TEXT NOT NULL,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
    PRIMARY KEY (site_id, grp)
);
-- +goose Down
DROP TABLE core_settings;
