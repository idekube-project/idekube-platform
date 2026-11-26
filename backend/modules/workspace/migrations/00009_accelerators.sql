-- Multiple accelerator classes per workspace, as [{"class": "...", "count": 1}].
-- Legacy gpu and accelerator columns stay populated for rolling upgrades.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN accelerators jsonb DEFAULT '[]'::jsonb NOT NULL;

UPDATE workspaces
SET accelerators = jsonb_build_array(jsonb_build_object('class', accelerator, 'count', gpu))
WHERE gpu > 0 AND accelerator <> '' AND accelerators = '[]'::jsonb;

-- +goose Down
ALTER TABLE workspaces DROP COLUMN accelerators;
