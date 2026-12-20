CREATE TABLE nodes(
 node TEXT PRIMARY KEY, source TEXT NOT NULL, site TEXT NOT NULL,
 meta TEXT, meta_seen INTEGER, status TEXT, status_seen INTEGER, last_seen INTEGER
) STRICT;
CREATE TABLE identities(key BLOB PRIMARY KEY, digest BLOB NOT NULL, seen INTEGER NOT NULL) STRICT;
CREATE INDEX expiry ON identities(seen);
CREATE TABLE conflicts(node TEXT, seen INTEGER, digest BLOB) STRICT;
CREATE INDEX conflict_age ON conflicts(seen);
CREATE TABLE readings(
 id INTEGER PRIMARY KEY, node TEXT NOT NULL REFERENCES nodes, kind TEXT NOT NULL,
 session TEXT NOT NULL, gateway TEXT, mode TEXT, record TEXT, seq TEXT,
 stamp TEXT NOT NULL, basis TEXT NOT NULL, tick INTEGER, extended INTEGER,
 at INTEGER NOT NULL, seen INTEGER NOT NULL, suspect INTEGER NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)), repeated INTEGER NOT NULL DEFAULT 0,
 impacts INTEGER DEFAULT 0, vibrations INTEGER DEFAULT 0,
 valid INTEGER AS (data->>'valid'),
 peak_g REAL AS (data->>'peak_g'), rms_g REAL AS (data->>'rms_g'),
 roll_deg REAL AS (data->>'roll_deg'), pitch_deg REAL AS (data->>'pitch_deg'),
 temperature_c REAL AS (data->>'temperature_c'), humidity_percent REAL AS (data->>'humidity_percent'),
 rain_raw INTEGER AS (data->>'rain_raw'), soil_raw INTEGER AS (data->>'soil_raw'),
 pressure_hpa REAL AS (data->>'pressure_hpa'),
 latitude_deg REAL AS (data->>'latitude_deg'), longitude_deg REAL AS (data->>'longitude_deg'),
 altitude_m REAL AS (data->>'altitude_m'), horizontal_accuracy_m REAL AS (data->>'horizontal_accuracy_m'),
 battery_pct REAL AS (data->>'battery_pct'), serial_connected INTEGER AS (data->>'$.health.serial_connected')
) STRICT;
CREATE INDEX history ON readings(node,kind,at,peak_g,rms_g,impacts,vibrations,suspect);
CREATE TABLE last_valid(node TEXT, field TEXT, at INTEGER NOT NULL,
 PRIMARY KEY(node,field)) STRICT, WITHOUT ROWID;
CREATE INDEX age ON readings(at);
CREATE INDEX captures ON readings(node,kind,session,extended) WHERE repeated=0 AND suspect=0;
CREATE INDEX events ON readings(at) WHERE impacts>0 OR vibrations>0;
PRAGMA user_version=1;
