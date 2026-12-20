package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestAgeLimits(t *testing.T) {
	zero, period := int64(0), int64(300)
	for _, tc := range []struct {
		k     string
		c     cadence
		limit int64
	}{
		{"MOT", cadence{}, 5000}, {"ENV", cadence{}, 15000}, {"HEALTH", cadence{}, 20000}, {"HB", cadence{}, 15000}, {"POS", cadence{}, 30000}, {"POS", cadence{Position: &zero}, 10000}, {"POS", cadence{Position: &period}, 630000}, {"ENV", cadence{Env: 20}, 60000}, {"HEALTH", cadence{Health: 30}, 60000},
	} {
		for _, age := range []int64{-1, 5001, tc.limit, tc.limit + 1} {
			n := object{"status": json.RawMessage(`{"online":false}`)}
			r := object{"at": int64(1000000) - age, "seen": int64(1000000), "session": "s", "data": json.RawMessage("{}")}
			applyFreshness(n, map[string]object{tc.k: r}, 1000000, tc.c)
			if r["stale"] != (age < 0 || age > tc.limit) || n["state"] != "Disconnected" {
				t.Fatal(tc, age, n, r)
			}
		}
	}
}
func TestPressureAndPartialFailure(t *testing.T) {
	a := service(t)
	s := fixture(t, "ios_environment")
	s.at = now() - 6000
	s.seen = now()
	d := fixture(t, "ios_health_background")
	d.at = s.at - 1000
	d.data = `{"environment_stale":true}`
	g := fixture(t, "gateway_environment_valid")
	g.at = now() - 1000
	h := fixture(t, "gateway_health")
	h.at = g.at
	put(t, a.db, s, d, g, h)
	var nodes []struct {
		Latest map[string]struct {
			At     int64
			Stale  bool
			Fields map[string]bool `json:"field_stale"`
		}
	}
	load := func() {
		nodes = nil
		if e := json.Unmarshal([]byte(request(t, a, "nodes", 200)), &nodes); e != nil || len(nodes) != 2 {
			t.Fatal(e, nodes)
		}
	}
	load()
	fields := nodes[0].Latest["ENV"].Fields
	if !fields["rain_raw"] || fields["soil_raw"] || nodes[1].Latest["ENV"].Stale {
		t.Fatal(nodes)
	}
	d.at = s.at + 1000
	d.key = "new"
	*d.tick += 2000
	put(t, a.db, d)
	load()
	if !nodes[1].Latest["ENV"].Stale {
		t.Fatal("newer fault missed")
	}
	delayed := s
	delayed.key = "late"
	delayed.at -= 16000
	*delayed.tick -= 16000
	put(t, a.db, delayed, s)
	load()
	if r := nodes[1].Latest["ENV"]; r.At != s.at || !r.Stale {
		t.Fatal(r)
	}
}
func TestExtremaTimes(t *testing.T) {
	a := service(t)
	s := fixture(t, "gateway_motion")
	s.at = 120000
	s.seen = s.at
	b := fixture(t, "gateway_motion_event")
	b.at = s.at + 1000
	b.seen = b.at
	b.data = `{"valid":true,"peak_g":6.5,"rms_g":0.2,"impact":true,"vibration_active":true,"impact_events":5,"vibration_events":2}`
	c := b
	c.at++
	c.key = "active"
	tick := *c.tick + 1
	c.tick = &tick
	c.data = `{"valid":true,"peak_g":0.001,"rms_g":0,"impact":false,"vibration_active":true,"impact_events":5,"vibration_events":2}`
	put(t, a.db, s, b, c, b)
	var rows []bucket
	body := request(t, a, fmt.Sprintf("history?node=%s&field=peak_g&from=120000&to=122000&width=2000&times=1", s.node), 200)
	if json.Unmarshal([]byte(body), &rows) != nil || len(rows) != 1 {
		t.Fatal(body)
	}
	r := rows[0]
	if *r.LowAt != c.at || *r.HighAt != b.at || *r.High != 6.5 || r.Impacts != 3 || r.Vibrations != 1 || *r.ImpactAt != b.at || *r.VibrationAt != b.at {
		t.Fatal(body)
	}
}
