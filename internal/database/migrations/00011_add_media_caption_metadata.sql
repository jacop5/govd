-- +goose Up
-- +goose StatementBegin
ALTER TABLE media
    ADD COLUMN author_name TEXT,
    ADD COLUMN author_url TEXT,
    ADD COLUMN published_at BIGINT,
    ADD COLUMN caption_metadata_version INTEGER DEFAULT 0 NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE media
    DROP COLUMN author_name,
    DROP COLUMN author_url,
    DROP COLUMN published_at,
    DROP COLUMN caption_metadata_version;
-- +goose StatementEnd
