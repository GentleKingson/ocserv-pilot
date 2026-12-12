CREATE TABLE commands (
    id TEXT PRIMARY KEY,
    node_id INTEGER NOT NULL,
    epoch_id TEXT NOT NULL,
    started_at INTEGER NOT NULL DEFAULT (unixepoch()),
    result TEXT,
    confirmed INTEGER NOT NULL DEFAULT 0
) STRICT;
