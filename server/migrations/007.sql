-- The small run document freezes the plan and records its current step.
-- Event rows are append-only. Neither table depends on retained readings.
CREATE TABLE experiments(
 id INTEGER PRIMARY KEY, site TEXT NOT NULL, name TEXT NOT NULL, template TEXT NOT NULL,
 started_at INTEGER NOT NULL, ended_at INTEGER,
 status TEXT NOT NULL CHECK(status IN ('running','completed','aborted')),
 revision INTEGER NOT NULL, data TEXT NOT NULL CHECK(json_valid(data)),
 CHECK((status='running')=(ended_at IS NULL)), CHECK(ended_at>=started_at)
) STRICT;
CREATE UNIQUE INDEX experiment_active ON experiments(site) WHERE status='running';
CREATE INDEX experiment_recent ON experiments(site,id);
CREATE TABLE experiment_events(
 experiment INTEGER NOT NULL REFERENCES experiments(id), revision INTEGER NOT NULL,
 at INTEGER NOT NULL, request_id TEXT NOT NULL UNIQUE, fingerprint BLOB NOT NULL,
 detail TEXT NOT NULL CHECK(json_valid(detail)),
 PRIMARY KEY(experiment,revision)
) STRICT, WITHOUT ROWID;
CREATE INDEX experiment_maintenance ON maintenance(node,started_at);
PRAGMA user_version=7;
