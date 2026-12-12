CREATE TABLE meta (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    epoch_id TEXT NOT NULL
) STRICT;

-- 仅在新库迁移时生成 UUID v4，固定版本位与变体位。
INSERT INTO meta VALUES (1, lower(
    hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) ||
    '-' || substr('89ab', 1 + (random() & 3), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))
));

CREATE TABLE traffic_hourly (
    username TEXT NOT NULL,
    hour_start INTEGER NOT NULL,
    upload_bytes INTEGER NOT NULL CHECK (upload_bytes >= 0),
    download_bytes INTEGER NOT NULL CHECK (download_bytes >= 0),
    revision INTEGER NOT NULL CHECK (revision > 0),
    acked_revision INTEGER NOT NULL DEFAULT 0 CHECK (acked_revision BETWEEN 0 AND revision),
    PRIMARY KEY (username, hour_start)
) STRICT;
