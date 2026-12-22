CREATE TABLE maintenance(
 id INTEGER PRIMARY KEY, node TEXT NOT NULL REFERENCES nodes,
 started_at INTEGER NOT NULL, expires_at INTEGER, ended_at INTEGER,
 reason TEXT NOT NULL,
 CHECK(expires_at IS NULL OR expires_at>started_at),
 CHECK(ended_at IS NULL OR ended_at>=started_at),
 CHECK(ended_at IS NULL OR expires_at IS NULL OR ended_at<=expires_at)
) STRICT;
CREATE UNIQUE INDEX maintenance_open ON maintenance(node) WHERE ended_at IS NULL;
CREATE INDEX maintenance_latest ON maintenance(node,id DESC);
PRAGMA user_version=3;
