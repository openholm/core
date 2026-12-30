-- +goose Up
-- The theme test of a site, one per site at most: the other themes a share of the visitors gets. arms is a JSON list
-- of {"theme", "share"}; status is draft or running; started_at is empty in a draft. Times are UTC text.
CREATE TABLE core_theme_tests (
    site_id BIGINT PRIMARY KEY REFERENCES core_sites(id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
    name TEXT COLLATE "C" NOT NULL,
    arms TEXT COLLATE "C" NOT NULL,
    status TEXT COLLATE "C" NOT NULL,
    started_at TEXT COLLATE "C",
    updated_at TEXT COLLATE "C" NOT NULL,
    updated_by BIGINT REFERENCES core_users(id) ON DELETE SET NULL DEFERRABLE INITIALLY IMMEDIATE
);

-- +goose Down
DROP TABLE core_theme_tests;
