-- Widen volume_shares.access to support mount-by-clone ('clone') alongside
-- 'ro' and 'rw', and allow archived volumes to have no worker (e.g. after
-- their original worker is removed) until restored to a chosen worker.

-- +goose Up
-- contract: widening volume_shares.access from varchar(2) to varchar(16) to support 'clone'; earlier releases only read/write 'ro' and 'rw'.
ALTER TABLE volume_shares ALTER COLUMN access TYPE varchar(16);
ALTER TABLE volume_shares DROP CONSTRAINT ck_volume_shares_access;
ALTER TABLE volume_shares ADD CONSTRAINT ck_volume_shares_access CHECK (access IN ('ro', 'rw', 'clone'));

ALTER TABLE volumes DROP CONSTRAINT ck_volumes_unbound;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_unbound
    CHECK ((phase = 'unbound' AND worker_id IS NULL) OR (phase <> 'unbound' AND (worker_id IS NOT NULL OR archive = 'archived')));

-- +goose Down
DELETE FROM volume_shares WHERE access = 'clone';
ALTER TABLE volume_shares DROP CONSTRAINT ck_volume_shares_access;
ALTER TABLE volume_shares ALTER COLUMN access TYPE varchar(2);
ALTER TABLE volume_shares ADD CONSTRAINT ck_volume_shares_access CHECK (access IN ('ro', 'rw'));

ALTER TABLE volumes DROP CONSTRAINT ck_volumes_unbound;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_unbound CHECK ((phase = 'unbound') = (worker_id IS NULL));
