-- Who acted as the actor of a record, when someone impersonated them.

-- +goose Up
ALTER TABLE audit_logs ADD COLUMN impersonator_id uuid;
ALTER TABLE audit_logs ADD COLUMN impersonator_name varchar(128) DEFAULT '' NOT NULL;

-- +goose Down
ALTER TABLE audit_logs DROP COLUMN impersonator_name;
ALTER TABLE audit_logs DROP COLUMN impersonator_id;
