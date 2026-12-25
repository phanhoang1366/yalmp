package main

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

const saiTime int64 = 1797683700000

func scoringProfile(t *testing.T) saiProfile {
	t.Helper()
	p, e := loadSAI("")
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func nearSAI(t *testing.T, v *float64, want float64) {
	t.Helper()
	if v == nil {
		t.Fatalf("missing value, want %v", want)
	}
	if !finiteScore(*v) || math.Abs(*v-want) > 1e-7 {
		t.Fatalf("got %.12g, want %.12g", *v, want)
	}
}

func TestSAIProfile(t *testing.T) {
	p := scoringProfile(t)
	for key, c := range p.Curves {
		nearSAI(t, c.normalize(-1), 0)
		nearSAI(t, c.normalize(10000), 100)
		for i, pair := range c {
			nearSAI(t, c.normalize(pair[0]), pair[1])
			if i > 0 {
				nearSAI(t, c.normalize((pair[0]+c[i-1][0])/2), (pair[1]+c[i-1][1])/2)
			}
		}
		for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			m := missingMetric(key, "missing")
			m.measure(x, c)
			if c.normalize(x) != nil || m.Available || m.Score != nil || m.Value != nil {
				t.Fatal(m)
			}
			if _, err := json.Marshal(m); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, change := range []func(*saiProfile){
		func(p *saiProfile) { p.Weights["T"] = 0.34 },
		func(p *saiProfile) { p.Weights["T"] = -0.1; p.Weights["D"] = 0.7 },
		func(p *saiProfile) { p.Weights["V"] = math.NaN() },
		func(p *saiProfile) { p.Curves["D"][1][0] = math.Inf(1) },
		func(p *saiProfile) { p.Curves["T"][1][0] = 0 },
		func(p *saiProfile) { p.Curves["S_level"][1] = []float64{30} },
		func(p *saiProfile) { p.Curves["S_trend"][2][1] = 101 },
		func(p *saiProfile) { p.Soil = -1 }, func(p *saiProfile) { p.Minimum = 1.01 },
		func(p *saiProfile) { p.Bucket = p.Rate }, func(p *saiProfile) { p.Wet = 99999 },
		func(p *saiProfile) { p.MotionGap = 0 }, func(p *saiProfile) { p.Version = 0 },
	} {
		invalid := scoringProfile(t)
		change(&invalid)
		if invalid.validate() == nil {
			t.Errorf("accepted invalid profile %d", i)
		}
	}
	text := string(laboratoryJSON)
	for _, data := range []string{text + "{}", strings.Replace(text, "0.35", "null", 1), strings.Replace(text, "0.35", "1e999", 1), strings.Replace(text, "tilt_s", "unknown", 1)} {
		if _, e := parseSAI([]byte(data)); e == nil {
			t.Errorf("invalid JSON profile accepted")
		}
	}
	path := t.TempDir() + "/profile.json"
	p.Version++
	p.Curves["T"][2][1] = 12
	data, _ := json.Marshal(p)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	custom, e := loadSAI(path)
	if e != nil || custom.Version != 2 {
		t.Fatal(e)
	}
	nearSAI(t, custom.Curves["T"].normalize(.5), 12)
}

func normalizedNode(p saiProfile, id string, scores map[string]float64) saiNode {
	n := p.node(member{ID: id}, "Reporting", "unsupported")
	for key, v := range scores {
		m := missingMetric(key, "")
		m.measure(v, nil)
		n.Features[key] = p.feature(key, m)
	}
	return n
}

func TestSAIScenarios(t *testing.T) {
	p := scoringProfile(t)
	var fixtures []struct {
		saiResult
		Scores, Contributions map[string]float64
	}
	data, e := os.ReadFile("testdata/sai-scenarios.json")
	if e != nil {
		t.Fatal(e)
	}
	if err := json.Unmarshal(data, &fixtures); err != nil || len(fixtures) != 3 {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		r := fuseSAI(p, saiTime, "lab", []saiNode{normalizedNode(p, "a", f.Scores)}, "available")
		if r.Status != f.Status || (f.SAI == nil) != (r.SAI == nil) {
			t.Fatal(r)
		}
		if f.SAI != nil {
			nearSAI(t, r.SAI, *f.SAI)
		}
		nearSAI(t, &r.Observed, f.Observed)
		nearSAI(t, &r.Weight, f.Weight)
		nearSAI(t, &r.Lower, f.Lower)
		nearSAI(t, &r.Upper, f.Upper)
		for key, feature := range r.Features {
			if v, ok := f.Contributions[key]; ok {
				nearSAI(t, feature.Contribution, v)
			} else if feature.Contribution != nil || feature.Score != nil || feature.Available {
				t.Fatal(feature)
			}
		}
	}
	for _, v := range []float64{0, 100} {
		n := normalizedNode(p, "a", map[string]float64{"T": v, "D": v, "S": v, "R": v, "V": v})
		r := fuseSAI(p, saiTime, "lab", []saiNode{n}, "degraded")
		if r.Quality != "degraded" || r.Status != "complete" {
			t.Fatal(r)
		}
		nearSAI(t, r.SAI, v)
	}
}

func TestSAIFusion(t *testing.T) {
	p := scoringProfile(t)
	a := normalizedNode(p, "a", map[string]float64{"T": 100, "D": 0})
	b := normalizedNode(p, "b", map[string]float64{"T": 0, "D": 100, "V": 10})
	c := normalizedNode(p, "c", map[string]float64{"T": 100, "D": 0})
	env := normalizedNode(p, "env", map[string]float64{"R": 100})
	level := missingMetric("S_level", "")
	level.measure(100, p.Curves["S_level"])
	env.Features["S"] = p.soilFeature(level, missingMetric("S_trend", "insufficient_coverage"), nil)
	assess := func(nodes ...saiNode) saiResult { return fuseSAI(p, saiTime, "lab", nodes, "available") }
	r := assess(b, env, a)
	nearSAI(t, &r.Observed, 60)
	nearSAI(t, &r.Weight, .94)
	nearSAI(t, &r.Upper, 66)
	if r.Features["S"].Score != nil || r.SAI != nil || len(r.Disagreement) != 0 || r.Features["T"].Node != "a" || r.Features["D"].Node != "a" || r.Features["V"].Node != "b" {
		t.Fatal(r)
	}
	a.Group, b.Group = "same-board", "same-board"
	x := assess(c, a, b, env)
	nearSAI(t, &x.Observed, r.Observed)
	if len(x.Disagreement) != 2 || x.Features["T"].Node != "a" {
		t.Fatal(x)
	}
	a.Features["D"] = p.missing("D", "insufficient_coverage")
	x = assess(b, a)
	if x.Features["D"].Available || x.Features["D"].Node != "a" || x.Features["T"].Node != "a" {
		t.Fatal(x)
	}
}

func TestSAIRegression(t *testing.T) {
	var pts []saiPoint
	for _, dt := range []int64{0, 200, 7500, 10000, 11300, 15600, 24000, 48700, 52200, 58000} {
		at := saiTime - 60000 + dt
		pts = append(pts, saiPoint{at, at, 2 + .5*float64(dt)/60000})
	}
	for _, bucket := range []int64{0, 5000} {
		v, ok := regression(pts, saiTime, bucket)
		if !ok {
			t.Fatal("missing trend")
		}
		nearSAI(t, &v, .5)
	}
	if _, ok := regression(pts[:2], saiTime, 0); ok {
		t.Fatal("two samples")
	}
	pts[1].at = pts[0].at
	if _, ok := regression(pts, saiTime, 5000); ok {
		t.Fatal("duplicate timestamp")
	}
}

func TestSAIMotion(t *testing.T) {
	p := scoringProfile(t)
	inv, _ := loadSites("")
	ref := &reference{Start: saiTime - 120000, Limits: inv.Settings, Revision: 3}
	series := func(base, slope float64) []motionPoint {
		var rows []motionPoint
		for i := 0; i < 60; i++ {
			at := saiTime - int64(59-i)*1000
			roll, pitch := base+slope*float64(i)/60, 0.
			rows = append(rows, motionPoint{id: int64(i + 1), at: at, seen: at, session: "boot", valid: true, roll: &roll, pitch: &pitch})
		}
		return rows
	}
	calc := func(rows []motionPoint, b *reference) map[string]saiFeature {
		n := p.node(member{ID: "m"}, "Reporting", "unsupported")
		p.motionFeatures(&n, rows, b, saiTime, 0)
		return n.Features
	}
	for _, c := range []struct{ base, rate, trend float64 }{{0, 0, 0}, {3, 0, 0}, {1, .5, 60}, {3, -.5, 0}} {
		f := calc(series(c.base, c.rate), ref)
		nearSAI(t, f["D"].Value, c.rate)
		nearSAI(t, f["D"].Score, c.trend)
		nearSAI(t, f["T"].Value, c.base+c.rate*57/60)
		nearSAI(t, f["T"].RawDeviation, c.base+c.rate*59/60)
		nearSAI(t, f["V"].Score, 0)
		if f["T"].Baseline != 3 {
			t.Fatal(f)
		}
	}
	rows := series(3, 0)
	rows[58].roll = new(float64)
	nearSAI(t, calc(rows, ref)["T"].Score, 75)
	rows[59].hit = true
	rows[59].impacts = 17
	f := calc(rows, ref)
	nearSAI(t, f["V"].Score, 0)
	if f["T"].Quality != "dynamic" || f["D"].Available {
		t.Fatal(f)
	}
	rows[59].active = true
	nearSAI(t, calc(rows, ref)["V"].Score, 0)
	rows[58].active = true
	nearSAI(t, calc(rows, ref)["V"].Score, 100./59)
	for i := range rows {
		rows[i].active = true
	}
	nearSAI(t, calc(rows, ref)["V"].Score, 100)
	rows = series(3, 0)
	f = calc(rows, nil)
	if f["D"].Available || f["T"].Quality != "baseline_required" || !f["V"].Available {
		t.Fatal(f)
	}
	replacement := *ref
	replacement.Start = saiTime - 10000
	f = calc(rows, &replacement)
	if !f["T"].Available || f["D"].Available || !f["V"].Available {
		t.Fatal(f)
	}
	for _, why := range []string{"restart", "gateway", "portable", "invalid", "fault", "gap", "late", "future", "burst"} {
		t.Run(why, func(t *testing.T) {
			rows := series(3, 0)
			switch why {
			case "restart":
				rows[59].session = "new"
			case "gateway":
				rows[59].gateway = "new"
			case "portable":
				rows[59].mode = "portable"
			case "invalid":
				rows[59].valid = false
			case "fault":
				rows[59].fault = true
			case "gap":
				rows = append(rows[:54], rows[59])
			case "late":
				rows = rows[:57]
				rows[56].seen = saiTime
			case "future":
				for i := range rows {
					rows[i].seen = saiTime + 1
				}
			case "burst":
				for i := range rows {
					rows[i].seen = saiTime
				}
			}
			f := calc(rows, ref)
			for _, k := range []string{"T", "D", "V"} {
				if f[k].Available {
					t.Fatalf("%s available %+v", k, f[k])
				}
			}
		})
	}
}
