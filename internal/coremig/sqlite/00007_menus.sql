-- +goose Up
-- Menu items per site and theme slot: a page item points to a document (target_type + target_doc), a
-- link item holds a path or an https URL. labels is a JSON object per locale. Items of a slot the active theme
-- does not declare are kept (a theme switch loses nothing).
CREATE TABLE core_menu_items (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    slot TEXT NOT NULL,
    parent_id INTEGER REFERENCES core_menu_items(id) ON DELETE CASCADE,
    weight INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('page', 'link')),
    target_type TEXT NOT NULL DEFAULT '',
    target_doc TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    labels TEXT NOT NULL DEFAULT '{}',
    hidden INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    updated_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL
);
CREATE INDEX core_menu_items_slot ON core_menu_items (site_id, slot);
CREATE INDEX core_menu_items_target ON core_menu_items (site_id, target_type, target_doc) WHERE kind = 'page';
-- +goose Down
DROP TABLE core_menu_items;
