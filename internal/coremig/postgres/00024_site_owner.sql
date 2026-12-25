-- +goose Up
-- The Site owner role, to hand a site to a client: everything an admin has but the technical permissions. It gets the
-- permissions whose defaults name it at the next boot, once per permission (core_role_grants_seen).
-- core_roles.name is unique: a custom role already called Site owner makes room for the default one.
UPDATE core_roles SET name = name || ' (custom)' WHERE name = 'Site owner' AND key IS NULL;
-- Permissions already offered to each default role; a removed grant is not re-added, and a role added later still
-- gets the permissions seen before it existed.
CREATE TABLE core_role_grants_seen (
    role_key TEXT COLLATE "C" NOT NULL,
    permission TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY (role_key, permission)
);
-- What the default roles of today were offered: every permission seen so far.
INSERT INTO core_role_grants_seen (role_key, permission)
    SELECT r.key, s.permission FROM core_roles r CROSS JOIN core_permissions_seen s WHERE r.key IS NOT NULL;
INSERT INTO core_roles (key, name) VALUES ('site_owner', 'Site owner');
-- +goose Down
-- Members and unused invites of the role become editors.
UPDATE core_user_site_roles SET role_id = (SELECT id FROM core_roles WHERE key = 'editor')
    WHERE role_id = (SELECT id FROM core_roles WHERE key = 'site_owner');
UPDATE core_tokens SET role_id = (SELECT id FROM core_roles WHERE key = 'editor')
    WHERE role_id = (SELECT id FROM core_roles WHERE key = 'site_owner');
DELETE FROM core_roles WHERE key = 'site_owner';
DROP TABLE core_role_grants_seen;
