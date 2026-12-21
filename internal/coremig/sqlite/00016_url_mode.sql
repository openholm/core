-- +goose Up
-- URL mode of a site: unprefixed (the default language lives at the root, other languages behind their prefix)
-- or prefixed (every language, the default one too, lives behind its prefix). Every existing site is unprefixed.
ALTER TABLE core_sites ADD COLUMN url_mode TEXT NOT NULL DEFAULT 'unprefixed' CHECK (url_mode IN ('unprefixed', 'prefixed'));
-- +goose Down
ALTER TABLE core_sites DROP COLUMN url_mode;
