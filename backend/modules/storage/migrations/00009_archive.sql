-- Archives: a volume's contents moved to the object store, its claim gone
-- from its worker's cluster, until it is restored.

-- +goose Up
-- What is asked of a volume's archive: out (archive it), archived (keep it
-- there, without a claim), in (restore it); null when it is a plain volume.
ALTER TABLE volumes ADD COLUMN archive varchar(16);
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_archive CHECK (archive IN ('out', 'archived', 'in'));
-- The transfer that moves it; its objects are named after it.
ALTER TABLE volumes ADD COLUMN transfer_id uuid;
-- What its archive holds once it is made, compressed, and when it was.
ALTER TABLE volumes ADD COLUMN archived_mb bigint;
ALTER TABLE volumes ADD COLUMN archived_at timestamptz;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_transfer CHECK ((archive IS NULL) = (transfer_id IS NULL));

ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase
    CHECK (phase IN ('unbound', 'pending', 'ready', 'failed', 'lost', 'deleting', 'archiving', 'archived', 'restoring'));

-- +goose Down
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase
    CHECK (phase IN ('unbound', 'pending', 'ready', 'failed', 'lost', 'deleting'));
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_transfer;
ALTER TABLE volumes DROP COLUMN archived_at;
ALTER TABLE volumes DROP COLUMN archived_mb;
ALTER TABLE volumes DROP COLUMN transfer_id;
ALTER TABLE volumes DROP COLUMN archive;
