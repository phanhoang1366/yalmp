package main

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
)

func warningLab(t *testing.T) warningProfile {
	t.Helper()
	p, e := loadWarning("", scoringProfile(t))
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestWarningProfile(t *testing.T) {
	s := scoringProfile(t)
	for i, edit := range []func(*warningProfile){
		func(p *warningProfile) { p.Mode = "live" },
		func(p *warningProfile) { p.ScoringVersion++ },
		func(p *warningProfile) { p.Watch.Score = p.Warning.Score },
		func(p *warningProfile) { p.Watch.Release = 25 },
		func(p *warningProfile) { p.Critical.ReleaseTilt = 3 },
		func(p *warningProfile) { p.Critical.Score = 101 },
		func(p *warningProfile) { p.Warning.TiltHold = -1 },
		func(p *warningProfile) { p.Credible = math.NaN() },
		func(p *warningProfile) { p.CriticalRate = math.Inf(1) },
		func(p *warningProfile) { p.ProgressiveHold = 0 },
		func(p *warningProfile) { p.Recent = 12 },
		func(p *warningProfile) { p.Interval = p.Stall },
		func(p *warningProfile) { p.MotionAge = 6000 },
		func(p *warningProfile) { p.ClearFraction = 1.5 },
	} {
		p := warningLab(t)
		edit(&p)
		if p.validate(s) == nil {
			t.Fatalf("accepted invalid policy %d", i)
		}
	}
	path := t.TempDir() + "/warning.json"
	for _, data := range []string{strings.Replace(string(laboratoryWarning), "shadow", "live", 1), strings.Replace(string(laboratoryWarning), "0.25", "null", 1), string(laboratoryWarning) + "{}"} {
		if e := os.WriteFile(path, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := loadWarning(path, s); e == nil {
			t.Fatal("accepted malformed warning profile")
		}
	}
}

func assumedState(level int) warningDecision {
	return warningDecision{confirmedWarning: confirmedWarning{State: levels[level], Policy: "a", EntryPolicy: "a"}}
}

// Fixtures below isolate policy from normalization. Acquisition tests
// exercise the same policy with actual SQLite rows and SAI snapshots.
func motionFrame(t int64, score, tilt, rate, recent float64) warningFrame {
	c := evidenceClock{At: t, Seen: t, Session: "boot", Revision: 1, Step: 1000, Gap: 2000}
	f := warningFrame{Result: saiResult{At: t, Observed: score, Weight: .7, Upper: score + 30, Status: "partial", Quality: "available",
		Features: map[string]saiFeature{"T": {Node: "a"}}}, Motion: []motionEvidence{{"a", tilt, &rate, &recent, 1}},
		Clocks: map[string]evidenceClock{"a/T": c, "a/D": c, "a/V": c}, quality: "degraded", scoreReady: score > 0,
		Latest: t, ClearCeiling: score, ClearFraction: 1, scoreKeys: []string{"a/T"}, clearKeys: []string{"a/T", "a/D", "a/V"}}
	return f
}
func drive(p warningProfile, d warningDecision, seconds int, frame func(int64) warningFrame) warningDecision {
	t := d.At
	if t == 0 {
		t = saiTime - 1000
	}
	for i := 0; i < seconds; i++ {
		t += 1000
		d = p.decide(d, frame(t), "a", "")
	}
	return d
}
func quietFrame(t int64) warningFrame     { return motionFrame(t, 0, 0, 0, 0) }
func displacedFrame(t int64) warningFrame { return motionFrame(t, 35, 5, 0, 0) }
func hasReset(d warningDecision, why string) bool {
	return slices.ContainsFunc(d.Resets, func(r invalidation) bool { return r.Reason == why })
}

func TestWarningInitializationAndBoundaries(t *testing.T) {
	p := warningLab(t)
	b := warningFrame{Result: saiResult{At: saiTime}, quality: "unavailable", Blocks: []string{"insufficient_evidence"}}
	d := p.decide(warningDecision{}, b, "a", "")
	if d.State != "UNASSESSED" || d.Supported || len(d.Candidates) != 0 {
		t.Fatal(d)
	}
	d = drive(p, d, 30, quietFrame)
	if d.State != "UNASSESSED" || d.Candidates[0].Elapsed != 29000 {
		t.Fatal(d)
	}
	d = drive(p, d, 1, quietFrame)
	if d.State != "NORMAL" || !d.Supported {
		t.Fatal(d)
	}
	for _, v := range []struct {
		score, tilt, rate float64
		hold              int
		target            string
	}{
		{25, .1, 0, 30, "WATCH"}, {50, 1.2, 0, 15, "WARNING"}, {75, 2.2, 1.2, 10, "CRITICAL"},
	} {
		t.Run(v.target, func(t *testing.T) {
			f := func(at int64) warningFrame { return motionFrame(at, v.score, v.tilt, v.rate, v.rate) }
			x := drive(p, d, v.hold, f)
			if x.State != "NORMAL" {
				t.Fatal("early escalation", x)
			}
			x = drive(p, x, 1, f)
			if x.State != v.target || x.Confirmed == nil || x.Trigger != "score_"+strings.ToLower(v.target) {
				t.Fatal(x)
			}
			x = drive(p, d, v.hold+1, func(at int64) warningFrame { b := f(at); b.Result.Observed = math.Nextafter(v.score, 0); return b })
			if x.State != "NORMAL" {
				t.Fatal("below threshold", x)
			}
		})
	}
	partial := func(t int64) warningFrame { return motionFrame(t, 33, .8, .1, .1) }
	d = drive(p, d, 100, partial)
	if d.State != "WATCH" || d.Trigger != "score_watch" {
		t.Fatal("upper bound used", d)
	}
}

func TestWarningEnvironmentalAndVibration(t *testing.T) {
	p, s := warningLab(t), scoringProfile(t)
	check := func(values map[string]float64, expected string) {
		t.Helper()
		var d warningDecision
		d = drive(p, d, 62, func(at int64) warningFrame {
			n := normalizedNode(s, "env", values)
			n.expectsSoil, n.expectsRain = true, true
			for key := range values {
				f := n.Features[key]
				tick := at - at%5000
				f.clock = evidenceClock{At: tick, Seen: tick, Session: "boot", Step: 5000}
				n.Features[key] = f
			}
			return p.evidence(s, fuseSAI(s, at, "site", []saiNode{n}, "available"))
		})
		if d.State != expected {
			t.Fatal(values, d)
		}
	}
	check(map[string]float64{"S": 100, "R": 100}, "WATCH")
	check(map[string]float64{"S": 70, "R": 100}, "UNASSESSED")
	check(map[string]float64{"S": 0, "R": 0}, "NORMAL")
	check(map[string]float64{"V": 100}, "UNASSESSED")
}

func TestWarningOverrides(t *testing.T) {
	p := warningLab(t)
	for _, v := range []struct {
		name               string
		tilt, rate, recent float64
		hold               int
		want               string
	}{
		{"watch", 1, 0, 0, 30, "WATCH"},
		{"stationary", 3, 0, 0, 10, "WARNING"},
		{"critical", 5, 0, 0, 10, "CRITICAL"},
		{"increasing", 3, 2, 1.5, 10, "CRITICAL"},
		{"plateau", 3, 2.5, 0, 12, "WARNING"},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := func(at int64) warningFrame { return motionFrame(at, 10, v.tilt, v.rate, v.recent) }
			d := drive(p, assumedState(normal), v.hold+1, f)
			if d.State != v.want || !d.Supported || d.Origins["a/T"] != 1 {
				t.Fatal(d)
			}
		})
	}
	b := motionFrame(saiTime, 76, 3, 2.5, 0)
	points := 23.
	b.Result.Features["D"] = saiFeature{Contribution: &points}
	if _, why := p.scoreCondition(b, critical, 75); why != "progress_unconfirmed" {
		t.Fatal(why)
	}
	// Strong T and strong D on different mounts may never form a pair.
	f := func(at int64) warningFrame {
		x := motionFrame(at, 35, 3.5, 0, 0)
		v := 3.
		x.Motion = append(x.Motion, motionEvidence{"b", .5, &v, &v, 1})
		x.Clocks["b/T"] = x.Clocks["a/T"]
		x.Clocks["b/D"] = x.Clocks["a/D"]
		return x
	}
	d := drive(p, assumedState(normal), 21, f)
	if d.State != "WARNING" {
		t.Fatal(d)
	}
	d = drive(p, assumedState(watch), 11, displacedFrame)
	if d.State != "CRITICAL" {
		t.Fatal(d)
	}
	// A lower confirmation cannot erase a nearly complete higher timer.
	p.ProgressiveHold = 15
	f = func(at int64) warningFrame { return motionFrame(at, 40, 3, 2, 2) }
	d = drive(p, assumedState(normal), 11, f)
	if d.State != "WARNING" {
		t.Fatal(d)
	}
	d = drive(p, d, 5, f)
	if d.State != "CRITICAL" || d.Trigger != "progressive_critical" {
		t.Fatal(d)
	}
}

func TestWarningClocks(t *testing.T) {
	p := warningLab(t)
	for _, why := range []string{"session", "gateway", "baseline", "gap", "stall", "reversed", "maintenance", "node", "source_stopped", "burst", "impact", "score_switched"} {
		t.Run(why, func(t *testing.T) {
			d := drive(p, assumedState(normal), 10, displacedFrame)
			b := displacedFrame(d.At + 1000)
			c := b.Clocks["a/T"]
			reset := ""
			switch why {
			case "session":
				c.Session = "new"
				reset = "session_changed"
			case "gateway":
				c.Gateway = "new"
				reset = "session_changed"
			case "baseline":
				c.Revision++
				reset = "revision_changed"
			case "gap":
				b = displacedFrame(d.At + 2500)
				c = b.Clocks["a/T"]
				reset = "observation_gap"
			case "stall":
				b = displacedFrame(d.At + 20000)
				c = b.Clocks["a/T"]
				reset = "evaluator_stall"
			case "reversed":
				b = displacedFrame(d.At - 1000)
				c = b.Clocks["a/T"]
				reset = "clock_reversed"
			case "maintenance":
				c.Since = d.At
				reset = "eligibility_changed"
			case "node":
				b.Motion[0].Node = "b"
				b.Clocks["b/T"] = c
				reset = "condition_cleared"
			case "source_stopped":
				c.At = d.At
			case "burst":
				c.Seen = d.At
			case "impact":
				b.Motion = nil
				reset = "condition_cleared"
			case "score_switched":
				b.Motion = nil
				b.scoreKeys = []string{"b/T"}
				b.Clocks["b/T"] = c
				reset = "source_changed"
			}
			b.Clocks["a/T"] = c
			d = p.decide(d, b, "a", "")
			if d.State != "NORMAL" || reset != "" && !hasReset(d, reset) {
				t.Fatal(d)
			}
		})
	}
	b := displacedFrame(saiTime)
	var d warningDecision
	for i := 0; i < 80; i++ {
		b.Result.At += 1000
		d = p.decide(d, b, "a", "")
	}
	if d.State != "UNASSESSED" || d.Candidates[0].Elapsed != 0 {
		t.Fatal(d)
	}
	// Sub-second receipt advancement limits a two-second source burst.
	d = drive(p, assumedState(normal), 1, displacedFrame)
	b = displacedFrame(d.At + 2000)
	c := b.Clocks["a/T"]
	c.Seen = d.At + 80
	b.Clocks["a/T"] = c
	d = p.decide(d, b, "a", "")
	if d.Candidates[0].Elapsed != 80 {
		t.Fatal(d)
	}
}

func TestWarningRecovery(t *testing.T) {
	p := warningLab(t)
	d := drive(p, assumedState(normal), 11, displacedFrame)
	d = drive(p, d, 130, func(at int64) warningFrame { return motionFrame(at, 26.25, 3, 0, 0) })
	if d.State != "CRITICAL" || !slices.Contains(d.Blocked, "displacement_persists:a") {
		t.Fatal(d)
	}
	d = drive(p, d, 120, quietFrame)
	if d.State != "CRITICAL" {
		t.Fatal("early release")
	}
	d = drive(p, d, 1, displacedFrame)
	if d.State != "CRITICAL" || len(d.Candidates) != 0 {
		t.Fatal(d)
	}
	d = drive(p, d, 120, quietFrame)
	b := quietFrame(d.At + 1000)
	b.Blocks = []string{"maintenance_active"}
	d = p.decide(d, b, "a", "")
	if d.State != "CRITICAL" || d.Supported || len(d.Candidates) != 0 {
		t.Fatal(d)
	}
	d = drive(p, d, 125, func(at int64) warningFrame {
		b := quietFrame(at)
		c := b.Clocks["a/T"]
		c.Revision = 2
		b.Clocks["a/T"] = c
		return b
	})
	if d.State != "CRITICAL" || !slices.Contains(d.Blocked, "baseline_changed:a/T") {
		t.Fatal(d)
	}
	for _, step := range []struct {
		time int
		want string
	}{{120, "WARNING"}, {180, "WATCH"}, {300, "NORMAL"}} {
		old := d.State
		d = drive(p, d, step.time, quietFrame)
		if d.State != old {
			t.Fatal(d)
		}
		d = drive(p, d, 1, quietFrame)
		if d.State != step.want || len(d.Candidates) > 0 {
			t.Fatal(d)
		}
	}
	// A release threshold is strict. Oscillation resets the timer.
	d = drive(p, assumedState(watch), 700, func(at int64) warningFrame { return motionFrame(at, 14+float64(at/1000%2), 0, 0, 0) })
	if d.State != "WATCH" {
		t.Fatal(d)
	}
}

func TestWarningDeterministic(t *testing.T) {
	p := warningLab(t)
	d := drive(p, assumedState(normal), 7, displacedFrame)
	b := displacedFrame(d.At + 1000)
	encode := func() string {
		v, e := json.Marshal(p.decide(d, b, "a", ""))
		if e != nil {
			t.Fatal(e)
		}
		return string(v)
	}
	want := encode()
	for i := 0; i < 10; i++ {
		if got := encode(); got != want {
			t.Fatal(got, want)
		}
	}
}

func TestWarningOriginalSoilTrend(t *testing.T) {
	p, s := warningLab(t), scoringProfile(t)
	frame := func(at int64, wet, hasTrend bool) warningFrame {
		value := 0.
		if wet {
			value = 100
		}
		n := normalizedNode(s, "env", map[string]float64{"R": value})
		n.expectsSoil, n.expectsRain = true, true
		level, trend := missingMetric("S_level", ""), missingMetric("S_trend", "insufficient_coverage")
		level.measure(value, nil)
		if hasTrend {
			trend.measure(value, nil)
		}
		n.Features["S"] = s.soilFeature(level, trend, nil)
		for _, k := range []string{"S", "R"} {
			f := n.Features[k]
			f.clock = evidenceClock{At: at, Seen: at, Session: "s", Revision: 3, Step: 1000}
			n.Features[k] = f
		}
		return p.evidence(s, fuseSAI(s, at, "lab", []saiNode{n}, "available"))
	}
	d := drive(p, assumedState(normal), 31, func(t int64) warningFrame { return frame(t, true, true) })
	if d.State != "WATCH" || d.Origins["env/S_trend"] != 3 {
		t.Fatal(d)
	}
	d = drive(p, d, 302, func(t int64) warningFrame { return frame(t, false, false) })
	if d.State != "WATCH" || !slices.Contains(d.Blocked, "original_source_missing:env/S_trend") {
		t.Fatal(d)
	}
	d = drive(p, d, 301, func(t int64) warningFrame { return frame(t, false, true) })
	if d.State != "NORMAL" {
		t.Fatal(d)
	}
}
