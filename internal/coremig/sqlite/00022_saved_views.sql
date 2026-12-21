-- +goose Up
-- Personal saved views of the content lists: a person's named search, filters, sort and Table/Cards
-- of one content type on one site. params is a JSON object the admin reads (versioned by its "v"); the server stores
-- it as is. Times are UTC text.
CREATE TABLE core_saved_views (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    name TEXT NOT NULL,
    params TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX core_saved_views_name ON core_saved_views(site_id, user_id, type, name);

-- +goose Down
DROP TABLE core_saved_views;
