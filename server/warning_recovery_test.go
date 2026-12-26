package main

import (
	"slices"
	"testing"
)

func TestRecoveryTwoMounts(t *testing.T) {
	p, s := warningLab(t), scoringProfile(t)
	const duo, phone = "duo-s-01", "iphone6s-01"
	phoneTilt, duoTilt := 5.1, 0.
	missing := ""
	revision := 1
	// Real scoring curves, independent motion clocks and one ENV source.
	frame := func(at int64) warningFrame {
		nodes := []saiNode{}
		for _, id := range []string{duo, phone} {
			n := s.node(member{ID: id}, "Reporting", "unsupported")
			n.expectsMotion = true
			values := map[string]float64{"T": phoneTilt, "D": .01, "V": 0}
			rev := revision
			if id == duo {
				n.expectsSoil, n.expectsRain = true, true
				values["T"], values["S"], values["R"] = duoTilt, 0, 0
				rev = 1
			}
			for key, x := range values {
				if id == phone && missing != "" {
					n.Features[key] = s.missing(key, missing)
					continue
				}
				m := missingMetric(key, "")
				m.measure(x, s.Curves[key])
				f := s.feature(key, m)
				f.clock = evidenceClock{At: at, Seen: at, Step: 1000, Session: id, Revision: rev}
				f.Baseline = rev
				n.Features[key] = f
			}
			nodes = append(nodes, n)
		}
		return p.evidence(s, fuseSAI(s, at, "lab", nodes, "available"))
	}
	d := drive(p, assumedState(normal), 11, frame)
	if d.State != "CRITICAL" || d.Origins[phone+"/T"] != 1 || d.SupportRule != "inclination_critical:"+phone {
		t.Fatal(d)
	}
	phoneTilt, duoTilt = 0, 1.13
	b := frame(d.At + 1000)
	if b.Result.Status != "complete" || b.Result.Features["T"].Node != duo || b.Result.Observed < 9.8 || b.Result.Observed > 10 {
		t.Fatal(b.Result)
	}
	d = drive(p, d, 121, frame)
	for range 2 {
		if d.State != "WARNING" || d.Trigger != "recovery_confirmed" || d.Supported || d.SupportRule != "" || d.Recovery.Status != "blocked" ||
			d.Recovery.Required != 180000 || d.Recovery.Target != "WATCH" || len(d.Recovery.Blockers) != 1 {
			t.Fatal(d, d.Recovery)
		}
		x := d.Recovery.Blockers[0]
		if x.Code != "displacement_persists" || x.Node != duo || *x.Value != 1.13 || x.Unit != "deg" || x.Below != .8 {
			t.Fatal(x)
		}
		d = drive(p, d, 1, frame)
	}
	duoTilt = .4
	d = drive(p, d, 35, frame)
	phoneTilt = .45 // Selected pair switches, both clocks continue.
	d = drive(p, d, 50, frame)
	if d.Recovery.Status != "pending" || d.Recovery.Elapsed != 84000 || d.Candidates[0].Elapsed != 84000 ||
		frame(d.At).Result.Features["T"].Node != phone {
		t.Fatal(d)
	}
	duoTilt = 3.1
	d = drive(p, d, 1, frame)
	if !d.Supported || d.SupportRule != "inclination_warning:"+duo || d.LastSupport != d.At || d.LastInterruption == nil ||
		!slices.Contains(d.LastInterruption.Blocks, "displacement_persists:"+duo) || len(d.Candidates) > 0 {
		t.Fatal(d)
	}
	duoTilt = .4
	missing = "disconnected"
	last := d.LastSupport
	d = drive(p, d, 1, frame)
	x := d.Recovery.Blockers[0]
	if d.Supported || d.LastSupport != last || x.Code != "original_source_missing" || x.Node != phone || x.Channel != "T" || x.Quality != missing {
		t.Fatal(d, x)
	}
	missing = ""
	revision = 2
	d = drive(p, d, 1, frame)
	if d.Recovery.Blockers[0].Code != "baseline_changed" {
		t.Fatal(d.Recovery)
	}
	revision = 1
	d = drive(p, d, 1, frame)
	if d.Recovery.Status != "pending" || d.Recovery.Elapsed != 0 {
		t.Fatal(d)
	}
	d = drive(p, d, 180, frame)
	if d.State != "WATCH" || d.Recovery.Status != "ready" || d.Recovery.Target != "NORMAL" || d.Recovery.Required != 300000 || len(d.Candidates) > 0 {
		t.Fatal(d)
	}
	d = drive(p, d, 301, frame)
	if d.State != "NORMAL" || d.Recovery != nil || len(d.Origins) > 0 {
		t.Fatal(d)
	}
}

func TestRecoveryMultipleChecksAndStaleAPI(t *testing.T) {
	p := warningLab(t)
	p.ReleaseRate = .17
	p.Warning.Release = 39
	d := drive(p, assumedState(warning), 12, quietFrame)
	b := motionFrame(d.At+1000, 41, .3, .18, 0)
	b.Blocks = []string{"missing_S:stale", "maintenance_active"}
	d = p.decide(d, b, "a", "")
	x := d.Recovery.Blockers
	if len(x) != 4 || x[0].Code != "maintenance_active" || x[1].Code != "rate_not_clear" || *x[1].Value != .18 || x[1].Below != .17 ||
		x[2].Channel != "S" || x[2].Quality != "stale" || *x[3].Value != 41 || x[3].Below != 39 || d.LastInterruption == nil {
		t.Fatal(x)
	}
	a := service(t)
	a.warnings = &warningService{profile: p}
	snap := &warningSnapshot{at: d.At, sites: map[string]*warningView{"lab": {warningDecision: d}}}
	read := func(t int64) warningView { return a.warningResponse(snap, t)["sites"].(map[string]warningView)["lab"] }
	if read(d.At+p.Stall+1).Recovery != nil || read(d.At).Recovery == nil {
		t.Fatal("stale recovery or snapshot mutation")
	}
	snap.failure = "persistence_failed"
	if read(d.At).Recovery != nil {
		t.Fatal("failed commit displayed")
	}
}
