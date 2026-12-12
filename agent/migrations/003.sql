CREATE INDEX pending_hours ON traffic_hourly(hour_start, username) WHERE revision > acked_revision;
CREATE INDEX pending_audits ON session_audits(ended_at, session_id);
