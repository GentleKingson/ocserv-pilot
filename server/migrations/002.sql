ALTER TABLE nodes ADD COLUMN clock_rtt_seconds REAL;

CREATE TABLE session_audits (
    node_id INTEGER NOT NULL,
    epoch_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    ended_at INTEGER NOT NULL,
    username TEXT NOT NULL,
    detail TEXT NOT NULL,
    PRIMARY KEY (node_id, epoch_id, session_id),
    FOREIGN KEY (node_id, epoch_id) REFERENCES node_epochs(node_id, epoch_id)
) STRICT;
CREATE INDEX audit_end ON session_audits(ended_at);
