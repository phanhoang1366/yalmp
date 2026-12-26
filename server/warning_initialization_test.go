package main

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

// The default two stationary members, with independent acquisition and
// delivery clocks. Only the Duo supplies the two calibrated ENV channels.
func initializationRig(t *testing.T, phoneTilt float64, startDuo int) (*warningRig, *warningRig) {
	t.Helper()
	a := lab(t)
	phone := &warningRig{t, a, fixture(t, "ios_motion"), saiTime}
	duo := &warningRig{t, a, fixture(t, "gateway_motion"), saiTime}
	laboratoryBaseline(t, a, "lab-01", saiTime-3600000)
	b := reference{Start: saiTime - 3600000, Limits: a.inventory.Settings}
	if _, err := a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", duo.template.node, "lab-01", "board-1", b.Start, encode(b)); err != nil {
		t.Fatal(err)
	}
	if err := a.initWarnings(context.Background(), warningLab(t)); err != nil {
		t.Fatal(err)
	}
	rows := laboratoryEnv(t, constantADC(3258), constantADC(4050))
	for i := range rows {
		rows[i].at -= 1700
		rows[i].seen = rows[i].at + 130
	}
	for i := -70; i <= 0; i++ {
		rows = append(rows, jitteredMotion(phone, i, phoneTilt))
		if i >= startDuo {
			rows = append(rows, jitteredMotion(duo, i, .35))
		}
	}
	put(t, a.db, rows...)
	return phone, duo
}

func jitteredMotion(r *warningRig, i int, tilt float64) sample {
	x := r.sample(i, tilt)
	x.at += int64(i%3) * 13
	if x.node == "duo-s-01" {
		x.at += 170
	}
	x.seen = x.at + 90 + int64(i%4)*11
	return x
}

func TestWarningInitialCompleteScoreBlocked(t *testing.T) {
	for _, start := range []int{-70, -15} {
		phone, _ := initializationRig(t, .602, start)
		v := phone.at(660)
		if v.State != "UNASSESSED" || len(v.Candidates) != 0 || v.Result.Status != "complete" ||
			v.Result.Weight != 1 || math.Abs(*v.Result.SAI-4.57) > .01 ||
			!slices.Contains(v.Blocked, "displacement_persists:iphone6s-01") {
			t.Fatal(v.warningDecision, v.Result.SAI)
		}
		if start == -70 {
			if v.Quality != "degraded" || len(v.Blocks) != 0 {
				t.Fatal("provisional calibration must not block clearance", v.Blocks)
			}
		} else if v.Quality != "insufficient" || !slices.Contains(v.Blocks, "movement_incomplete:duo-s-01/D") ||
			v.Result.Nodes[0].Features["D"].Quality != "insufficient_coverage" {
			t.Fatal("missing coverage on an unselected mount", v.Blocks)
		}
	}
}

func TestWarningAsynchronousInitialization(t *testing.T) {
	phone, duo := initializationRig(t, .36, -70)
	v := phone.at(660)
	if len(v.Candidates) != 1 || v.Candidates[0].Rule != "initial_normal" || v.Result.Features["T"].Node != phone.template.node {
		t.Fatal(v.warningDecision)
	}
	var switched, interrupted, restarted bool
	for i := 1; i <= 55; i++ {
		x := jitteredMotion(duo, i, .37)
		if i == 8 {
			// A late arrival leaves less than 80% in the 5 s window on
			// just one mount. The selected score can still be complete.
			x.seen += 600
		}
		rows := []sample{x, jitteredMotion(phone, i, .36)}
		if i%5 == 3 {
			e := observation(t, saiTime-361700, 73+i/5, 4050)
			e.data = strings.Replace(e.data, "2265", "3258", 1)
			e.at += int64(i%3) * 12
			e.seen = e.at + 135
			rows = append(rows, e)
		}
		put(t, phone.a.db, rows...)
		if put(t, phone.a.db, x).duplicates != 1 {
			t.Fatal("expected duplicate")
		}
		v = phone.at(int64(i)*1000 + 660 + int64(i%3)*10)
		if i < 8 {
			if len(v.Resets) != 0 || len(v.Candidates) != 1 || v.Candidates[0].Start != saiTime+660 {
				t.Fatal("source selection reset initialization", i, v.warningDecision)
			}
			switched = switched || v.Result.Features["T"].Node == duo.template.node
			if i == 2 && (v.Candidates[0].Elapsed != 0 || v.Candidates[0].Evidence["duo-s-01/T"].Elapsed == 0) {
				t.Fatal("ENV should limit elapsed time without resetting motion")
			}
		} else if i == 8 {
			interrupted = hasReset(v.warningDecision, "condition_cleared") && len(v.Candidates) == 0 &&
				v.Result.Status == "complete" && slices.Contains(v.Blocks, "movement_incomplete:duo-s-01/T")
		} else if len(v.Candidates) > 0 && !restarted {
			x := v.LastInterruption
			restarted = v.Candidates[0].Elapsed == 0 && v.Candidates[0].Start == v.At &&
				x != nil && x.At < v.At && x.Rule == "initial_normal" && slices.Contains(x.Blocks, "movement_incomplete:duo-s-01/T")
		}
		if v.State == "NORMAL" {
			if !switched || !interrupted || !restarted || i < 39 || v.Confirmed == nil || v.LastInterruption != nil ||
				v.Confirmed.Elapsed != 30000 || phone.count() != 1 {
				t.Fatal(i, switched, interrupted, restarted, v.warningDecision)
			}
			var history struct {
				Events []struct{ Detail struct{ Candidate candidate } }
			}
			if err := json.Unmarshal([]byte(request(t, phone.a, "warnings/history?site=lab-01", 200)), &history); err != nil ||
				len(history.Events) != 1 || history.Events[0].Detail.Candidate.Rule != "initial_normal" {
				t.Fatal(err, history)
			}
			return
		}
	}
	t.Fatal("failed to establish NORMAL", v.warningDecision)
}

func TestWarningInitialDiagnostics(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	r.series(-65, 0, .2)
	r.at(0)
	for i := 1; i <= 10; i++ {
		r.tick(i, .2)
	}
	read := func() warningView {
		var data struct {
			Sites map[string]warningView
		}
		snap := r.a.warnings.published.Load()
		body, err := json.Marshal(r.a.warningResponse(snap, snap.at+100))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &data); err != nil {
			t.Fatal(err)
		}
		return data.Sites["lab-01"]
	}
	v := read()
	if len(v.Candidates) != 1 || v.Candidates[0].Rule != "initial_normal" || v.Candidates[0].Elapsed != 10000 || v.Candidates[0].Required != 30000 {
		t.Fatal(v.warningDecision)
	}
	if _, err := r.a.db.writer.Exec("UPDATE baselines SET stop=?", r.end+10100); err != nil {
		t.Fatal(err)
	}
	r.at(10200)
	r.at(10400)
	v = read()
	if len(v.Candidates) != 0 || len(v.Resets) != 0 || v.LastInterruption == nil || v.LastInterruption.At != r.end+10200 ||
		!slices.Contains(v.LastInterruption.Blocks, "missing_T:baseline_required") {
		t.Fatal(v.warningDecision)
	}
	if _, err := r.a.maintain(context.Background(), "start", r.template.node, maintenanceInput{Duration: "indefinite"}, "", r.end+10500); err != nil {
		t.Fatal(err)
	}
	r.at(10600)
	v = read()
	if v.Quality != "paused" || !slices.Contains(v.Blocks, "maintenance_active") || len(v.Candidates) > 0 {
		t.Fatal(v.warningDecision)
	}
}

func TestWarningSupportClock(t *testing.T) {
	p := warningLab(t)
	d := drive(p, warningDecision{}, 11, displacedFrame)
	if d.State != "CRITICAL" || d.LastSupport != d.At {
		t.Fatal(d)
	}
	held := drive(p, d, 3, func(at int64) warningFrame {
		b := quietFrame(at)
		b.Blocks = []string{"movement_incomplete:a/T"}
		b.Motion = nil
		delete(b.Clocks, "a/T")
		return b
	})
	if held.Supported || held.LastEvidence != held.At || held.LastSupport != d.At {
		t.Fatal("unrelated observations refreshed a retained warning", held)
	}
}

func TestWarningGatewayWithPhoneOffline(t *testing.T) {
	_, duo := initializationRig(t, .602, -70)
	for i := range duo.a.inventory.Sites[0].Nodes {
		duo.a.inventory.Sites[0].Nodes[i].ComparisonGroup = "mounts"
	}
	if err := duo.a.initWarnings(context.Background(), warningLab(t)); err != nil {
		t.Fatal(err)
	}
	// Real v1 gateway envelopes lack deployment_mode. Exercise a fresh
	// gateway session after baseline acquisition, with no online peer.
	duo.template.gateway = strings.Repeat("c", 32)
	if duo.template.mode != "" {
		t.Fatal("expected gateway mode to be absent")
	}
	offline, meta, health := fixture(t, "ios_status"), fixture(t, "gateway_metadata"), fixture(t, "gateway_health")
	offline.seen, meta.seen = saiTime+1000, saiTime+1000
	health.at, health.seen, health.gateway = saiTime+70500, saiTime+70600, duo.template.gateway
	put(t, duo.a.db, offline, meta, health)
	duo.series(1, 70, 0)
	v := duo.at(70750)
	for _, key := range []string{"T", "D", "V"} {
		f := v.Result.Features[key]
		if f.Node != "duo-s-01" || !f.Available || f.Contribution == nil || *f.Contribution != 0 {
			t.Fatalf("zero-point %s was not selected: %+v", key, f)
		}
	}
	if v.Result.Nodes[0].Connectivity != "Reporting" || v.Result.Nodes[1].Connectivity != "Disconnected" ||
		len(v.Result.Disagreement) != 0 || len(v.Motion) != 1 || v.Motion[0].Baseline == 0 ||
		!slices.Contains(v.Blocks, "movement_incomplete:iphone6s-01/T") || len(v.Candidates) != 0 {
		t.Fatal(v.warningDecision, v.Motion)
	}
	// Passing the vibration classifier does not guarantee quiet orientation.
	x := duo.sample(71, 0)
	x.data = strings.Replace(x.data, `"rms_g":0.011`, `"rms_g":0.016`, 1)
	put(t, duo.a.db, x)
	v = duo.at(71750)
	if v.Result.Nodes[0].Features["T"].Quality != "dynamic" || !v.Result.Features["V"].Available ||
		v.Result.Features["T"].Quality != "no_eligible_source" || v.Result.Features["D"].Quality != "no_eligible_source" {
		t.Fatal(v.Result.Nodes[0].Features)
	}
	v = duo.tick(72, 0)
	if v.Result.Nodes[0].Features["T"].Quality != "insufficient_coverage" || !v.Result.Features["V"].Available {
		t.Fatal(v.Result.Nodes[0].Features)
	}
	duo.series(73, 77, 0)
	v = duo.at(77500)
	if !v.Result.Features["T"].Available || v.Result.Features["D"].Available {
		t.Fatal("T and D should warm up independently", v.Result.Features)
	}
	duo.series(78, 132, 0)
	v = duo.at(132500)
	if !v.Result.Features["D"].Available || v.Result.Features["T"].Node != "duo-s-01" {
		t.Fatal(v.Result.Features)
	}
}

// A five-second window can lack eligible time on a regular 1 Hz stream.
// Model a pair of delayed, then closely spaced deliveries. A longer window
// can support a regression and vibration while T still blocks D.
func TestWarningGatewayCoverageAtEvaluation(t *testing.T) {
	r := buildRig(t, "gateway_motion", saiTime)
	r.series(-64, -5, .05)
	for i := -4; i <= 0; i++ {
		x := r.sample(i, .05)
		x.seen += 150
		if i == -4 {
			x.seen += 1045
		} else if i == -3 {
			x.seen += 100
		}
		put(t, r.a.db, x)
	}
	v := r.at(470)
	f := v.Result.Nodes[0].Features
	if f["T"].Eligible != 4530 || !f["T"].ShortReceiptSpan || f["T"].Available ||
		f["D"].Quality != "tilt_unavailable" || !f["V"].Available {
		t.Fatal("a high capture fraction cannot make up for a short receipt span", f)
	}
	v = r.at(1467)
	f = v.Result.Nodes[0].Features
	if f["T"].Samples != 4 || f["T"].Eligible != 3533 || f["T"].Quality != "insufficient_coverage" ||
		f["D"].Quality != "tilt_unavailable" || f["D"].Value == nil || !f["V"].Available ||
		len(v.Candidates) != 0 || v.ObservationMinimum != .8 {
		t.Fatal("short capture window", f)
	}
}
