CREATE TABLE IF NOT EXISTS widgets (
  id      text PRIMARY KEY,
  team_id text NOT NULL,
  size    numeric(10, 2),
  CONSTRAINT widgets_team_id_check CHECK (team_id <> '')
);

CREATE TABLE gadgets (id text PRIMARY KEY, label text);

CREATE TABLE "Sprockets" (id text, "team_id" text);

CREATE TABLE settings (id integer PRIMARY KEY, owner_team_id text, CONSTRAINT team_id UNIQUE (id));

CREATE UNLOGGED TABLE scratch (team text);

CREATE OR REPLACE FUNCTION noisy() RETURNS void LANGUAGE sql AS $$ CREATE TABLE not_real (team_id text) $$;
