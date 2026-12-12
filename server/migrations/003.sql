CREATE TABLE admins (
    id INTEGER PRIMARY KEY CHECK(id=1),
    password_hash BLOB NOT NULL
) STRICT;
CREATE TABLE web_sessions (
    hash BLOB PRIMARY KEY,
    expires_at INTEGER NOT NULL
) STRICT;
CREATE INDEX traffic_time ON traffic_hourly(hour_start);
