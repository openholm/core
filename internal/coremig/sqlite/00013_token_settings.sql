-- +goose Up
-- The token grant "may change settings". A token may only change a site's settings, menus, modules and
-- the like when may_settings = 1. updated_by_token records the token behind such an API write (no FK, as on
-- core_media: history keeps the id after the token is gone).
ALTER TABLE core_access_tokens ADD COLUMN may_settings INTEGER NOT NULL DEFAULT 0;
ALTER TABLE core_settings ADD COLUMN updated_by_token INTEGER;
ALTER TABLE core_menu_items ADD COLUMN updated_by_token INTEGER;
ALTER TABLE core_site_modules ADD COLUMN updated_by_token INTEGER;
-- +goose Down
ALTER TABLE core_site_modules DROP COLUMN updated_by_token;
ALTER TABLE core_menu_items DROP COLUMN updated_by_token;
ALTER TABLE core_settings DROP COLUMN updated_by_token;
ALTER TABLE core_access_tokens DROP COLUMN may_settings;
