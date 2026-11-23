-- The images an installation shows as its own: the logo, the favicon and
-- the backdrop of the sign-in page. They are small, few and read by every
-- visitor, so they live in the database and are served with long caching:
-- their digest names their version.

-- +goose Up
CREATE TABLE branding_images (
    name varchar(32) NOT NULL,
    content_type varchar(64) NOT NULL,
    data bytea NOT NULL,
    digest varchar(64) NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_branding_images PRIMARY KEY (name)
);
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON branding_images FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TABLE branding_images;
