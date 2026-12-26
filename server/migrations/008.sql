-- No backfill. Only the live evaluator and explicit admin tests enqueue.
CREATE TABLE notifications(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 site TEXT NOT NULL, destination TEXT NOT NULL,
 category TEXT NOT NULL, transition_id INTEGER REFERENCES warning_events(id),
 episode INTEGER NOT NULL, request_id TEXT UNIQUE,
 created INTEGER NOT NULL, expires INTEGER NOT NULL, payload TEXT NOT NULL CHECK(json_valid(payload)),
 status TEXT NOT NULL CHECK(status IN ('pending','sending','retrying','delivered','failed','expired','suppressed','dry-run')),
 attempts INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL, attempted INTEGER, delivered INTEGER,
 failed_at INTEGER, last_failure TEXT, error TEXT, message_id TEXT,
 UNIQUE(transition_id,destination)
) STRICT;
CREATE INDEX notification_work ON notifications(due,id) WHERE status IN ('pending','retrying');
CREATE INDEX notification_site ON notifications(site,id) WHERE status IN ('pending','retrying','sending');
CREATE INDEX notification_episode ON notifications(site,episode,destination,category,status);
CREATE INDEX notification_retention ON notifications(created);
CREATE INDEX notification_counts ON notifications(status);
CREATE INDEX notification_tests ON notifications(created) WHERE request_id IS NOT NULL;
CREATE INDEX notification_failure ON notifications(failed_at) WHERE failed_at IS NOT NULL;
CREATE INDEX notification_success ON notifications(delivered) WHERE delivered IS NOT NULL;

-- A small checkpoint for the current episode, independent of the warning FSM.
CREATE TABLE notification_sites(
 site TEXT PRIMARY KEY, destination TEXT NOT NULL, episode INTEGER NOT NULL,
 held INTEGER NOT NULL, lost INTEGER NOT NULL
) STRICT, WITHOUT ROWID;
CREATE TABLE notification_limit(
 destination TEXT PRIMARY KEY, resume_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;
PRAGMA user_version=8;
