-- Everyone writes templates; the built-in role of those who review them,
-- and keep a harmful one from ever running, is the reviewer's. Who held the
-- former template author role holds the reviewer's.

-- +goose Up
INSERT INTO roles (name, builtin) VALUES ('template_reviewer', true) ON CONFLICT (name) DO NOTHING;
INSERT INTO user_roles (user_id, role)
SELECT user_id, 'template_reviewer' FROM user_roles WHERE role = 'template_author'
ON CONFLICT DO NOTHING;
DELETE FROM roles WHERE name = 'template_author';

-- +goose Down
INSERT INTO roles (name, builtin) VALUES ('template_author', true) ON CONFLICT (name) DO NOTHING;
INSERT INTO user_roles (user_id, role)
SELECT user_id, 'template_author' FROM user_roles WHERE role = 'template_reviewer'
ON CONFLICT DO NOTHING;
DELETE FROM roles WHERE name = 'template_reviewer';
