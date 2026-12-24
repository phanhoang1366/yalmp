package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func packetFixture(t *testing.T, name string) object {
	t.Helper()
	raw, err := os.ReadFile("../common/fixtures/mqtt/" + name + ".json")
	var m object
	if err != nil || json.Unmarshal(raw, &m) != nil {
		t.Fatal(name, err)
	}
	return m
}

func readPacket(t *testing.T, m object, seen int64) sample {
	t.Helper()
	s, err := decode(prefix, prefix+"/"+str(m["node_id"])+"/"+routes[str(m["message_type"])], []byte(encode(m)), seen)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPositionContract(t *testing.T) {
	raw, err := os.ReadFile("../common/fixtures/mqtt_pos_rejected.json")
	var cases []struct {
		Name     string
		Override object
	}
	if err != nil || json.Unmarshal(raw, &cases) != nil || len(cases) == 0 {
		t.Fatal(err)
	}
	for _, name := range []string{"ios_position", "gateway_position"} {
		base := fixture(t, name)
		for _, tc := range cases {
			m := packetFixture(t, name)
			for key, value := range tc.Override {
				m["data"].(object)[key] = value
			}
			if _, err := decode(prefix, prefix+"/"+base.node+"/telemetry/position", []byte(encode(m)), base.seen); err != invalid {
				t.Errorf("%s %s: %v", name, tc.Name, err)
			}
		}
		m := packetFixture(t, name)
		d := m["data"].(object)
		for _, key := range []string{"horizontal_accuracy_m", "hdop", "altitude_m", "fix_quality", "satellites"} {
			d[key] = nil
		}
		readPacket(t, m, base.seen)
		d["hdop"], d["satellites"], d["horizontal_accuracy_m"] = 0, 0, 0
		readPacket(t, m, base.seen)
		delete(d, "fix_at")
		d["fix_time_source"] = "untrusted"
		if !readPacket(t, m, base.seen).suspect {
			t.Fatal("untimed fix became current")
		}
		d["fix_at"] = base.stamp
		if !readPacket(t, m, base.seen).suspect {
			t.Fatal("discarded untrusted provenance")
		}
	}
	if s := fixture(t, "ios_position"); s.at != s.seen || s.suspect {
		t.Fatal("legacy fix age applied twice")
	}
	if s := fixture(t, "direct_position_cached"); s.seen-s.at != 90000 || s.suspect || s.basis != "measured_at" {
		t.Fatal("cached direct fix", s)
	}
}

func TestGatewayPositionHistory(t *testing.T) {
	a := service(t)
	p := fixture(t, "gateway_position")
	if p.at != p.seen-10000 || p.basis != "received_at" || p.gateway == "" || p.suspect || *p.tick != 720000 {
		t.Fatal(p)
	}
	// A newer snapshot can carry an older fix, and can arrive first.
	m := packetFixture(t, "gateway_position")
	m["sequence"], m["mcu_uptime_ms"] = 44, 720100
	d := m["data"].(object)
	d["fix_at"], d["fix_age_s"], d["satellites"] = "2026-12-19T12:34:40.000Z", 16, 5
	older := readPacket(t, m, p.seen)
	m["sequence"], m["mcu_uptime_ms"] = 45, 721000
	d["fix_age_s"], d["hdop"] = 17, 99
	repeat := readPacket(t, m, p.seen+1000)
	untrusted := fixture(t, "gateway_position_untrusted")
	if c := put(t, a.db, older, p, repeat, p, untrusted); c.duplicates != 1 || c.stored != 4 {
		t.Fatal(c)
	}
	var nodes []struct {
		Last   map[string]int64 `json:"last_valid"`
		Latest map[string]struct {
			At, Seen, Tick             int64
			Stamp, Basis, Gateway, Seq string
			Data                       object
		}
	}
	body := request(t, a, "nodes", 200)
	if json.Unmarshal([]byte(body), &nodes) != nil || len(nodes) != 1 {
		t.Fatal(body)
	}
	pos := nodes[0].Latest["POS"]
	if pos.At != p.at || pos.Seen != p.seen || pos.Stamp != p.stamp || pos.Basis != p.basis || pos.Gateway != p.gateway || pos.Tick != *p.tick || pos.Seq != "42" || pos.Data["hdop"] != 0.9 || has(pos.Data, "horizontal_accuracy_m") || nodes[0].Last["satellites"] != p.at || nodes[0].Last["latitude_deg"] != p.at {
		t.Fatal(body)
	}
	q := fmt.Sprintf("?node=%s&from=%d&to=%d", p.node, older.at, p.seen+2000)
	var path []fix
	body = request(t, a, "track"+q, 200)
	if json.Unmarshal([]byte(body), &path) != nil || len(path) != 2 || path[0].At != older.at || path[1].At != p.at || path[1].Break || path[1].Lat != 0.005 || path[1].Lon != 0.006 {
		t.Fatal(body)
	}
	for field, value := range map[string]float64{"satellites": 8, "hdop": 0.9, "fix_quality": 1, "altitude_m": 25.5, "latitude_deg": 0.005, "longitude_deg": 0.006} {
		var points []bucket
		body = request(t, a, "history"+q+"&times=1&field="+field, 200)
		if json.Unmarshal([]byte(body), &points) != nil || len(points) != 2 || points[1].High == nil || *points[1].High != value || points[1].HighAt == nil || *points[1].HighAt != p.at {
			t.Fatal(field, body)
		}
	}
	body = request(t, a, "export.csv"+q+"&field=hdop", 200)
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(rows) != 5 || rows[2][16] != "true" || rows[3][1] != p.stamp || rows[3][2] != p.basis || rows[3][10] != "0.9" || rows[3][13] != pos.Data["fix_at"] || rows[3][14] != "receiver" || rows[4][9] != "1" || rows[4][14] != "untrusted" {
		t.Fatal(body, err)
	}
}

func TestPositionFreshnessAndLoss(t *testing.T) {
	a := service(t)
	seen := now()
	stamp := func(age int64) string { return time.UnixMilli(seen - age).UTC().Format(time.RFC3339Nano) }
	m := packetFixture(t, "gateway_position")
	m["received_at"] = stamp(0)
	data := m["data"].(object)
	data["fix_at"], data["fix_age_s"] = stamp(45000), 45
	stale := func(want bool) {
		t.Helper()
		var nodes []struct {
			Latest map[string]struct{ Stale bool }
		}
		body := request(t, a, "nodes", 200)
		if json.Unmarshal([]byte(body), &nodes) != nil || len(nodes) != 1 {
			t.Fatal(body)
		}
		if p, ok := nodes[0].Latest["POS"]; !ok || p.Stale != want {
			t.Fatal(body)
		}
	}
	put(t, a.db, readPacket(t, m, seen))
	stale(true)
	m["sequence"] = 43
	data["fix_at"], data["fix_age_s"] = stamp(8000), 8
	put(t, a.db, readPacket(t, m, seen))
	stale(false)
	h := packetFixture(t, "gateway_health_no_fix")
	h["reported_at"] = stamp(4000)
	put(t, a.db, readPacket(t, h, seen))
	stale(true)
	h["reported_at"] = stamp(3000)
	h["health"].(object)["fix_available"] = true
	put(t, a.db, readPacket(t, h, seen))
	stale(true)
	m["sequence"] = 44
	data["fix_at"], data["fix_age_s"] = stamp(1000), 1
	put(t, a.db, readPacket(t, m, seen))
	stale(false)
	var path []fix
	q := fmt.Sprintf("track?node=bridge-gps&from=%d&to=%d", seen-10000, seen+1)
	body := request(t, a, q, 200)
	if json.Unmarshal([]byte(body), &path) != nil || len(path) != 2 || !path[1].Break {
		t.Fatal("track crossed a reported GPS outage", body)
	}
}

func TestPositionAgeBoundsAndDirectHealth(t *testing.T) {
	a := service(t)
	seen := now()
	pos := packetFixture(t, "direct_position_cached")
	data := pos["data"].(object)
	pos["measured_at"] = time.UnixMilli(seen).UTC().Format(time.RFC3339Nano)
	data["fix_at"] = time.UnixMilli(seen - 5000).UTC().Format(time.RFC3339Nano)
	data["fix_age_s"] = 31
	put(t, a.db, readPacket(t, pos, seen))
	if body := request(t, a, "nodes", 200); !strings.Contains(body, `"stale":true`) {
		t.Fatal("ignored already old fix", body)
	}
	// Replaying the same coordinates with a younger age cannot refresh them.
	pos["sequence"] = 7
	data["fix_age_s"] = 5
	put(t, a.db, readPacket(t, pos, seen))
	if body := request(t, a, "nodes", 200); !strings.Contains(body, `"stale":true`) {
		t.Fatal("repeat affected freshness", body)
	}
	pos["sequence"] = 8
	data["fix_at"] = time.UnixMilli(seen - 2000).UTC().Format(time.RFC3339Nano)
	data["fix_age_s"] = 2
	put(t, a.db, readPacket(t, pos, seen))
	h := packetFixture(t, "direct_heartbeat")
	h["message_type"], h["sequence"], h["measured_at"] = "HEALTH", 9, pos["measured_at"]
	h["data"] = object{"receiver_connected": false}
	put(t, a.db, readPacket(t, h, seen))
	var nodes []struct {
		Latest map[string]struct{ Stale bool }
	}
	body := request(t, a, "nodes", 200)
	if json.Unmarshal([]byte(body), &nodes) != nil || len(nodes) != 1 || !nodes[0].Latest["POS"].Stale || nodes[0].Latest["HEALTH"].Stale {
		t.Fatal("direct receiver disconnect", body)
	}
}

func TestUntimedPositionAndDurableRetry(t *testing.T) {
	a := service(t)
	u := fixture(t, "gateway_position_untrusted")
	put(t, a.db, u, fixture(t, "gateway_health_no_fix"))
	if body := request(t, a, "nodes", 200); strings.Contains(body, "latitude_deg") || !strings.Contains(body, `"fix_available":false`) {
		t.Fatal(body)
	}
	p := fixture(t, "esp32_gateway_position")
	m := packetFixture(t, "esp32_gateway_position")
	m["data"].(object)["longitude_deg"] = 1
	if p.record == "" || p.source != "esp32" || p.suspect {
		t.Fatal(p)
	}
	if c := put(t, a.db, p, readPacket(t, m, p.seen), p); c.duplicates != 1 || c.conflicts != 1 || c.stored != 1 {
		t.Fatal(c)
	}
}

func TestEnvelopeIndependentOfPlatform(t *testing.T) {
	for _, name := range []string{"gateway_motion", "gateway_environment", "gateway_position", "gateway_heartbeat", "gateway_health", "ios_motion", "ios_environment", "ios_position", "direct_heartbeat", "ios_health"} {
		m := packetFixture(t, name)
		m["source"] = "future.v2"
		readPacket(t, m, fixture(t, name).seen)
	}
	for _, name := range []string{"gateway_health_no_fix", "ios_health"} {
		m := packetFixture(t, name)
		h := m["health"]
		if h == nil {
			h = m["data"]
		}
		h.(object)["receiver_connected"] = 1
		if _, err := decode(prefix, prefix+"/"+str(m["node_id"])+"/diagnostics", []byte(encode(m)), now()); err != invalid {
			t.Fatal(name, err)
		}
	}
}
