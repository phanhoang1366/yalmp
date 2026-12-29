package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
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
	for _, name := range []string{"gateway_metadata", "gateway_status", "gateway_motion", "gateway_health", "gateway_position", "gateway_health_no_fix", "ios_metadata", "ios_status", "ios_motion_invalid", "ios_health_background", "ios_environment",
		"android_metadata", "android_motion", "android_environment", "android_health_no_env", "esp32_metadata", "esp32_environment", "future_metadata", "future_environment"} {
		s := fixture(t, name)
		s.at = at
		s.seen = at
		if name == "gateway_position" {
			s.at -= 10000
			s.data = strings.Replace(s.data, "2026-12-19T12:34:46.000Z", time.UnixMilli(s.at).UTC().Format(time.RFC3339Nano), 1)
		}
		if strings.HasPrefix(name, "ios_") {
			s.at -= 90000
			s.seen = s.at
		}
		s.stamp = time.UnixMilli(s.seen).UTC().Format(time.RFC3339Nano)
		put(t, db, s)
	}
	// Backfill a soil ramp and a wet/dry cycle before the latest snapshot.
	for i := 0; i < 60; i++ {
		adc := 4085
		if i%21 >= 8 {
			adc = 2600
		}
		if i == 32 {
			adc = -1
		}
		s := observation(t, at-300000, i, adc)
		*s.tick = 1000000 + int64(i)*5000
		s.session = "demo-rain"
		s.stamp = time.UnixMilli(s.at).UTC().Format(time.RFC3339Nano)
		s.data = strings.Replace(s.data, "2265", strconv.Itoa(3260-i*35), 1)
		put(t, db, s)
	}
	last := fixture(t, "gateway_environment")
	last.session = "demo-rain"
	*last.tick = 1300000
	last.at, last.seen = at, at
	last.stamp = time.UnixMilli(at).UTC().Format(time.RFC3339Nano)
	put(t, db, last)
	values := syntheticSoil(t)
	for i, adc := range values {
		s := fixture(t, "esp32_environment_analog")
		s.at = at - int64(len(values)-1-i)*5000
		s.seen = s.at
		*s.tick += int64(i) * 5000
		s.seq = strconv.Itoa(i + 1)
		s.key = "soil-" + s.seq
		s.stamp = time.UnixMilli(s.at).UTC().Format(time.RFC3339Nano)
		s.data = strings.Replace(s.data, "2265", strconv.Itoa(adc), 1)
		put(t, db, s)
	}
	// Two observation clocks, different cadences and a deliberate outage.
	for _, source := range []string{"gateway_motion", "ios_motion"} {
		s := fixture(t, source)
		config, err := loadSites("deploy/sites.example.json")
		if err != nil {
			t.Fatal(err)
		}
		id, member := config.find(s.node)
		ref := reference{Start: at - 220000, First: at - 339000, Last: at - 220000, Samples: 120, Coverage: 1, Session: "shared", Limits: config.Settings}
		data, err := json.Marshal(ref)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", s.node, id, member.Installation, ref.Start, string(data)); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 180; i++ {
			if i > 80 && i < 100 || s.gateway != "" && i%2 == 1 {
				continue
			}
			ms := at - int64(210-i)*1000
			if s.gateway != "" {
				ms += 230
			}
			hit := i == 130
			peak := 0.01 + float64(i%8)/1000
			if hit {
				peak = 1.5
			}
			_, e = db.writer.Exec(`INSERT INTO readings(node,kind,session,stamp,basis,at,seen,suspect,data,impacts)
			 VALUES(?,'MOT','shared',?,?,?,?,0,json_object('peak_g',?,'rms_g',0.009,'roll_deg',1.2,'pitch_deg',0.2,'valid',json('true')),?)`, s.node, time.UnixMilli(ms).UTC().Format(time.RFC3339Nano), s.basis, ms, ms, peak, hit)
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	for i := 0; i < 24; i++ {
		if i > 8 && i < 15 {
			continue
		}
		s := fixture(t, "ios_position")
		s.mode = "portable"
		s.at = at - int64(24-i)*5000
		s.seen = s.at
		s.stamp = time.UnixMilli(s.at).UTC().Format(time.RFC3339Nano)
		_, e = db.writer.Exec(`INSERT INTO readings(node,kind,session,mode,stamp,basis,at,seen,suspect,data)
		VALUES(?,'POS',?,?,?,?,?,?,0,json_object('latitude_deg',?,'longitude_deg',?,'horizontal_accuracy_m',8,'altitude_m',12.5,'valid',json('true'),'fix_at',?))`, s.node, s.session, s.mode, s.stamp, s.basis, s.at, s.seen, 0.002+float64(i)*0.00003, 0.003+float64(i)*0.00002, s.stamp)
		if e != nil {
			t.Fatal(e)
		}
	}
	// Exercise the actual analysis route over both clocks and the outage.
	a := &app{db: db}
	a.inventory, e = loadSites("deploy/sites.example.json")
	if e != nil {
		t.Fatal(e)
	}
	in := runStart("EXP-02")
	in.Start.Name = "Synthetic angle comparison"
	start, e := a.recordExperiment(t.Context(), 0, in, at-215000)
	if e != nil {
		t.Fatal(e)
	}
	for i, offset := range []int64{-210000, -149000, -148000, -87000, -86000, -25000} {
		entry := runEvent(i+1, "advance", 1+i/2)
		if i%2 == 0 {
			entry.Event.Type = "confirm"
			entry.Event.Value = numeric(float64(i / 2))
			entry.Event.Unit = "deg"
		}
		if _, e = a.recordExperiment(t.Context(), start.ID, entry, at+offset); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = a.recordExperiment(t.Context(), start.ID, runEvent(7, "finish", 0), at-20000); e != nil {
		t.Fatal(e)
	}
	rainFixture(t, a, at-1800000)
	outageFixture(t, a, at-2500000)
}
