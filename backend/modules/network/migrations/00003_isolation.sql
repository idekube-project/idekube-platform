-- +goose Up
-- Isolation was the network plugin being on. An installation that ran its
-- workspaces without it keeps them unrestricted; a new one isolates them.
INSERT INTO settings (name, value)
SELECT 'network', '{"isolation": false}'::jsonb
WHERE EXISTS (SELECT 1 FROM workspaces)
  AND NOT COALESCE((SELECT (value ->> 'network')::boolean FROM settings WHERE name = 'plugins'), false)
ON CONFLICT (name) DO UPDATE SET value = settings.value || EXCLUDED.value;

-- +goose Down
UPDATE settings SET value = value - 'isolation' WHERE name = 'network';
