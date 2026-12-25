-- Keep policy definitions once, independently of the raw readings TTL.
CREATE TABLE warning_policies(
 digest TEXT PRIMARY KEY, definition TEXT NOT NULL CHECK(json_valid(definition))
) STRICT, WITHOUT ROWID;
CREATE TABLE warning_events(
 id INTEGER PRIMARY KEY AUTOINCREMENT, site TEXT NOT NULL, at INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('transition','quality','configuration')),
 policy TEXT NOT NULL REFERENCES warning_policies(digest),
 detail TEXT NOT NULL CHECK(json_valid(detail))
) STRICT;
CREATE INDEX warning_recent ON warning_events(site,id);
CREATE INDEX warning_kind ON warning_events(site,kind,id);
CREATE INDEX warning_expiry ON warning_events(at) WHERE kind='quality';
CREATE TABLE warning_states(
 site TEXT PRIMARY KEY, checkpoint_at INTEGER NOT NULL,
 snapshot TEXT NOT NULL CHECK(json_valid(snapshot))
) STRICT, WITHOUT ROWID;
PRAGMA user_version=5;
