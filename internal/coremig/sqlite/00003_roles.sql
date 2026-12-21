-- +goose Up
-- key is the stable id of a default role; custom roles have none.
CREATE TABLE core_roles (
    id INTEGER PRIMARY KEY,
    key TEXT UNIQUE,
    name TEXT NOT NULL UNIQUE
);
INSERT INTO core_roles (key, name) VALUES ('admin', 'Admin'), ('editor', 'Editor'), ('author', 'Author');
CREATE TABLE core_role_permissions (
    role_id INTEGER NOT NULL REFERENCES core_roles(id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    PRIMARY KEY (role_id, permission)
);
CREATE TABLE core_user_site_roles (
    user_id INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
    site_id INTEGER NOT NULL REFERENCES core_sites(id) ON DELETE CASCADE,
    role_id INTEGER NOT NULL REFERENCES core_roles(id),
    PRIMARY KEY (user_id, site_id)
);
CREATE INDEX core_user_site_roles_role ON core_user_site_roles(role_id);
CREATE INDEX core_user_site_roles_site ON core_user_site_roles(site_id);
-- Permissions already offered to the default roles; a removed grant is not re-added.
CREATE TABLE core_permissions_seen (
    permission TEXT PRIMARY KEY
);
-- +goose Down
DROP TABLE core_permissions_seen;
DROP TABLE core_user_site_roles;
DROP TABLE core_role_permissions;
DROP TABLE core_roles;
