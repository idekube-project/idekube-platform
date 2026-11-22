-- What a volume's claim holds, as its worker last said: it lags size_mb
-- while the volume grows, and stays behind when its storage refuses to.

-- +goose Up
ALTER TABLE volumes ADD COLUMN capacity_mb bigint;

-- +goose Down
ALTER TABLE volumes DROP COLUMN capacity_mb;
