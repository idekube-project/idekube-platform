-- Indexes for token expiry pruning and paginated user listings.

-- +goose Up
CREATE INDEX ix_api_tokens_expires_at ON api_tokens (expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX ix_users_created_at_id ON users (created_at DESC, id);

-- +goose Down
DROP INDEX ix_users_created_at_id;
DROP INDEX ix_api_tokens_expires_at;
