package main

import (
	"math"
	"slices"
	"testing"
)

func TestDryEnvironmentalClearance(t *testing.T) {
	r := buildRig(t, "esp32_environment_analog", saiTime)
	for i := -70; i <= 6; i++ {
		x := r.sample(i*5, 0)
		x.data = `{"rain_raw":4085,"soil_raw":3260}`
		if i < -5 {
			x.data = `{"rain_raw":4085}`
		}
		put(t, r.a.db, x)
	}
	var v *warningView
	for i := 0; i <= 30; i++ {
		v = r.at(int64(i) * 1000)
		if i < 30 && v.State != "UNASSESSED" {
			t.Fatal("early initialization", i, v.State)
		}
	}
	if v.State != "NORMAL" || math.Abs(v.ClearFraction-.8) > 1e-15 || v.Result.Observed != 0 || math.Abs(v.ClearCeiling-6) > 1e-13 || len(v.Blocks) != 0 {
		t.Fatalf("fraction %.17g score %v ceiling %.17g blocks %v state %s", v.ClearFraction, v.Result.Observed, v.ClearCeiling, v.Blocks, v.State)
	}
}

func TestInclusiveClearance(t *testing.T) {
	p := warningLab(t)
	for _, tc := range []struct {
		name              string
		soil, rain, level float64
		pass              bool
	}{
		{"default", .20, .10, .70, true},
		{"different split", .15, .15, .60, true},
		{"below", .20, .10, .70 - 1e-12, false},
		{"above", .20, .10, .70 + 1e-12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scoringProfile(t)
			s.Weights["S"], s.Weights["R"], s.LevelFraction = tc.soil, tc.rain, tc.level
			if err := s.validate(); err != nil {
				t.Fatal(err)
			}
			frame := func(at int64) warningFrame {
				n := normalizedNode(s, "env", map[string]float64{"R": 0})
				n.expectsRain, n.expectsSoil = true, true
				level := missingMetric("S_level", "")
				level.measure(0, nil)
				n.Features["S"] = s.soilFeature(level, missingMetric("S_trend", "insufficient_coverage"), nil)
				for _, key := range []string{"R", "S"} {
					f := n.Features[key]
					f.clock = evidenceClock{At: at, Seen: at, Step: 1000, Session: "boot", Revision: 1}
					n.Features[key] = f
				}
				return p.evidence(s, fuseSAI(s, at, "lab", []saiNode{n}, "available"))
			}
			b := frame(saiTime)
			if slices.Contains(b.Blocks, "insufficient_evidence") == tc.pass || (b.quality == "insufficient") == tc.pass {
				t.Fatal(b.Blocks, b.quality, b.ClearFraction)
			}
			d := drive(p, assumedState(watch), 300, frame)
			if d.State != "WATCH" {
				t.Fatal("early recovery", d.State)
			}
			d = drive(p, d, 1, frame)
			if (d.State == "NORMAL") != tc.pass {
				t.Fatal(d.State, d.Blocked)
			}
		})
	}
	for _, weights := range [][]float64{{.1, .2, .5}, {.5, .2, .1}, {.5, .1, .2}} {
		if !meetsClearanceCoverage(weights[0]+weights[1]+weights[2], .8) {
			t.Fatal(weights)
		}
	}
	if meetsClearanceCoverage(0, .8) || !meetsClearanceCoverage(1, 1) || !meetsClearanceCoverage(.8, .8) || meetsClearanceCoverage(.8-1e-13, .8) {
		t.Fatal("incorrect coverage boundary")
	}
}

func TestReceiptSpanInclusiveCoverage(t *testing.T) {
	s := scoringProfile(t)
	s.Minimum = .81 // Multiplying by 5000 rounds upward past 4050 ms.
	for _, span := range []int64{4049, 4050, 4051} {
		pts := []saiPoint{{1000, 1000, 0}, {2000, 2000, 0}, {3000, 3000, 0}, {4000, 4000, 0}, {5000, span, 0}}
		m, accepted := s.window("T", pts, 5000, 5, 1000)
		f := s.duration("V", "", saiDuration{samples: 5, firstSeen: 1000, lastSeen: span, step: 1000, observed: 4050}, 5)
		if (len(accepted) > 0) != (span >= 4050) || f.Available != (span >= 4050) {
			t.Fatal(span, m, f)
		}
	}
}

func TestClearanceFeatureCombinations(t *testing.T) {
	p, s := warningLab(t), scoringProfile(t)
	s.LevelFraction = .8
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		level, trend bool
		want         float64
	}{
		{"no evidence", false, false, 0}, {"soil level only", true, false, .8}, {"both soil parts", true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := normalizedNode(s, "soil", nil)
			n.expectsSoil = true
			level, trend := missingMetric("S_level", "no_readings"), missingMetric("S_trend", "insufficient_coverage")
			if tc.level {
				level.measure(0, nil)
			}
			if tc.trend {
				trend.measure(0, nil)
			}
			f := s.soilFeature(level, trend, nil)
			f.clock = evidenceClock{At: saiTime, Seen: saiTime, Step: 1000, Session: "s"}
			n.Features["S"] = f
			b := p.evidence(s, fuseSAI(s, saiTime, "lab", []saiNode{n}, "available"))
			if math.Abs(b.ClearFraction-tc.want) > 1e-15 || slices.Contains(b.Blocks, "insufficient_evidence") == tc.level {
				t.Fatal(b.ClearFraction, b.Blocks)
			}
		})
	}
}
