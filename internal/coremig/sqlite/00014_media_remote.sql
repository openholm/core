-- +goose Up
-- The image variants that are in the bucket (storage s3): a page links to the public address of a variant only when it
-- has a row here. name is the variant's file in the cache dir of its pid. No site_id: the rows go with their file.
CREATE TABLE core_media_variants (
    media_id INTEGER NOT NULL REFERENCES core_media(id) ON DELETE CASCADE,
    name TEXT NOT NULL,          -- <presetDir>/<size>.<hash8>.<ext>
    object_key TEXT NOT NULL UNIQUE,
    PRIMARY KEY (media_id, name)
);
-- Bucket objects waiting to be deleted (job core.storage_deletes). They belong to no row any more, so to no site.
-- queued_at is UTC text.
CREATE TABLE core_storage_deletes (object_key TEXT PRIMARY KEY, queued_at TEXT NOT NULL);
-- +goose Down
DROP TABLE core_storage_deletes;
DROP TABLE core_media_variants;
