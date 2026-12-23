-- +goose Up
-- The site's overrides of the public texts of its theme, its modules and the core: one row per site, language and key.
-- value is what a strings file holds for the key: a JSON string, or an object of texts by CLDR plural category.
-- Rows stay when the theme changes or the language leaves the site. Times are UTC text.
CREATE TABLE core_strings (
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    locale TEXT NOT NULL,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
    updated_by_token INTEGER,
    PRIMARY KEY (site_id, locale, key)
);

-- +goose Down
DROP TABLE core_strings;
