-- +goose Up
-- The raw token of a share link, sealed with the installation's preview key (AES-256-GCM), so the admin can show the
-- link again. NULL for links made before this column, for panel tokens and when the server has no key.
ALTER TABLE core_preview_tokens ADD COLUMN token_enc TEXT;
-- +goose Down
ALTER TABLE core_preview_tokens DROP COLUMN token_enc;
