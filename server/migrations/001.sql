CREATE TABLE nodes (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    token_hash BLOB UNIQUE CHECK (length(token_hash) = 32),
    last_heartbeat INTEGER,
    version TEXT,
    clock_offset_seconds REAL
) STRICT;

CREATE TABLE node_epochs (
    node_id INTEGER NOT NULL REFERENCES nodes(id),
    epoch_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending', 'current', 'retired')),
    PRIMARY KEY (node_id, epoch_id)
) STRICT;
CREATE UNIQUE INDEX current_epoch ON node_epochs(node_id) WHERE state = 'current';

CREATE TABLE traffic_hourly (
    node_id INTEGER NOT NULL,
    epoch_id TEXT NOT NULL,
    username TEXT NOT NULL,
    hour_start INTEGER NOT NULL,
    upload_bytes INTEGER NOT NULL CHECK (upload_bytes >= 0),
    download_bytes INTEGER NOT NULL CHECK (download_bytes >= 0),
    revision INTEGER NOT NULL CHECK (revision > 0),
    PRIMARY KEY (node_id, epoch_id, username, hour_start),
    FOREIGN KEY (node_id, epoch_id) REFERENCES node_epochs(node_id, epoch_id)
) STRICT;
