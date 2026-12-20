package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const prefix = "slopewatch/v1/nodes"

func fixture(t *testing.T, name string) sample {
	t.Helper()
	b, e := os.ReadFile("../common/fixtures/mqtt/" + name + ".json")
	if e != nil {
		t.Fatal(e)
	}
	var m object
	json.Unmarshal(b, &m)
	suffix := routes[str(m["message_type"])]
	if suffix == "" {
		suffix = "meta"
		if has(m, "online") {
			suffix = "status"
		}
	}
	at, _ := timestamp("2026-12-19T12:34:56.000Z")
	s, e := decode(prefix, prefix+"/"+str(m["node_id"])+"/"+suffix, b, at)
	if e != nil {
		t.Fatal(name, e)
	}
	return s
}
func testDB(t *testing.T) *store {
	t.Helper()
	db, e := openStore(filepath.Join(t.TempDir(), "test.db"), 30)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(db.close)
	return db
}
func put(t *testing.T, db *store, v ...sample) counts {
	t.Helper()
	c, e := db.batch(v)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestFixtures(t *testing.T) {
	files, _ := filepath.Glob("../common/fixtures/mqtt/*.json")
	if len(files) < 19 {
		t.Fatal("fixtures missing")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			s := fixture(t, strings.TrimSuffix(filepath.Base(f), ".json"))
			if put(t, testDB(t), s).stored != 1 {
				t.Fatal("not stored")
			}
		})
	}
}
func TestReplay(t *testing.T) {
	db := testDB(t)
	a := fixture(t, "gateway_motion")
	b := fixture(t, "gateway_motion_durable")
	diag := fixture(t, "gateway_health")
	diag.session = "new"
	if c := put(t, db, b, diag, b, a); c.stored != 3 || c.duplicates != 1 {
		t.Fatal(c)
	}
	var n int
	if e := db.reader.QueryRow("SELECT sum(impacts+vibrations) FROM readings").Scan(&n); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	db.close()
	db, e := openStore(db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	if put(t, db, b).duplicates != 1 {
		t.Fatal("restart")
	}
	b.hash[0]++
	if put(t, db, b).conflicts != 1 {
		t.Fatal("collision")
	}
	if e = db.prune(a.at + 31*day); e != nil {
		t.Fatal(e)
	}
	if e = db.reader.QueryRow("SELECT count(*) FROM readings").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if put(t, db, a).duplicates != 1 {
		t.Fatal("pruned key")
	}
}
func TestEventWrapAndRepeatedWindow(t *testing.T) {
	db := testDB(t)
	before := fixture(t, "gateway_motion")
	after := fixture(t, "gateway_motion_event")
	end, start := int64(4294967000), int64(704)
	before.tick = &end
	after.tick = &start
	before.data = `{"valid":true,"impact":false,"vibration_active":false,"impact_events":4294967295,"vibration_events":4294967295}`
	after.data = `{"valid":true,"impact":true,"vibration_active":true,"impact_events":0,"vibration_events":0}`
	after.at += 1000
	repeat := after
	repeat.key = "another transmission"
	repeat.at += 500
	put(t, db, before, after, repeat)
	var total, dups int
	if err := db.reader.QueryRow("SELECT sum(impacts+vibrations),sum(repeated) FROM readings").Scan(&total, &dups); err != nil || total != 2 || dups != 1 {
		t.Fatal(err, total, dups)
	}
}

func TestHistoryLoad(t *testing.T) {
	if os.Getenv("SW_LOAD") != "1" {
		t.Skip("set SW_LOAD=1")
	}
	db := testDB(t)
	start := time.Now()
	at := now()
	if e := seedRows(db, at, 1000000); e != nil {
		t.Fatal(e)
	}
	t.Log("seed", time.Since(start))
	var pages int
	db.reader.QueryRow("PRAGMA page_count").Scan(&pages)
	t.Log("pages", pages)
	a := app{db: db}
	done := make(chan struct{})
	writes := make(chan int)
	go func() {
		n := 0
		defer func() { writes <- n }()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				s := sample{node: "other", source: "gateway", kind: "HEALTH", session: "test", at: now(), seen: now(), data: "{}"}
				if _, err := db.batch([]sample{s}); err != nil {
					t.Error(err)
					return
				}
				n++
			}
		}
	}()
	defer func() { close(done); t.Log("concurrent commits", <-writes) }()
	for _, span := range []int64{900000, 7 * day} {
		w := httptest.NewRecorder()
		start = time.Now()
		a.handler().ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/api/v1/history?node=demo&field=peak_g&from=%d&to=%d", at-span, at), nil))
		var list []bucket
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) < 499 || len(list) > 501 {
			t.Fatal(w.Code, len(list))
		}
		t.Log(span, time.Since(start), len(list))
	}
}
func seedRows(db *store, at int64, n int) error {
	if _, e := db.writer.Exec("INSERT INTO nodes(node,source,site,last_seen) VALUES('demo','ios','',?)", at); e != nil {
		return e
	}
	for i := 0; i < n; i += 10000 {
		_, e := db.writer.Exec(`WITH RECURSIVE series(x) AS (VALUES(?) UNION ALL SELECT x+1 FROM series WHERE x<?)
 INSERT INTO readings(node,kind,session,seq,tick,extended,stamp,basis,at,seen,suspect,data,impacts)
 SELECT 'demo','MOT','test',x+1,x*1000,x*1000,strftime('%Y-%m-%dT%H:%M:%fZ',(?+x*1000)/1000.0,'unixepoch'),'measured_at',?+x*1000,?+x*1000,0,
 json_object('valid',json('true'),'peak_g',case when x%353=0 then 0.154 else 0.03+(x%17)*0.001 end,'rms_g',0.009+(x%7)*0.001,'roll_deg',1.2,'pitch_deg',-2.6,'impact',json(case when x%353=0 then 'true' else 'false' end),'vibration_active',json('false')),x%353=0 FROM series`, i, min(n, i+10000)-1, at-int64(n)*1000, at-int64(n)*1000, at-int64(n)*1000)
		if e != nil {
			return fmt.Errorf("seed: %w", e)
		}
	}
	return nil
}
