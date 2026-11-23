-- The billing administrator, who makes plans and decides what teams ask for.

-- +goose Up
INSERT INTO roles (name, builtin) VALUES ('billing_admin', true) ON CONFLICT (name) DO NOTHING;

-- +goose Down
DELETE FROM roles WHERE name = 'billing_admin';
