-- +goose Up
-- The theme test of a site, one per site at most: the other themes a share of the visitors gets. arms is a JSON list
-- of {"theme", "share"}; status is draft or running; started_at is empty in a draft. Times are UTC text.
CREATE TABLE core_theme_tests (
    site_id INTEGER PRIMARY KEY REFERENCES core_sites(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    arms TEXT NOT NULL,
    status TEXT NOT NULL,
    started_at TEXT,
    updated_at TEXT NOT NULL,
    updated_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL
);

-- +goose Down
DROP TABLE core_theme_tests;
