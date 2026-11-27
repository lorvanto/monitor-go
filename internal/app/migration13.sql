-- Empty issuer means the probe has not verified an issuer for this observation.
ALTER TABLE monitors ADD COLUMN certificate_issuer TEXT NOT NULL DEFAULT '';
ALTER TABLE check_results ADD COLUMN certificate_issuer TEXT NOT NULL DEFAULT '';

CREATE TABLE ssl_daily_report (
 id INTEGER PRIMARY KEY CHECK(id=1),
 enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
 timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
 channel_ids TEXT NOT NULL DEFAULT '[]',
 version INTEGER NOT NULL DEFAULT 1,
 next_run_at INTEGER NOT NULL DEFAULT 0
);
INSERT INTO ssl_daily_report(id) VALUES(1);
INSERT INTO schema_migrations(version) VALUES(13);
