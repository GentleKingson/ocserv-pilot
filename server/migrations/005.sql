CREATE TABLE rate_samples (
    sampled_at INTEGER PRIMARY KEY,
    up_rate REAL NOT NULL,
    down_rate REAL NOT NULL,
    partial INTEGER NOT NULL CHECK(partial IN (0, 1))
) STRICT;
