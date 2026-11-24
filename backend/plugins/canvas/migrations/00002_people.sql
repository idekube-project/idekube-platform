-- +goose Up
-- The people of an LMS connected to accounts of the platform, by those
-- accounts: a launch names someone on the LMS, and acts as an account only
-- once its owner, signed in to the platform, connected it. A connection is
-- not a way to sign in.
CREATE TABLE canvas_people (
    platform_id uuid NOT NULL,
    -- Who the LMS's launches name: the id token's subject.
    subject varchar(255) NOT NULL,
    user_id uuid NOT NULL,
    -- What the LMS said of them when they connected, to tell connections apart.
    name varchar(255) NOT NULL DEFAULT '',
    email varchar(320) NOT NULL DEFAULT '',
    connected_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_canvas_people PRIMARY KEY (platform_id, subject),
    CONSTRAINT fk_canvas_people_platform_id_canvas_platforms FOREIGN KEY (platform_id) REFERENCES canvas_platforms (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_people_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX ix_canvas_people_user_id ON canvas_people (user_id);

-- contract: launches no longer make accounts, and no release read it.
ALTER TABLE canvas_platforms DROP COLUMN auto_create;

-- +goose Down
ALTER TABLE canvas_platforms ADD COLUMN auto_create boolean NOT NULL DEFAULT true;
DROP TABLE canvas_people;
