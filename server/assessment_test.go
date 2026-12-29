package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slopewatch/internal/calibration"
	"strings"
	"testing"
	"time"
)

func lab(t *testing.T) *app {
	a := calibratedService(t)
	var e error
	a.inventory, e = loadSites("deploy/sites.example.json")
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func TestSiteMembership(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sites.json")
	for _, data := range []string{"null", "{}", `{"sites":null}`, `{"sites":[],"settings":{"baseline_coverage":95}}`} {
		if e := os.WriteFile(file, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := loadSites(file); e == nil {
			t.Fatal("accepted invalid configuration", data)
		}
	}
	for _, id := range []string{"second", "first"} {
		if e := os.WriteFile(file, []byte(fmt.Sprintf(`{"sites":[{"id":"a","name":"A","nodes":[{"id":"first","role":"portable"}]},{"id":"b","name":"B","nodes":[{"id":%q,"role":"stationary"}]}]}`, id)), 0600); e != nil {
			t.Fatal(e)
		}
		c, e := loadSites(file)
		if (e == nil) != (id == "second") {
			t.Fatal(c, e)
		}
		if e == nil {
			if s, n := c.find("first"); s != "a" || n.Role != "portable" {
				t.Fatal(n)
			}
		}
	}
}
func TestPublisherVectors(t *testing.T) {
	for _, name := range []string{"gateway_motion", "ios_motion"} {
		s := fixture(t, name)
		var d map[string]any
		if e := json.Unmarshal([]byte(s.data), &d); e != nil {
			t.Fatal(e)
		}
		r, p := d["roll_deg"].(float64), d["pitch_deg"].(float64)
		v := up(r, p)
		if v[0] <= 0 || v[1] <= 0 || v[2] <= 0 || v.angle(v) > 2e-6 {
			t.Fatal(name, v)
		}
		// Core Motion reports gravity pointing down. Swift negates it before atan2.
		raw := vector{.36, -.48, .8}
		if name == "ios_motion" {
			raw = vector{-.36, .48, -.8}
			for i := range raw {
				raw[i] = -raw[i]
			}
		}
		got := up(math.Atan2(raw[1], raw[2])/rad, math.Atan2(-raw[0], math.Hypot(raw[1], raw[2]))/rad)
		if got.angle(vector{.36, -.48, .8}) > 2e-6 {
			t.Fatal(got)
		}
	}
	if math.Abs(up(179, 0).angle(up(-179, 0))-2) > 1e-6 {
		t.Fatal("roll wrap")
	}
}
func TestBaselineLifecycle(t *testing.T) {
	for _, name := range []string{"gateway_motion", "ios_motion"} {
		t.Run(name, func(t *testing.T) {
			a := lab(t)
			s := fixture(t, name)
			end := now() - 2000
			batch := []sample{}
			for i := 0; i < 120; i++ {
				tick := int64(200000 + i*1000)
				s.tick = &tick
				s.key = fmt.Sprint(i)
				s.at = end - 119000 + int64(i*1000)
				s.seen = s.at
				batch = append(batch, s)
			}
			put(t, a.db, batch...)
			put(t, a.db, s)
			cmd := func(action string, t int64) (any, error) {
				return a.baselineCommand([]string{"baseline", action, s.node}, t)
			}
			ref, e := cmd("set", end)
			if e != nil {
				t.Fatal(e)
			}
			if b := ref.(*reference); b.Samples != 120 || b.Coverage != 1 || b.Spread > 2e-6 {
				t.Fatal(b)
			}
			a.db.close()
			db, e := openStore(a.db.path, 30)
			if e != nil {
				t.Fatal(e)
			}
			defer db.close()
			a.db = db
			if got, e := cmd("show", end); e != nil || got.(*reference).Revision != 1 {
				t.Fatal(got, e)
			}
			history, e := a.inclinationHistory(context.Background(), s.node, end-120000, end+1, 1000)
			if e != nil || len(history) != 1 || history[0].Low == nil || *history[0].Low > 2e-6 || history[0].Version != 1 {
				t.Fatal(history, e)
			}
			// Evaluate two seconds after capture. Slow SQLite instrumentation can
			// otherwise age the fixture out while writing and reopening the DB.
			report, e := a.siteSnapshot(context.Background(), end+2000)
			if e != nil || !strings.Contains(encode(report.Assessments[s.node]), `"inclination_deg"`) {
				t.Fatal("missing fresh inclination after restart", e)
			}
			if body := request(t, a, "sites", 200); !strings.Contains(body, `"baseline_state":"available"`) {
				t.Fatal(body)
			}
			s.at += 1000
			s.seen = s.at
			s.key = "disturbance"
			*s.tick += 1000
			s.data = strings.Replace(s.data, `"impact":false`, `"impact":true`, 1)
			put(t, db, s)
			if _, e = cmd("set", s.at); e == nil {
				t.Fatal("accepted impact")
			}
			if got, e := cmd("show", s.at); e != nil || got.(*reference).Revision != 1 {
				t.Fatal(got, e)
			}
			if name == "ios_motion" {
				s.mode = "portable"
				s.at += 1000
				s.seen = s.at
				s.key = "portable"
				*s.tick += 1000
				put(t, db, s)
				if !strings.Contains(request(t, a, "sites", 200), `"state":"portable"`) {
					t.Fatal("portable eligible")
				}
			} else if _, e = cmd("reset", s.at); e != nil {
				t.Fatal(e)
			} else if _, e = cmd("set", s.at); e == nil || !strings.Contains(e.Error(), "full acquisition") {
				t.Fatal(e)
			}
			if got, e := cmd("show", s.at); e != nil || got.(*reference) != nil {
				t.Fatal(got, e)
			}
			if body := request(t, a, fmt.Sprintf("history?node=%s&field=inclination_deg&from=%d&to=%d", s.node, end-2000, end+2000), 200); !strings.Contains(body, "profile_version") {
				t.Fatal(body)
			}
		})
	}
}
func TestDeploymentChange(t *testing.T) {
	a := lab(t)
	if e := a.reconcile(123); e != nil {
		t.Fatal(e)
	}
	node := a.inventory.Sites[0].Nodes[0].ID
	if _, e := a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", node, "lab-01", "board-1", 125, "{}"); e != nil {
		t.Fatal(e)
	}
	a.inventory.Sites[0].Nodes[0].Installation = "board-2"
	if e := a.reconcile(456); e != nil {
		t.Fatal(e)
	}
	if e := a.reconcile(789); e != nil {
		t.Fatal(e)
	}
	var stop int64
	if e := a.db.reader.QueryRow("SELECT stop FROM baselines WHERE node=?", node).Scan(&stop); e != nil || stop != 456 || a.inventory.Sites[0].Nodes[0].since != 456 {
		t.Fatal(e, stop)
	}
}
func BenchmarkAssessmentDay(b *testing.B) {
	a := &app{}
	var e error
	a.scoring, e = loadSAI("")
	if e != nil {
		b.Fatal(e)
	}
	a.db, e = openStore(filepath.Join(b.TempDir(), "bench.db"), 30)
	if e != nil {
		b.Fatal(e)
	}
	defer a.db.close()
	a.profiles, e = calibration.Load("deploy/calibration.example.json")
	if e != nil {
		b.Fatal(e)
	}
	a.inventory, e = loadSites("deploy/sites.example.json")
	if e != nil {
		b.Fatal(e)
	}
	n := a.inventory.Sites[0].Nodes[0]
	end := now()
	_, e = a.db.writer.Exec(`INSERT INTO nodes(node,source,site) VALUES(?,'gateway','')`, n.ID)
	if e != nil {
		b.Fatal(e)
	}
	for _, q := range []struct {
		kind        string
		step, count int
		data        string
	}{
		{"ENV", 5000, 17280, `{"rain_raw":2600,"soil_raw":2265}`},
		{"MOT", 1000, 600, `{"peak_g":0.02,"rms_g":0.009,"valid":true,"roll_deg":1.2,"pitch_deg":-1.5}`},
	} {
		_, e = a.db.writer.Exec(`WITH RECURSIVE series(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM series WHERE i<?)
 INSERT INTO readings(node,kind,session,gateway,stamp,basis,at,seen,suspect,data)
 SELECT ?,?,'s','g','','received_at',?-i*?,?-i*?,0,? FROM series ORDER BY i DESC`, q.count, n.ID, q.kind, end, q.step, end, q.step, q.data)
		if e != nil {
			b.Fatal(e)
		}
	}
	if _, e = a.baselineCommand([]string{"baseline", "set", n.ID}, end); e != nil {
		b.Fatal(e)
	}
	run := func() {
		if _, e = a.siteSnapshot(context.Background(), end); e != nil {
			b.Fatal(e)
		}
	}
	start := time.Now()
	run()
	cold := time.Since(start)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run()
	}
	b.ReportMetric(float64(cold.Microseconds())/1000, "cold-ms")
}
func TestMotionFeatures(t *testing.T) {
	s := lab(t).inventory.Settings
	pts := make([]motionPoint, 121)
	for i := range pts {
		x, y := float64(i)/60, 0.
		at := int64(1000000 + i*1000)
		pts[i] = motionPoint{valid: true, at: at, seen: at, roll: &x, pitch: &y, session: "a"}
	}
	b := &reference{Start: pts[0].at, Limits: s}
	if _, e := acquire(pts, pts[120].at, s); e == nil {
		t.Fatal("unstable acquisition")
	}
	w := motionWindow(pts, b, s, 60)
	if math.Abs(w["trend_deg_min"].(float64)-1) > 1e-6 || math.Abs(w["change_deg"].(float64)-1) > 1e-6 {
		t.Fatal(w)
	}
	pts[61].starts = 1
	pts[61].peak = 1
	pts[61].impacts = 2
	for i := 61; i < 66; i++ {
		pts[i].active = true
	}
	w = motionWindow(pts, b, s, 60)
	if w["active_s"] != 4. || w["vibration_starts"] != int64(1) || w["impacts"] != int64(2) || pts[61].quality(s) != "dynamic" {
		t.Fatal(w)
	}
	o := object{}
	persistence(pts, b, s, o)
	if o["recovery"] != "outside_band" || o["persistence_s"] != 54. {
		t.Fatal(o)
	}
	*pts[120].roll = 0
	persistence(pts, b, s, o)
	if o["recovery"] != "returned" {
		t.Fatal(o)
	}
	for i := range pts {
		*pts[i].roll = 0
	}
	burst := append([]motionPoint(nil), pts...)
	for i := range burst {
		burst[i].at = pts[120].at - int64(120-i)*10
		burst[i].seen = burst[i].at
		burst[i].starts = 0
		burst[i].impacts = 0
		burst[i].peak = 0
		burst[i].active = false
	}
	if _, err := acquire(burst, pts[120].at, s); err == nil {
		t.Fatal("clustered timestamps filled elapsed window")
	}
	for _, change := range []func(*motionPoint){func(p *motionPoint) { p.session = "other" }, func(p *motionPoint) { p.seen += 10000 }, func(p *motionPoint) { p.mode = "portable" }, func(p *motionPoint) { p.pitch = nil }} {
		q := append([]motionPoint(nil), pts...)
		q[61].starts = 0
		q[61].peak = 0
		q[61].impacts = 0
		for i := range q {
			q[i].active = false
		}
		change(&q[80])
		if _, e := acquire(q, q[120].at, s); e == nil {
			t.Fatal("invalid baseline")
		}
	}
	sparse := append(pts[:1:1], pts[110:]...)
	if w := motionWindow(sparse, b, s, 60); w["motion"].(coverage).State != "insufficient_coverage" || w["trend_deg_min"] != nil {
		t.Fatal(w)
	}
}
func TestHistoricalReferenceBoundary(t *testing.T) {
	a := lab(t)
	n := a.inventory.Sites[0].Nodes[0]
	end := now()
	s := fixture(t, "gateway_motion")
	for _, i := range []int64{0, 1, 5, 6} {
		tick := 100000 + i*1000
		s.tick = &tick
		s.at = end - 6000 + i*1000
		s.seen = s.at
		s.key = fmt.Sprint(i)
		put(t, a.db, s)
	}
	for i, angle := range []float64{1.5, 11.5} {
		start := end - 6000 + int64(i)*6000
		b := reference{Start: start, Roll: angle, Pitch: -3.2, Limits: a.inventory.Settings}
		data, e := json.Marshal(b)
		if e != nil {
			t.Fatal(e)
		}
		_, e = a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,stop,reference) VALUES(?,?,?,?,?,?)", n.ID, "lab-01", n.Installation, start, start+6000, string(data))
		if e != nil {
			t.Fatal(e)
		}
	}
	buckets, e := a.inclinationHistory(context.Background(), n.ID, end-6000, end+1, end+1)
	if e != nil || len(buckets) != 2 || buckets[0].Version == buckets[1].Version || buckets[0].Missing != 1 || *buckets[0].High > 2e-6 || *buckets[1].Low < 9.9 {
		t.Fatal(buckets, e)
	}
}
func TestEnvironmentalFeatures(t *testing.T) {
	a := lab(t)
	base := saiTime - 3600000
	var batch []sample
	var late sample
	for i := 0; i <= 720; i++ {
		adc := 2600
		if i == 500 {
			adc = -1
		}
		p := observation(t, base, i, adc)
		p.data = strings.Replace(p.data, "2265", fmt.Sprint(3000-i), 1)
		if i == 700 {
			late = p
			continue
		}
		batch = append(batch, p)
	}
	put(t, a.db, batch...)
	read := func() []envPoint {
		tx, e := a.db.reader.Begin()
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		pts, e := a.series(context.Background(), tx, late.node, base+3600000, 0, base+3600000)
		if e != nil {
			t.Fatal(e)
		}
		return pts
	}
	pts := read()
	if w := envWindow(pts, 3600, 5000, .8, false); w["wet_s"] != 3575. {
		t.Fatal(w)
	}
	late.seen = base + 3600000
	put(t, a.db, late, late)
	pts = read()
	if w := envWindow(pts, 3600, 5000, .8, false); w["wet_s"] != 3585. {
		t.Fatal(w)
	}
	if w := envWindow(pts, 600, 5000, .8, true); w["change_pp"].(float64) <= 0 {
		t.Fatal(w)
	}
	if w := envWindow(pts, 21600, 5000, .8, true); w["change_pp"] != nil || w["quality"].(coverage).State != "insufficient_history" {
		t.Fatal(w)
	}
	// Inserting the hour of synthetic history under -race can take
	// longer than the sensor's freshness limit. Use the observation clock.
	report, err := a.siteSnapshot(t.Context(), base+3600000)
	if err != nil {
		t.Fatal(err)
	}
	if body := encode(report); !strings.Contains(body, `"continuous_s":1095`) || !strings.Contains(body, `"provisional":true`) {
		t.Fatal(body)
	}
	// The late reading contributes to history, but cannot complete the
	// live soil trend. The rain channel is still independently ready.
	if m := report.Assessments[late.node]["preflight"].(memberCheck); !m.Discovered || m.Readiness != "partial" || m.Inputs["S"] != "trend_unavailable" || m.Inputs["R"] != "good" || m.Baseline != "not_applicable" {
		t.Fatal(m)
	}
	pts[720].soil = &calibration.Profile{Effective: time.UnixMilli(base + 3500000)}
	if w := envWindow(pts, 600, 5000, .8, true); w["change_pp"] != nil || w["quality"].(coverage).State != "profile_changed" {
		t.Fatal(w)
	}
}
