CREATE TABLE deployments(
 node TEXT PRIMARY KEY, site TEXT NOT NULL, role TEXT NOT NULL, installation TEXT NOT NULL,
 since INTEGER NOT NULL, reset_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE baselines(
 revision INTEGER PRIMARY KEY, node TEXT NOT NULL, site TEXT NOT NULL, installation TEXT NOT NULL,
 start INTEGER NOT NULL, stop INTEGER, reference TEXT NOT NULL CHECK(json_valid(reference))
) STRICT;
CREATE UNIQUE INDEX active_reference ON baselines(node) WHERE stop IS NULL;
CREATE INDEX reference_history ON baselines(node,start);
CREATE INDEX deployment ON readings(node,at,id) WHERE suspect=0 AND mode='portable';
CREATE TRIGGER portable_move AFTER INSERT ON readings WHEN NEW.mode='portable' AND NEW.suspect=0 BEGIN
 UPDATE baselines SET stop=max(start,NEW.at) WHERE node=NEW.node AND (stop IS NULL OR stop>NEW.at)
 AND (start<=NEW.at OR reference->>'first_at'<=NEW.at);
END;
PRAGMA user_version=2;
