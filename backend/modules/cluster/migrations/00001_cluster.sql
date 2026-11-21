-- +goose Up
-- Workspaces that run as the nodes of one cluster: started, stopped and
-- deleted together, scheduled all at once or not at all.
CREATE TABLE cluster_clusters (
    id varchar(16) NOT NULL,
    team_id uuid NOT NULL,
    created_by uuid,
    name varchar(128) NOT NULL,
    size integer NOT NULL,
    worker_id uuid NOT NULL,
    desired varchar(16) NOT NULL DEFAULT 'running',
    -- Stopped whole once no node has been used for this long; 0 never.
    idle_timeout_s integer NOT NULL DEFAULT 0,
    -- Why it was last stopped by the platform rather than by someone.
    stop_reason varchar(32) NOT NULL DEFAULT '',
    started_at timestamptz,
    -- The nodes reach each other over ssh with this key, sealed.
    ssh_key bytea NOT NULL,
    ssh_public varchar(256) NOT NULL,
    -- The volume every node mounts besides its own, if any.
    shared_volume_id varchar(16),
    shared_path varchar(256) NOT NULL DEFAULT '',
    shared_read_only boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_cluster_clusters PRIMARY KEY (id),
    CONSTRAINT fk_cluster_clusters_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_cluster_clusters_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_cluster_clusters_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE,
    CONSTRAINT fk_cluster_clusters_shared_volume_id_volumes FOREIGN KEY (shared_volume_id) REFERENCES volumes (id) ON DELETE SET NULL,
    CONSTRAINT ck_cluster_clusters_size CHECK (size BETWEEN 2 AND 64),
    CONSTRAINT ck_cluster_clusters_desired CHECK (desired IN ('running', 'stopped'))
);
CREATE INDEX ix_cluster_clusters_team_id ON cluster_clusters (team_id);
CREATE INDEX ix_cluster_clusters_worker_id ON cluster_clusters (worker_id);
CREATE INDEX ix_cluster_clusters_shared_volume_id ON cluster_clusters (shared_volume_id);

CREATE TABLE cluster_members (
    cluster_id varchar(16) NOT NULL,
    workspace_id varchar(16) NOT NULL,
    rank integer NOT NULL,
    CONSTRAINT pk_cluster_members PRIMARY KEY (cluster_id, rank),
    CONSTRAINT uq_cluster_members_workspace_id UNIQUE (workspace_id),
    CONSTRAINT fk_cluster_members_cluster_id_cluster_clusters FOREIGN KEY (cluster_id) REFERENCES cluster_clusters (id) ON DELETE CASCADE,
    CONSTRAINT fk_cluster_members_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE cluster_members;
DROP TABLE cluster_clusters;
