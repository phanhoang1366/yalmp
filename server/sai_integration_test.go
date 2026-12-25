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

func snapshotScores(t *testing.T, a *app, at int64) map[string]saiResult {
	t.Helper()
	body, err := a.siteSnapshot(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = json.Marshal(body); err != nil {
		t.Fatal(err)
	}
	return body.SAI
}

func TestSAIReceiptCutoff(t *testing.T) {
	a := lab(t)
	a.inventory.Sites[0].Nodes = a.inventory.Sites[0].Nodes[:1]
	rows := laboratoryEnv(t, constantADC(2265), constantADC(3400))
	// This prior pair would establish a wet plate throughout the neutral
	// band. It had not been received at the first evaluation time.
	for _, i := range []int{8, 9} {
		rows[i].data = strings.Replace(rows[i].data, "3400", "2000", 1)
		rows[i].seen = saiTime + 1000
	}
	put(t, a.db, rows...)
	for _, dt := range []int64{1000, 0, 1000, 0} {
		snap, err := a.siteSnapshot(context.Background(), saiTime+dt)
		if err != nil {
			t.Fatal(err)
		}
		env := snap.Assessments["duo-s-01"]["environment"].(object)
		_, confirmed := env["rain"].(object)["plate"]
		if confirmed != (dt == 1000) {
			t.Fatal("cached plate ignored receipt time", dt, env["rain"])
		}
		if f := snap.SAI["lab-01"].Features["R"]; f.Score != nil || f.Quality != "unknown_plate" {
			t.Fatal("delayed confirmations used for SAI", f)
		}
	}
}

func laboratoryEnv(t *testing.T, soil, rain func(int) int) []sample {
	t.Helper()
	var rows []sample
	for i := 0; i <= 72; i++ {
		s := observation(t, saiTime-360000, i, rain(i))
		s.data = strings.Replace(s.data, "2265", fmt.Sprint(soil(i)), 1)
		rows = append(rows, s)
	}
	return rows
}
func constantADC(v int) func(int) int { return func(int) int { return v } }

func TestSAIEnvironmental(t *testing.T) {
	for _, c := range []struct {
		name       string
		soil, rain func(int) int
		wet, trend float64
	}{
		{"dry", constantADC(3260), constantADC(4050), 0, 0},
		{"wetting", func(i int) int { return 3100 - i*5 }, constantADC(2000), 100, 12. * 5 * 100 / 1990},
		{"drying", func(i int) int { return 1500 + i*5 }, constantADC(4050), 0, -12. * 5 * 100 / 1990},
		{"disturbance", func(i int) int {
			if i == 70 {
				return 0
			}
			return 2265
		}, constantADC(2000), 100, 0},
		{"transition", constantADC(2265), func(i int) int {
			if i >= 41 {
				return 2000
			}
			return 4050
		}, 50, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := lab(t)
			put(t, a.db, laboratoryEnv(t, c.soil, c.rain)...)
			r := snapshotScores(t, a, saiTime)["lab-01"]
			s, w := r.Features["S"], r.Features["R"]
			nearSAI(t, &r.Weight, .3)
			nearSAI(t, w.Score, c.wet)
			nearSAI(t, s.Parts["trend"].Value, c.trend)
			if c.trend <= 0 {
				nearSAI(t, s.Parts["trend"].Score, 0)
			}
			if c.name == "dry" {
				nearSAI(t, s.Score, 0)
			}
			if c.name == "disturbance" {
				nearSAI(t, s.Value, 50)
				nearSAI(t, s.Score, 17.5)
			}
			if !s.Available || s.Calibration == nil || s.Calibration.Version != 1 || !*s.Calibration.Provisional || !slices.Contains(r.Reasons, "R:provisional_calibration") {
				t.Fatal(s)
			}
			if w.Eligible != 300000 || w.Active == nil || w.Node != "duo-s-01" {
				t.Fatal(w)
			}
		})
	}
}

func TestSAIEnvironmentQuality(t *testing.T) {
	for _, why := range []string{"noisy", "stale", "uncalibrated", "unknown_plate", "delayed", "insufficient_coverage", "restart", "invalid", "gap", "cached", "missing_interval", "profile_changed"} {
		t.Run(why, func(t *testing.T) {
			a := lab(t)
			rows := laboratoryEnv(t, constantADC(2265), constantADC(2000))
			at := saiTime
			key, want := "R", why
			switch why {
			case "noisy":
				rows = laboratoryEnv(t, func(i int) int { return 2100 + 300*(i%2) }, constantADC(2000))
				key = "S"
			case "stale":
				at += 16000
			case "uncalibrated":
				a.profiles = nil
				key = "S"
			case "unknown_plate":
				rows = laboratoryEnv(t, constantADC(2265), constantADC(3400))
			case "delayed":
				for i := range rows {
					rows[i].seen += 6000
				}
				at += 6000
			case "insufficient_coverage":
				rows = rows[40:]
			case "restart":
				rows[72].session = "next"
				want = "unknown_plate"
			case "invalid":
				rows[72] = observation(t, saiTime-360000, 72, -1)
			case "gap":
				rows = append(rows[:50], rows[68:]...)
				want = "insufficient_coverage"
			case "cached":
				for i := range rows {
					if i%2 == 0 {
						rows[i].data = strings.Replace(rows[i].data, "{", `{"rain_raw_age_s":5,`, 1)
					}
				}
				want = "insufficient_coverage"
			case "missing_interval":
				rows = append(rows[:34], rows[35:]...)
			case "profile_changed":
				cal := a.profiles.At("duo-s-01", "rain", at)
				at += 1000
				cal.Effective = time.UnixMilli(at - 500)
			}
			put(t, a.db, rows...)
			x := snapshotScores(t, a, at)["lab-01"].Nodes[0].Features[key]
			if why == "missing_interval" {
				if x.Eligible != 290000 || !x.Available {
					t.Fatalf("%+v", x)
				}
				nearSAI(t, x.Score, 100)
				return
			}
			if x.Quality != want || x.Score != nil || x.Contribution != nil || x.Available {
				t.Fatalf("%s %+v", want, x)
			}
		})
	}
}

func laboratoryMotion(t *testing.T) []sample {
	m := fixture(t, "ios_motion")
	var rows []sample
	for i := 0; i < 65; i++ {
		tick := int64(100000 + i*1000)
		m.key, m.tick = fmt.Sprintf("motion%d", i), &tick
		m.at = saiTime - 64000 + int64(i)*1000
		m.seen = m.at
		m.data = `{"roll_deg":3,"pitch_deg":0,"valid":true,"rms_g":0.005,"peak_g":0.01,"impact":false,"vibration_active":false,"impact_events":0,"vibration_events":0}`
		rows = append(rows, m)
	}
	return rows
}

func laboratoryBaseline(t *testing.T, a *app, site string, start int64) {
	t.Helper()
	b := reference{Start: start, Limits: a.inventory.Settings}
	data, e := json.Marshal(b)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.db.writer.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", "iphone6s-01", site, "board-1", start, string(data)); e != nil {
		t.Fatal(e)
	}
}

func TestSAISnapshot(t *testing.T) {
	a := lab(t)
	motion := laboratoryMotion(t)
	env := laboratoryEnv(t, constantADC(2265), constantADC(2000))
	put(t, a.db, append(motion, env...)...)
	get := func(at int64) saiResult { return snapshotScores(t, a, at)["lab-01"] }
	before := get(saiTime)
	if before.SAI != nil || before.Features["T"].Quality != "baseline_required" || before.Features["V"].Score == nil {
		t.Fatal(before)
	}
	laboratoryBaseline(t, a, "lab-01", saiTime-65000)
	r := get(saiTime)
	nearSAI(t, r.SAI, 39.75)
	if r.Features["T"].Node != "iphone6s-01" || r.Features["S"].Node != "duo-s-01" || r.Quality != "degraded" || r.Status != "complete" || !slices.Contains(r.Reasons, "site:incomplete_reporting") {
		t.Fatal(r)
	}
	same := func() {
		t.Helper()
		got, _ := json.Marshal(get(saiTime))
		want, _ := json.Marshal(r)
		if string(got) != string(want) {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Fatalf("changed result at byte %d: got %.180s, want %.180s", i, got[i:], want[i:])
		}
	}
	same()
	if put(t, a.db, motion[62], env[66]).duplicates != 2 {
		t.Fatal("duplicate telemetry persisted")
	}
	same()
	// Older samples inserted after their successors cannot interrupt live evidence.
	late := motion[45]
	tick := *late.tick + 500
	late.tick = &tick
	late.at += 500
	late.seen = saiTime
	late.key = "backfill"
	late.data = strings.Replace(late.data, `"impact":false`, `"impact":true`, 1)
	delayed := observation(t, saiTime-360000+500, 22, 4050)
	delayed.key = "delayed"
	delayed.seen = saiTime
	*delayed.tick += 500
	delayed.data = strings.Replace(delayed.data, "2265", "0", 1)
	put(t, a.db, late, delayed)
	// C.3 still records the late impact and interrupts its own short
	// orientation window. Preserve that diagnostic without changing SAI.
	r.Reasons = slices.Insert(r.Reasons, len(r.Reasons)-1, "site:partial_measurements")
	same()
	// Both source and receipt clocks must fall within the snapshot.
	future := motion[64]
	tick2 := *future.tick + 1000
	future.tick = &tick2
	future.at += 1000
	future.key = "future"
	future.data = strings.Replace(future.data, `"valid":true`, `"valid":false`, 1)
	futureEnv := observation(t, saiTime-360000, 73, -1)
	futureEnv.seen = saiTime
	put(t, a.db, future, futureEnv)
	same()
	// A historical capture that had not arrived yet must not warm the
	// soil median, including after another reader requested a later time.
	futureSeen := observation(t, saiTime-360000+1000, 70, 4050)
	*futureSeen.tick += 1000
	futureSeen.key = "future-receipt"
	futureSeen.seen = saiTime + 4000
	put(t, a.db, futureSeen)
	get(saiTime + 4000)
	same()
	a.db.close()
	db, e := openStore(a.db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	a.db = db
	defer db.close()
	a.envCache = nil
	same()
	if stale := get(saiTime + 30000); stale.Status != "unavailable" || stale.SAI != nil {
		t.Fatal(stale)
	}
	if _, e = db.writer.Exec("UPDATE baselines SET stop=?", saiTime-10000); e != nil {
		t.Fatal(e)
	}
	laboratoryBaseline(t, a, "lab-01", saiTime-10000)
	changed := get(saiTime)
	if changed.Features["T"].Baseline != 2 || changed.Features["D"].Score != nil || changed.Status != "partial" {
		t.Fatal(changed)
	}
	prev := get(saiTime - 11000)
	if prev.Features["T"].Baseline != 1 || !prev.Features["D"].Available {
		t.Fatal(prev)
	}
	var api struct {
		SAI     map[string]saiResult
		Profile saiProfile `json:"sai_profile"`
	}
	if err := json.Unmarshal([]byte(request(t, a, "sites", 200)), &api); err != nil || api.Profile.ID != "laboratory-v1" || api.SAI["lab-01"].Version != 1 {
		t.Fatal(err, api)
	}
}

func TestSAISitesAndMaintenance(t *testing.T) {
	a := lab(t)
	a.inventory.Sites = []site{
		{ID: "env", Nodes: a.inventory.Sites[0].Nodes[:1]},
		{ID: "motion", Nodes: a.inventory.Sites[0].Nodes[1:]},
	}
	put(t, a.db, laboratoryMotion(t)...)
	put(t, a.db, laboratoryEnv(t, constantADC(2265), constantADC(2000))...)
	laboratoryBaseline(t, a, "motion", saiTime-70000)
	get := func(at int64) map[string]saiResult { return snapshotScores(t, a, at) }
	r := get(saiTime)
	motion, env := r["motion"], r["env"]
	nearSAI(t, &motion.Weight, .70)
	nearSAI(t, &env.Weight, .30)
	if motion.Features["R"].Available || env.Features["T"].Available {
		t.Fatal("cross-site contribution")
	}
	a.inventory.Sites[1].Nodes[0].Role = "portable"
	if x := get(saiTime)["motion"]; x.Weight != 0 || x.Nodes[0].Features["V"].Quality != "portable" {
		t.Fatal(x)
	}
	a.inventory.Sites[1].Nodes[0].Role = "stationary"
	for _, id := range []string{"iphone6s-01", "duo-s-01"} {
		if _, e := a.maintain(context.Background(), "start", id, maintenanceInput{Duration: "indefinite"}, "", saiTime+1); e != nil {
			t.Fatal(e)
		}
	}
	if get(saiTime)["motion"].Weight == 0 {
		t.Fatal("future maintenance")
	}
	for _, x := range get(saiTime + 2) {
		if x.Status != "unavailable" || x.Quality != "paused" || x.Nodes[0].Features["S"].Quality != "maintenance" {
			t.Fatal(x)
		}
	}
	for _, id := range []string{"iphone6s-01", "duo-s-01"} {
		if _, e := a.maintain(context.Background(), "end", id, maintenanceInput{}, "", saiTime+3); e != nil {
			t.Fatal(e)
		}
	}
	for _, x := range get(saiTime + 4) {
		if x.Weight != 0 {
			t.Fatal("reused pre-maintenance evidence")
		}
	}
	if x := get(saiTime + 2)["motion"]; x.Quality != "paused" {
		t.Fatal(x)
	}
}

func TestSAIDisconnectionAndCapabilities(t *testing.T) {
	a := lab(t)
	put(t, a.db, laboratoryMotion(t)...)
	put(t, a.db, laboratoryEnv(t, constantADC(2265), constantADC(2000))...)
	put(t, a.db, fixture(t, "ios_status"))
	if _, err := a.db.writer.Exec(`UPDATE nodes SET meta='{"capabilities":{"soil_moisture":false}}' WHERE node='duo-s-01'`); err != nil {
		t.Fatal(err)
	}
	r := snapshotScores(t, a, saiTime)["lab-01"]
	if r.Nodes[0].Features["S"].Quality != "unsupported" || r.Nodes[1].Features["V"].Quality != "disconnected" || r.Weight != .10 {
		t.Fatal(r)
	}
}
