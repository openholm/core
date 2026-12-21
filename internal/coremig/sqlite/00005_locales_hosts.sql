-- +goose Up
-- The languages of a site; core_sites.default_locale stays the default one.
CREATE TABLE core_site_locales (
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    locale TEXT NOT NULL,
    position INTEGER NOT NULL,
    hidden INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, locale)
);
INSERT INTO core_site_locales (site_id, locale, position) SELECT id, default_locale, 0 FROM core_sites;

-- Exactly one primary host per site: absolute URLs use it, other hosts redirect to it.
ALTER TABLE core_site_hosts ADD COLUMN "primary" INTEGER NOT NULL DEFAULT 0;
UPDATE core_site_hosts SET "primary" = 1
WHERE host = (SELECT MIN(h.host) FROM core_site_hosts h WHERE h.site_id = core_site_hosts.site_id);
CREATE UNIQUE INDEX core_site_hosts_primary ON core_site_hosts (site_id) WHERE "primary" = 1;

-- +goose Down
DROP INDEX core_site_hosts_primary;
ALTER TABLE core_site_hosts DROP COLUMN "primary";
DROP TABLE core_site_locales;
