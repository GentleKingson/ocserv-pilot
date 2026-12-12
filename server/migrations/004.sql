CREATE TABLE commands (
    id TEXT PRIMARY KEY,
    node_id INTEGER NOT NULL,
    epoch_id TEXT NOT NULL,
    action TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    sent INTEGER NOT NULL DEFAULT 0,
    result TEXT,
    FOREIGN KEY (node_id, epoch_id) REFERENCES node_epochs(node_id, epoch_id)
) STRICT;
CREATE INDEX command_delivery ON commands(node_id, epoch_id, expires_at) WHERE result IS NULL;
CREATE INDEX command_time ON commands(created_at);
