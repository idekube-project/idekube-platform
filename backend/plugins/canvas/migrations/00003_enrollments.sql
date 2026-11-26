-- +goose Up
-- Each LMS participant's course enrollment is bound to one platform account so
-- disconnecting and reconnecting cannot enroll extra accounts or multiply quota.
CREATE TABLE canvas_enrollments (
    platform_id uuid NOT NULL,
    context_id varchar(255) NOT NULL,
    subject varchar(255) NOT NULL,
    user_id uuid NOT NULL,
    teaches boolean NOT NULL DEFAULT false,
    enrolled_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_canvas_enrollments PRIMARY KEY (platform_id, context_id, subject),
    CONSTRAINT fk_canvas_enrollments_course FOREIGN KEY (platform_id, context_id) REFERENCES canvas_courses (platform_id, context_id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_enrollments_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE canvas_enrollments;
