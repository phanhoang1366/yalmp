package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type warningRig struct {
	t        *testing.T
	a        *app
	template sample
	end      int64
}

func (w *warningService) evaluate(ctx context.Context, a *app, t time.Time) error {
	return w.evaluateWithClock(ctx, a, func() time.Time { return t })
}

func buildRig(t *testing.T, name string, end int64) *warningRig {
	t.Helper()
	a := lab(t)
	x := fixture(t, name)
	a.inventory.Sites[0].Nodes = []member{{ID: x.node, Role: "stationary", Installation: "board-1"}}
	if x.kind == "MOT" {
		a.profiles = nil
		b := reference{Start: end - 3600000, Limits: a.inventory.Settings}
		if _, err := a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", x.node, "lab-01", "board-1", b.Start, encode(b)); err != nil {
			t.Fatal(err)
		}
	} else {
		a.profiles[x.node] = a.profiles["duo-s-01"]
		for _, list := range a.profiles[x.node] {
			list[0].Node = x.node
		}
	}
	if e := a.initWarnings(context.Background(), warningLab(t)); e != nil {
		t.Fatal(e)
	}
	return &warningRig{t, a, x, end}
}

func (r *warningRig) sample(i int, tilt float64) sample {
	m := r.template
	tick := int64(2000000 + i*1000)
	m.at = r.end + int64(i)*1000
	m.seen = m.at
	m.key, m.tick = fmt.Sprintf("x%d", i), &tick
	m.seq = fmt.Sprint(i + 2000)
	m.stamp = time.UnixMilli(m.at).UTC().Format(time.RFC3339Nano)
	if m.kind == "MOT" {
		var data object
		if err := json.Unmarshal([]byte(m.data), &data); err != nil {
			r.t.Fatal(err)
		}
		data["roll_deg"], data["pitch_deg"] = tilt, 0
		m.data = encode(data)
	}
	return m
}
func (r *warningRig) at(ms int64) *warningView {
	r.t.Helper()
	w := r.a.warnings
	if err := w.evaluate(context.Background(), r.a, time.UnixMilli(r.end+ms)); err != nil {
		r.t.Fatal(err)
	}
	return w.published.Load().sites["lab-01"]
}
func (r *warningRig) series(start, end int, tilt float64) {
	var rows []sample
	for i := start; i <= end; i++ {
		rows = append(rows, r.sample(i, tilt))
	}
	put(r.t, r.a.db, rows...)
}
func (r *warningRig) tick(i int, tilt float64) *warningView {
	put(r.t, r.a.db, r.sample(i, tilt))
	return r.at(int64(i) * 1000)
}
func (r *warningRig) reopen(p warningProfile) {
	r.t.Helper()
	a := r.a
	a.db.close()
	db, e := openStore(a.db.path, 30)
	if e != nil {
		r.t.Fatal(e)
	}
	r.t.Cleanup(db.close)
	a.db = db
	a.envCache = nil
	if e = a.initWarnings(context.Background(), p); e != nil {
		r.t.Fatal(e)
	}
}
func (r *warningRig) count() int {
	var v int
	if err := r.a.db.reader.QueryRow("SELECT count(*) FROM warning_events WHERE kind='transition'").Scan(&v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

func TestShadowRestart(t *testing.T) {
	for _, c := range []struct {
		want string
		tilt float64
		hold int
	}{{"WATCH", 1.4, 30}, {"WARNING", 3.25, 10}, {"CRITICAL", 5.1, 10}} {
		t.Run(c.want, func(t *testing.T) {
			r := buildRig(t, "ios_motion", saiTime)
			r.series(-63, 0, c.tilt)
			p := r.a.warnings.profile
			r.at(0)
			for i := 1; i < c.hold; i++ {
				r.tick(i, c.tilt)
			}
			r.reopen(p)
			v := r.at(int64(c.hold-1) * 1000)
			if v.State != "UNASSESSED" || len(v.Candidates) == 0 || v.Candidates[0].Elapsed != 0 {
				t.Fatal(v.warningDecision)
			}
			for i := c.hold; i < 2*c.hold; i++ {
				v = r.tick(i, c.tilt)
			}
			if v.State != c.want || v.Transition == 0 || r.count() != 1 || !v.Supported {
				t.Fatal(v.warningDecision)
			}
			id := v.Transition
			r.reopen(p)
			v = r.at(int64(2*c.hold-1) * 1000)
			if v.State != c.want || v.Transition != id || r.count() != 1 {
				t.Fatal(v.warningDecision)
			}
			v = r.at(140000)
			if v.State != c.want || v.Supported || v.Quality != "unavailable" || len(v.Candidates) > 0 {
				t.Fatal(v.warningDecision)
			}
			// Fresh observations can start only one recovery window.
			r.series(150, 220, 0)
			r.at(220000)
			v = r.tick(221, 0)
			if len(v.Candidates) != 1 || v.Candidates[0].Elapsed != 1000 {
				t.Fatal(v.warningDecision, v.Blocks)
			}
			r.reopen(p)
			v = r.at(221000)
			if v.Candidates[0].Elapsed != 0 || v.State != c.want {
				t.Fatal(v.warningDecision)
			}
			p.Version++
			p.Watch.Score = 24
			r.reopen(p)
			v = r.at(221000)
			if !v.ChangedPolicy || v.State != c.want || v.Candidates[0].Elapsed != 0 || r.count() != 1 {
				t.Fatal(v.warningDecision)
			}
			history := request(t, r.a, "warnings/history?site=lab-01", 200)
			if !strings.Contains(history, `"score":25`) || !strings.Contains(history, `"candidate"`) || !strings.Contains(history, `"eligible_ms"`) {
				t.Fatal("lost historical explanation")
			}
			// A newly zeroed reference cannot prove that the original mount returned.
			if _, e := r.a.db.writer.Exec("UPDATE baselines SET stop=?", r.end+222000); e != nil {
				t.Fatal(e)
			}
			laboratoryBaseline(t, r.a, "lab-01", r.end+222000)
			r.series(222, 290, 0)
			v = r.at(290000)
			if len(v.Candidates) != 0 || !slices.Contains(v.Blocked, "baseline_changed:iphone6s-01/T") {
				t.Fatal(v.warningDecision)
			}
			if _, err := r.a.maintain(context.Background(), "start", r.template.node, maintenanceInput{Duration: "indefinite"}, "", r.end+290001); err != nil {
				t.Fatal(err)
			}
			v = r.at(291000)
			if v.Quality != "paused" || v.State != c.want || v.Supported || r.count() != 1 {
				t.Fatal(v.warningDecision)
			}
		})
	}
}

func TestShadowAtomicFailureAndReadOnlyAPI(t *testing.T) {
	r := buildRig(t, "gateway_motion", now()-20000)
	r.series(-65, 0, 5.2)
	r.at(0)
	for i := 1; i < 10; i++ {
		r.tick(i, 5.2)
	}
	if _, err := r.a.db.writer.Exec(`CREATE TRIGGER reject_checkpoint BEFORE UPDATE ON warning_states
 BEGIN SELECT RAISE(ABORT,'simulated failure'); END`); err != nil {
		t.Fatal(err)
	}
	put(t, r.a.db, r.sample(10, 5.2))
	err := r.a.warnings.evaluate(context.Background(), r.a, time.UnixMilli(r.end+10000))
	if err == nil || r.count() != 0 {
		t.Fatal("partial commit", err)
	}
	failed := request(t, r.a, "warnings", 200)
	if !strings.Contains(failed, `"error":"persistence_failed"`) || !strings.Contains(failed, `"state":"UNASSESSED"`) {
		t.Fatal("uncommitted state published")
	}
	if _, err = r.a.db.writer.Exec("DROP TRIGGER reject_checkpoint"); err != nil {
		t.Fatal(err)
	}
	// No credit for the evidence spanning the failed decision.
	v := r.at(10000)
	if v.Candidates[0].Elapsed != 0 {
		t.Fatal(v.warningDecision)
	}
	for i := 11; i <= 20; i++ {
		v = r.tick(i, 5.2)
	}
	if v.State != "CRITICAL" || r.count() != 1 {
		t.Fatal(v.warningDecision)
	}
	// API reads never call the FSM.
	for i := 0; i < 3; i++ {
		body := request(t, r.a, "warnings", 200)
		var out struct {
			Mode  string
			Sites map[string]warningView
		}
		if e := json.Unmarshal([]byte(body), &out); e != nil || out.Mode != "shadow" || out.Sites["lab-01"].State != "CRITICAL" || out.Sites["lab-01"].Transition != v.Transition {
			t.Fatal(e, "missing shadow state")
		}
		request(t, r.a, "warnings/history?site=lab-01", 200)
		request(t, r.a, "sites", 200)
	}
	if r.count() != 1 || len(r.a.queue) != 0 {
		t.Fatal("read side effect")
	}
	var page struct {
		Events []struct{ ID int64 }
		Next   int64 `json:"next_before"`
	}
	if e := json.Unmarshal([]byte(request(t, r.a, "warnings/history?site=lab-01&kind=all&limit=1", 200)), &page); e != nil || len(page.Events) != 1 || page.Next != v.Transition {
		t.Fatal(e, page)
	}
	if e := json.Unmarshal([]byte(request(t, r.a, fmt.Sprintf("warnings/history?site=lab-01&kind=all&before=%d", page.Next), 200)), &page); e != nil || len(page.Events) == 0 || page.Events[0].ID >= v.Transition {
		t.Fatal(e, page)
	}
	for _, q := range []string{"", "?site=bad/name", "?site=a&limit=101", "?site=a&before=-1", "?site=a&kind=bad"} {
		request(t, r.a, "warnings/history"+q, 400)
	}
	if e := r.a.db.prune(r.end + 60*day); e != nil || r.count() != 1 {
		t.Fatal(e, "transition pruned")
	}
}

func TestShadowBacklogAndLatency(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	var backlog []sample
	for i := -1203; i <= -4; i++ {
		x := r.sample(i, 7)
		x.seen = r.end
		backlog = append(backlog, x)
	}
	if c := put(t, r.a.db, backlog...); c.stored != 1200 {
		t.Fatal(c)
	}
	v := r.at(0)
	if v.State != "UNASSESSED" || v.Latest != 0 || len(v.Candidates) != 0 {
		t.Fatal(v.warningDecision)
	}
	// One fresh sample after delayed severe readings cannot inherit a
	// median or a regression from that backlog.
	v = r.tick(0, 0)
	if len(v.Motion) != 0 || v.Result.Features["D"].Available {
		t.Fatal("contaminated movement", v.Motion)
	}
	for i := 1; i <= 7; i++ {
		v = r.tick(i, 0)
	}
	if len(v.Motion) != 1 || v.Motion[0].Tilt != 0 || v.Motion[0].Rate != nil {
		t.Fatal(v.Motion)
	}
	if c := put(t, r.a.db, r.sample(7, 0)); c.duplicates != 1 {
		t.Fatal(c)
	}
	late := r.sample(-2, 8)
	late.seen = r.end + 7000
	put(t, r.a.db, late)
	v = r.at(7000)
	if len(v.Candidates) != 0 || v.Motion[0].Tilt != 0 {
		t.Fatal(v.warningDecision)
	}
	// Three accepted source seconds can share one receipt, within the
	// v1 tolerance. Only a single anchor is established.
	b := buildRig(t, "gateway_motion", saiTime)
	b.series(-60, -3, 6)
	for i := -2; i <= 0; i++ {
		x := b.sample(i, 6)
		x.seen = b.end
		put(t, b.a.db, x)
	}
	v = b.at(0)
	if len(v.Candidates) == 0 || v.Candidates[0].Elapsed != 0 {
		t.Fatal(v.warningDecision)
	}
	for ms := int64(0); ms <= 900; ms += 100 {
		v = b.at(ms)
	}
	if v.Candidates[0].Elapsed != 0 {
		t.Fatal("repeated evaluation earned time")
	}
	// The five-second T window loses receipt coverage as the burst
	// moves through it. Credit begins after continuous delivery resumes.
	for i := 1; i <= 13; i++ {
		x := b.sample(i, 6)
		x.seen += 300
		put(t, b.a.db, x)
		v = b.at(int64(i)*1000 + 300)
		if i < 13 && v.State != "UNASSESSED" {
			t.Fatal("credited a burst", v.warningDecision)
		}
	}
	if v.State != "CRITICAL" || v.Confirmed == nil || v.Confirmed.Elapsed != 10000 {
		t.Fatal("ordinary latency", v.warningDecision)
	}
}

func TestShadowMovementWindows(t *testing.T) {
	for _, step := range []bool{true, false} {
		r := buildRig(t, "ios_motion", saiTime)
		tilt := func(i int) float64 {
			if step {
				if i < -10 {
					return 0
				}
				return 3.5
			}
			return 3.5 + float64(i)*.04
		}
		for i := -65; i < 0; i++ {
			put(t, r.a.db, r.sample(i, tilt(i)))
		}
		var v *warningView
		for i := 0; i <= 10; i++ {
			v = r.tick(i, tilt(i))
		}
		if v.Motion[0].Rate == nil || *v.Motion[0].Rate < 2 {
			t.Fatal(v.Motion)
		}
		if step && v.State != "WARNING" || !step && (v.State != "CRITICAL" || v.Trigger != "progressive_critical") {
			t.Fatal(v.warningDecision)
		}
	}
	r := buildRig(t, "android_motion", saiTime)
	r.series(-60, 0, 6)
	if v := r.at(0); len(v.Candidates) != 0 || v.Latest != 0 {
		t.Fatal("portable sensor included")
	}
	r.template.mode = "stationary"
	// The portable interval closed the previous installation reference.
	ref := reference{Start: r.end + 1000, Limits: r.a.inventory.Settings}
	if _, e := r.a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", r.template.node, "lab-01", "board-1", ref.Start, encode(ref)); e != nil {
		t.Fatal(e)
	}
	r.series(1, 65, 6)
	v := r.at(65000)
	if len(v.Motion) != 1 || len(v.Candidates) == 0 {
		t.Fatal(v.warningDecision)
	}
	x := r.sample(66, 6)
	x.data = strings.Replace(x.data, `"impact":false`, `"impact":true`, 1)
	put(t, r.a.db, x)
	v = r.at(66000)
	if len(v.Motion) > 0 || len(v.Candidates) != 0 {
		t.Fatal("impact contributed", v.warningDecision)
	}
	for i := 67; i < 130; i++ {
		x = r.sample(i, 6)
		x.data = strings.Replace(x.data, `"vibration_active":false`, `"vibration_active":true`, 1)
		put(t, r.a.db, x)
	}
	v = r.at(129000)
	if len(v.Motion) != 0 || !v.Result.Features["V"].Available || len(v.Candidates) > 0 {
		t.Fatal(v.warningDecision)
	}
}

func TestShadowESP32Environment(t *testing.T) {
	r := buildRig(t, "esp32_environment_analog", saiTime)
	for i := -70; i <= 6; i++ {
		x := r.sample(5*i, 0)
		x.data = fmt.Sprintf(`{"rain_raw":2200,"soil_raw":%d}`, 1350-9*i)
		put(t, r.a.db, x)
	}
	var v *warningView
	for i := 0; i <= 30; i++ {
		v = r.at(int64(i) * 1000)
	}
	if v.State != "WATCH" || v.Confirmed == nil || v.Confirmed.Elapsed != 30000 || v.Result.Observed < 25 || v.Result.Weight > .301 {
		t.Fatal(v.warningDecision, v.Result.Observed)
	}
}

func TestShadowTimestampGuards(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	x := r.sample(0, 6)
	x.suspect = true
	put(t, r.a.db, x)
	for i := 1; i <= 8; i++ {
		x = r.sample(i, 6)
		x.seen = r.end
		put(t, r.a.db, x)
	}
	if v := r.at(0); v.Latest != 0 || len(v.Candidates) > 0 {
		t.Fatal(v.warningDecision)
	}
	p := r.a.warnings.profile
	s := r.a.scoring
	for _, c := range []evidenceClock{{At: 0, Seen: saiTime, Step: 1000, Session: "s"}, {At: saiTime, Step: 1000, Session: "s"}, {At: saiTime, Seen: saiTime - 6000, Step: 1000, Session: "s"}} {
		if _, ok := p.clock(s, saiTime, "T", saiFeature{clock: c}, 0); ok {
			t.Fatal("unreliable clock")
		}
	}
}

// Drive the production loop with explicit instants and a closed tick
// stream. The selector has to ignore all preloaded future rows.
func TestShadowScheduledCases(t *testing.T) {
	for _, v := range []struct {
		name, state string
		angle       float64
		seconds     int
	}{
		{"normal", "NORMAL", 0, 30}, {"partial", "WATCH", 1.5, 30},
		{"warning", "WARNING", 3.2, 10}, {"critical", "CRITICAL", 5.2, 10},
		{"unavailable", "CRITICAL", 5.2, 10},
	} {
		t.Run(v.name, func(t *testing.T) {
			r := buildRig(t, "ios_motion", saiTime)
			r.series(-65, v.seconds, v.angle)
			w := r.a.warnings
			ticks := make(chan time.Time, v.seconds)
			for i := 0; i < v.seconds; i++ {
				ticks <- time.Time{}
			}
			close(ticks)
			i := -1
			w.loop(context.Background(), r.a, func() time.Time { i++; return time.UnixMilli(saiTime + int64(i)*1000) }, ticks)
			got := w.published.Load().sites["lab-01"]
			if v.name == "unavailable" {
				got = r.at(60000)
			}
			if got.State != v.state || i != v.seconds || got.Supported == (v.name == "unavailable") || r.count() != 1 || got.Mode != "shadow" {
				t.Fatal(got.warningDecision)
			}
			if got.Result.SAI != nil {
				t.Fatal("completed a partial score")
			}
			excerpt := object{"site": got.Site, "mode": got.Mode, "state": got.State, "supported": got.Supported, "quality": got.Quality, "last_rule": got.Trigger,
				"assessment": object{"status": got.Result.Status, "sai": got.Result.SAI, "observed_contribution": got.Result.Observed, "available_weight": got.Result.Weight,
					"lower_bound": got.Result.Lower, "upper_bound": got.Result.Upper}}
			t.Log(encode(excerpt))
		})
	}
}
