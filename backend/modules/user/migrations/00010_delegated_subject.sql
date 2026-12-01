-- Allow designated service API tokens to propagate delegated end-user subject and group headers.
-- +goose Up
ALTER TABLE api_tokens
    ADD COLUMN delegated_subject boolean NOT NULL DEFAULT false,
    ADD COLUMN client_id varchar(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE api_tokens
    DROP COLUMN client_id,
    DROP COLUMN delegated_subject;
