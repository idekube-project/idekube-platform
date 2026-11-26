-- Per-worker certificate authority for mutual TLS between worker agents and
-- workspace sidecars. The private key is sealed by the control plane's Signer.

-- +goose Up
ALTER TABLE workers
    ADD COLUMN ca_cert text NOT NULL DEFAULT '',
    ADD COLUMN ca_key bytea,
    ADD COLUMN prev_ca_cert text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workers
    DROP COLUMN prev_ca_cert,
    DROP COLUMN ca_key,
    DROP COLUMN ca_cert;
