-- +goose Up
-- Whether a worker is online, in one place: one of its agents was heard from
-- within the last 90 seconds, three heartbeats.
-- +goose StatementBegin
CREATE FUNCTION worker_online(seen_at timestamptz) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT coalesce(seen_at > now() - interval '90 seconds', false)
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION worker_online(timestamptz);
