-- At most one committed evaluator snapshot per site and UTC five-second bucket.
-- The sample time is the evaluation time, independent of the write delay.
CREATE TABLE warning_samples(
 site TEXT NOT NULL, bucket INTEGER NOT NULL, at INTEGER NOT NULL,
 sai REAL, observed REAL NOT NULL, coverage REAL NOT NULL,
 quality TEXT NOT NULL, assessment_quality TEXT NOT NULL,
 policy TEXT NOT NULL REFERENCES warning_policies(digest),
 PRIMARY KEY(site,bucket)
) STRICT, WITHOUT ROWID;
CREATE INDEX warning_samples_expiry ON warning_samples(bucket);
CREATE INDEX warning_timeline ON warning_events(site,kind,at,id);
PRAGMA user_version=6;
