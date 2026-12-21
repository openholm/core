-- +goose Up
-- The translator role: no permissions here; the boot grants it the edit permission of every collection, once.
-- core_roles.name is unique: a custom role already called Translator makes room for the default one.
UPDATE core_roles SET name = name || ' (custom)' WHERE name = 'Translator' AND key IS NULL;
INSERT INTO core_roles (key, name) VALUES ('translator', 'Translator');
-- Languages a member may work in, a JSON array of locale codes; [] means every language.
ALTER TABLE core_user_site_roles ADD COLUMN locales TEXT NOT NULL DEFAULT '[]';
-- The languages an invite link hands to the new member.
ALTER TABLE core_tokens ADD COLUMN locales TEXT NOT NULL DEFAULT '[]';
-- Permissions already offered to a role by a one-time grant; a revoked grant is not re-added.
CREATE TABLE core_role_grants_seen (
    role_key TEXT NOT NULL,
    permission TEXT NOT NULL,
    PRIMARY KEY (role_key, permission)
);
-- +goose Down
DROP TABLE core_role_grants_seen;
ALTER TABLE core_tokens DROP COLUMN locales;
ALTER TABLE core_user_site_roles DROP COLUMN locales;
DELETE FROM core_roles WHERE key = 'translator';
