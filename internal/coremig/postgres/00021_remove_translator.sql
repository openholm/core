-- openholm:contract
-- +goose Up
-- Task management moved to external trackers, so the Translator role and the tasks module go.
-- Contract: a 0.7.x build writes core_role_grants_seen at boot and its tasks module reads tasks_*.
-- Members and unused invites of the role become editors; their languages (locales) stay as they were.
UPDATE core_user_site_roles SET role_id = (SELECT id FROM core_roles WHERE key = 'editor')
    WHERE role_id = (SELECT id FROM core_roles WHERE key = 'translator');
UPDATE core_tokens SET role_id = (SELECT id FROM core_roles WHERE key = 'editor')
    WHERE role_id = (SELECT id FROM core_roles WHERE key = 'translator');
DELETE FROM core_role_permissions WHERE role_id = (SELECT id FROM core_roles WHERE key = 'translator');
DELETE FROM core_roles WHERE key = 'translator';
-- Only the Translator's one-time grant used it.
DROP TABLE core_role_grants_seen;
-- The tasks module's tables, its migration versions and marks; absent where the module never ran.
DROP TABLE IF EXISTS tasks_activity;
DROP TABLE IF EXISTS tasks_tasks;
DROP TABLE IF EXISTS openholm_migrations_tasks;
DELETE FROM core_migration_marks WHERE owner = 'tasks';
-- The module's other rows, as openholm module purge clears them: site switches, queued or past jobs, its permissions.
DELETE FROM core_site_modules WHERE module = 'tasks';
DELETE FROM core_jobs WHERE substr(name, 1, 6) = 'tasks.';
DELETE FROM core_role_permissions WHERE permission IN ('tasks.manage', 'tasks.work');
DELETE FROM core_permissions_seen WHERE permission IN ('tasks.manage', 'tasks.work');
-- +goose Down
-- The role and the grant table come back empty; the tasks tables and the moved members do not.
CREATE TABLE core_role_grants_seen (
    role_key TEXT COLLATE "C" NOT NULL,
    permission TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY (role_key, permission)
);
INSERT INTO core_roles (key, name) VALUES ('translator', 'Translator');
