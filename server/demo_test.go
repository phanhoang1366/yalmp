package main

import (
	"os"
	"testing"
	"time"
)

// Explicit opt-in. Never open an existing database for fixture generation.
func TestGenerateDemo(t *testing.T) {
	path := os.Getenv("SW_DEMO")
	if path == "" {
		t.Skip("set SW_DEMO to a new database path")
	}
	file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	file.Close()
	db, e := openStore(path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	at := now()
	if e = seedRows(db, at, 7200); e != nil {
		t.Fatal(e)
	}
	if _, e = db.writer.Exec(`UPDATE readings SET data=json_set(data,'$.peak_g',6.5,'$.rms_g',0), impacts=3,vibrations=1 WHERE node='demo' AND at=?`, at-30000); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"gateway_metadata", "gateway_status", "gateway_motion", "gateway_health", "gateway_environment", "ios_metadata", "ios_status", "ios_motion_invalid", "ios_health_background", "ios_environment"} {
		s := fixture(t, name)
		s.at = at
		s.seen = at
		if s.source == "ios" || s.node == "iphone6s-01" {
			s.at -= 90000
			s.seen = s.at
		}
		s.stamp = time.UnixMilli(s.at).UTC().Format(time.RFC3339Nano)
		put(t, db, s)
	}
}
