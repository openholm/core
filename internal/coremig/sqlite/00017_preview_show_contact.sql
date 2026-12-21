-- +goose Up
-- Whether a share link shows its author's name and email to the guest. Every existing link keeps showing them.
ALTER TABLE core_preview_tokens ADD COLUMN show_contact INTEGER NOT NULL DEFAULT 1 CHECK (show_contact IN (0, 1));
-- +goose Down
ALTER TABLE core_preview_tokens DROP COLUMN show_contact;
