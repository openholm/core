-- +goose Up
-- The library's folders and tags: folders are flat, one per file; tags are many per file. Both belong to a
-- site and are named once there, ignoring ASCII case.
CREATE TABLE core_media_folders (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES core_sites(id),
    name TEXT NOT NULL COLLATE NOCASE,
    UNIQUE (site_id, name)
);
ALTER TABLE core_media ADD COLUMN folder_id INTEGER REFERENCES core_media_folders(id) ON DELETE SET NULL;
CREATE INDEX core_media_folder ON core_media (folder_id) WHERE folder_id IS NOT NULL;
CREATE TABLE core_media_tags (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES core_sites(id),
    name TEXT NOT NULL COLLATE NOCASE,
    UNIQUE (site_id, name)
);
CREATE TABLE core_media_tag_links (
    media_id INTEGER NOT NULL REFERENCES core_media(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES core_media_tags(id) ON DELETE CASCADE,
    PRIMARY KEY (media_id, tag_id)
);
CREATE INDEX core_media_tag_links_tag ON core_media_tag_links (tag_id);
-- A video's poster is looked up by the poster for the delete rules and Unused.
CREATE INDEX core_media_poster ON core_media (poster_id) WHERE poster_id IS NOT NULL;
-- The daily purge finds old trash.
CREATE INDEX core_media_trashed ON core_media (trashed_at) WHERE trashed_at IS NOT NULL;
-- +goose Down
DROP INDEX core_media_trashed;
DROP INDEX core_media_poster;
DROP TABLE core_media_tag_links;
DROP TABLE core_media_tags;
DROP INDEX core_media_folder;
ALTER TABLE core_media DROP COLUMN folder_id;
DROP TABLE core_media_folders;
