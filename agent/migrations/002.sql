ALTER TABLE meta ADD COLUMN accounting_since INTEGER;

CREATE TABLE sessions (
    session_id TEXT PRIMARY KEY,
    pid INTEGER NOT NULL, username TEXT NOT NULL, started_at INTEGER,
    device TEXT NOT NULL, remote_ip TEXT NOT NULL DEFAULT '',
    ipv4 TEXT NOT NULL DEFAULT '', ipv6 TEXT NOT NULL DEFAULT '',
    ifindex INTEGER NOT NULL DEFAULT 0,
    base_up INTEGER NOT NULL DEFAULT 0, base_down INTEGER NOT NULL DEFAULT 0,
    last_up INTEGER NOT NULL DEFAULT 0, last_down INTEGER NOT NULL DEFAULT 0,
    counted_up INTEGER NOT NULL DEFAULT 0, counted_down INTEGER NOT NULL DEFAULT 0,
    incomplete INTEGER NOT NULL DEFAULT 0, counter_reset INTEGER NOT NULL DEFAULT 0,
    missing INTEGER NOT NULL DEFAULT 0, missing_since INTEGER,
    ended_at INTEGER, event_id TEXT UNIQUE,
    UNIQUE(pid, username, started_at)
) STRICT;
CREATE INDEX active_sessions ON sessions(missing) WHERE ended_at IS NULL;

-- 已计值保留补记前的口径；最终值为 Hook 原值，差额已扣除世代起点。
CREATE TABLE session_audits (
    session_id TEXT PRIMARY KEY REFERENCES sessions(session_id),
    revision INTEGER NOT NULL, ended_at INTEGER NOT NULL,
    reason TEXT NOT NULL, final_up INTEGER, final_down INTEGER,
    diff_up INTEGER, diff_down INTEGER, mismatch INTEGER NOT NULL DEFAULT 0
) STRICT;
