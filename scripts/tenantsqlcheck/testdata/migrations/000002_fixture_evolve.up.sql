ALTER TABLE IF EXISTS gadgets ADD COLUMN IF NOT EXISTS team_id text;

CREATE TABLE widgets_archive (LIKE widgets INCLUDING ALL);

CREATE TABLE widgets_2026 PARTITION OF widgets FOR VALUES IN ('2026');

CREATE TABLE doomed (id text, team_id text);
DROP TABLE IF EXISTS public.doomed CASCADE;

CREATE TABLE renamed_from (team_id text);
ALTER TABLE renamed_from RENAME TO renamed_to;
