-- +goose Up
-- Who of its team may reach a workspace, besides what administrators allow,
-- whose rules are read before these.
CREATE TABLE network_rules (
    workspace_id varchar(16) NOT NULL,
    position integer NOT NULL,
    protocol varchar(8) NOT NULL,
    -- A port or a range of them; empty is every port.
    ports varchar(11) NOT NULL DEFAULT '',
    -- One workspace of the team; NULL is every one.
    peer_workspace_id varchar(16),
    note varchar(200) NOT NULL DEFAULT '',
    CONSTRAINT pk_network_rules PRIMARY KEY (workspace_id, position),
    CONSTRAINT fk_network_rules_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_network_rules_peer_workspace_id_workspaces FOREIGN KEY (peer_workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE,
    CONSTRAINT ck_network_rules_protocol CHECK (protocol IN ('any', 'tcp', 'udp'))
);
CREATE INDEX ix_network_rules_peer_workspace_id ON network_rules (peer_workspace_id);

-- +goose Down
DROP TABLE network_rules;
