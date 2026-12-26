package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slopewatch/internal/calibration"
	"strings"
	"testing"
	"time"
)

// The v1 schema allowed a confirmed action with an empty count. Values
// below are constructed, not a capture of a deployed sensor.
func rainFixture(t *testing.T, a *app, base int64) *analysisFixture {
	t.Helper()
	in := runStart("EXP-05A")
	in.Start.Name = "Synthetic plate response"
	in.Start.Nodes = []string{duo}
	in.Start.Notes = "Synthetic laboratory example. The counts were left blank."
	var err error
	a.profiles, err = calibration.Load("deploy/calibration.example.json")
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.recordExperiment(t.Context(), 0, in, base)
	if err != nil {
		t.Fatal(err)
	}
	f := &analysisFixture{t, a, out.ID, 1}
	f.sql(`UPDATE experiments SET data=json_set(data,'$.parameters',json('{}'),'$.plan.version',1,'$.context.warning_state','NORMAL') WHERE id=?`, f.id)
	starts := []int64{0, 30000, 115000, 170000, 250000, 355000}
	counts := []int{3, 12, 5, 10, 5, 7}
	event := func(offset int64, action string, step int) {
		e := runEvent(f.rev, action, step)
		e.Request = "rain-" + e.Request
		if _, err := a.recordExperiment(t.Context(), f.id, e, base+offset); err != nil {
			t.Fatal(err)
		}
		f.rev++
	}
	for i, start := range starts {
		event(start, "confirm", i+1)
		event(start+int64(counts[i])*5000, "advance", i+1)
	}
	event(392540, "finish", 0)
	f.sql(`INSERT OR IGNORE INTO nodes(node,source,site) VALUES('duo-s-01','gateway','lab-01')`)
	tx, err := a.db.writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	insert := func(kind string, tick, delay int64, data string) {
		if _, err = tx.Exec(`INSERT INTO readings(node,kind,session,stamp,basis,at,seen,suspect,data)
 VALUES('duo-s-01',?,'synthetic-plate',?,'received_at',?,?,0,?)`, kind, iso(base+tick), base+tick, base+tick+delay, data); err != nil {
			t.Fatal(err)
		}
	}
	for i := -6; i < 79; i++ {
		adc := 4050 + i%5
		switch {
		case i >= 71:
			adc = 4060 + i%4
		case i >= 50:
			adc = 1930 + 3*(i%6)
		case i >= 34:
			adc = 2490 + 5*(i%6)
		case i >= 23:
			adc = 2610 + 10*(i%5)
		case i >= 18:
			adc = 3060
		case i >= 6:
			adc = []int{4050, 4000, 3700, 3330, 3100, 3090, 3070, 3060, 3050, 3040, 3030, 3020}[i-6]
		case i >= 0 && i < 3:
			adc = []int{3910, 4050, 4070}[i]
		}
		tick := 1528 + 5000*int64(i)
		if i == 76 {
			tick--
		}
		insert("ENV", tick, 256, fmt.Sprintf(`{"rain_raw":%d}`, adc))
	}
	for i := 0; i < 392; i++ {
		insert("MOT", int64(i)*1000+100, 143, `{"valid":true,"peak_g":0.001,"rms_g":0.001,"roll_deg":0,"pitch_deg":0}`)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return f
}
func TestRainLegacyReport(t *testing.T) {
	a := lab(t)
	f := rainFixture(t, a, saiTime)
	r := f.report()
	if r.Run.Plan.Version != 1 || r.Run.Parameters.Settle != nil || r.Observations != 471 || len(r.Plate) != 6 || r.Run.Steps[1].Value != nil || r.Run.Steps[1].ObserveFrom != saiTime+30000 {
		t.Fatal(r.Run, r.Observations, r.Plate)
	}
	for i, n := range []int{3, 12, 5, 10, 5, 7} {
		m := findResult(t, r, duo, "Rain", "step", i+1)
		if m.Count != n || m.Reference != nil || i == 1 && *m.SD < 300 {
			t.Fatal(m)
		}
	}
	if r.Plate[1].Final != "Dry" || r.Plate[2].Final != "Wet" || r.Plate[3].Before != "Wet" || len(r.Plate[3].Changes) != 0 || len(r.Plate[4].Changes) != 0 {
		t.Fatal(r.Plate)
	}
	dry := r.Plate[5]
	if dry.Final != "Dry" || *dry.Wet != 1528 || *dry.Dry != 26527 || len(dry.Changes) != 1 || dry.Changes[0].From != "Wet" || dry.Changes[0].SinceAction != 26527 {
		t.Fatal(dry)
	}
	r.present("Asia/Ho_Chi_Minh")
	r.Generated = r.Cutoff.Add(time.Second)
	var buf bytes.Buffer
	r.markdown(&buf)
	md := buf.String()
	for _, text := range []string{"0 drops", "1 drop", "3 drops", "Mostly wet plate", "Drying or reset", "Action only", "Asia/Ho_Chi_Minh", "Already wet", "24.999", "Finished observation · One droplet", "Wet → Dry", "1.528", "26.527"} {
		if !strings.Contains(md, text) {
			t.Errorf("missing %s", text)
		}
	}
	for _, text := range []string{"1 drops", "MAE", "RMSE", "Angle", "Bias", "wet = 1", "0.000 events", "regression", "peak acceleration", "0.000 wet"} {
		if strings.Contains(md, text) {
			t.Errorf("unexpected %s", text)
		}
	}
	path := filepath.Join("testdata", "synthetic-experiment", "plate-report.md")
	if os.Getenv("SW_UPDATE_ANALYSIS_EXAMPLES") == "1" {
		if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil || strings.ReplaceAll(string(want), "\r\n", "\n") != md {
		t.Fatal("plate example differs", err)
	}
}
func TestEnvironmentalTimers(t *testing.T) {
	for _, kind := range []string{"EXP-05A", "EXP-05B"} {
		a := lab(t)
		in := runStart(kind)
		out, err := a.recordExperiment(t.Context(), 0, in, saiTime)
		if err != nil {
			t.Fatal(err)
		}
		f := &analysisFixture{t, a, out.ID, 1}
		settle, observe, unit := int64(15), int64(60), "drops"
		if kind == "EXP-05B" {
			settle, observe, unit = 60, 120, "mL"
		}
		e := runEvent(1, "confirm", 1)
		e.Event.Value, e.Event.Unit = numeric(0), unit
		if kind == "EXP-05A" {
			e.Event.AppliedTarget = true
		}
		if _, err = a.recordExperiment(t.Context(), f.id, e, saiTime+1000); err != nil {
			t.Fatal(err)
		}
		f.rev++
		x := runRead(t, a, f.id)
		step := x.Steps[0]
		if step.ObserveFrom != saiTime+1000+settle*1000 || step.ObserveUntil != step.ObserveFrom+observe*1000 || step.Value == nil || *step.Value != 0 {
			t.Fatal(step)
		}
		f.action(2000, "extend", "", 1, nil, "")
		if runRead(t, a, f.id).Steps[0].ObserveUntil != step.ObserveUntil+60000 {
			t.Fatal("lost extension")
		}
		f.action((settle+11)*1000, "advance", "", 1, nil, "")
		f.action((settle+12)*1000, "confirm", "", 2, numeric(1), unit)
		f.action((settle+13)*1000, "abort", "", 0, nil, "")
		for i := int64(0); i < settle+11; i += 5 {
			f.add(duo, "ENV", i*1000+1000, 150, `{"rain_raw":2000,"soil_raw":2500}`)
		}
		var data bytes.Buffer
		r, err := a.analyze(t.Context(), f.id, saiTime+day, &observationsCSV{w: csv.NewWriter(&data)})
		if err != nil {
			t.Fatal(err)
		}
		field := "Soil raw"
		if kind == "EXP-05A" {
			field = "Rain"
			if *r.Plate[0].Wet != 5000 || !strings.Contains(data.String(), "suggested quantity applied") || !r.Run.Steps[0].AppliedTarget {
				t.Fatal(r.Plate, r.Run.Steps)
			}
		}
		rawPreserved := false
		for _, line := range r.Traces {
			if line.Field == field && line.Points[0].At == saiTime+1000 {
				rawPreserved = true
			}
		}
		first := findResult(t, r, duo, field, "step", 1)
		if first.Count != 2 || first.Excluded["settling"] != int(settle/5) || findResult(t, r, duo, field, "step", 2).Mean != nil || !strings.Contains(data.String(), ",settling,") || !rawPreserved {
			t.Fatal("settling exclusion failed", kind, rawPreserved)
		}
	}
}
func TestAnalysisCutoffDownloads(t *testing.T) {
	a := lab(t)
	f := rainFixture(t, a, saiTime)
	cut := saiTime + day
	base := "experiments/1/analysis?timezone=Asia%2FHo_Chi_Minh&cutoff=" + url.QueryEscape(iso(cut))
	get := func(path string) analysis {
		var r analysis
		if err := json.Unmarshal([]byte(request(t, a, path, 200)), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := get(base)
	if r.View.Zone != "Asia/Ho_Chi_Minh" || r.Dataset == "" {
		t.Fatal(r.View.Zone, r.Dataset)
	}
	f.add(duo, "ENV", 500, day+10, `{"rain_raw":4060}`)
	frozen := base + "&dataset=" + r.Dataset
	for _, format := range []string{"report.md", "observations.csv", "results.csv", "analysis.json"} {
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/"+frozen+"&format="+format, nil))
		if w.Code != 200 || w.Header().Get("X-Slopewatch-Dataset") != r.Dataset || w.Header().Get("X-Slopewatch-Count") != "471" {
			t.Fatal(format, w.Code, w.Body.String()[:min(120, w.Body.Len())])
		}
		if format == "report.md" && !strings.Contains(w.Body.String(), "Asia/Ho_Chi_Minh") {
			t.Fatal("timezone")
		}
		if strings.HasSuffix(format, ".csv") && !strings.Contains(w.Body.String(), "Drying or reset") {
			t.Fatal("missing condition")
		}
	}
	if later := get("experiments/1/analysis?cutoff=" + iso(cut+5000)); later.Observations != 472 || later.Dataset == r.Dataset {
		t.Fatal(later.Observations)
	}
	f.sql("DELETE FROM readings WHERE node=? AND at=?", duo, saiTime+1528)
	request(t, a, frozen+"&format=observations.csv", 409)
	request(t, a, base+"&format=report.md&dataset=wrong", 409)
	request(t, a, "experiments/1/analysis?timezone=Local", 400)
	request(t, a, "experiments/1/analysis?cutoff=bad", 400)
}
func TestReportViews(t *testing.T) {
	for _, tc := range []struct{ kind, title string }{
		{"EXP-01", "Stationary inclination"}, {"EXP-02", "Inclination by position"}, {"EXP-03", "Individual actions"}, {"EXP-04", "Progression"}, {"EXP-05A", "Rain plate response"}, {"EXP-05B", "Soil response"}, {"EXP-06", "Actions and recorded site response"}, {"EXP-07", "Interruptions and site observations"}, {"CUSTOM", "Recorded measurements and actions"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			a := lab(t)
			laboratoryBaseline(t, a, "lab-01", saiTime-1)
			f := startAnalysis(t, a, tc.kind)
			switch tc.kind {
			case "EXP-02", "EXP-04":
				f.action(0, "confirm", "", 1, numeric(0), "deg")
				f.action(15000, "advance", "", 1, nil, "")
				f.action(16000, "confirm", "", 2, numeric(0), "deg")
				if tc.kind == "EXP-04" {
					f.action(24000, "advance", "", 2, nil, "")
					f.action(25000, "confirm", "", 3, numeric(2), "deg")
					f.mot(phone, 20000, 0)
				}
			case "EXP-05A":
				f.action(0, "confirm", "", 1, numeric(0), "drops")
			case "EXP-05B":
				f.action(0, "confirm", "", 1, numeric(0), "mL")
			case "EXP-03", "EXP-06":
				f.action(0, "marker", "Transient impact", 0, nil, "")
			case "EXP-07":
				f.action(2000, "marker", "Stop collector", 0, nil, "")
				f.action(6000, "marker", "Restart collector", 0, nil, "")
			case "CUSTOM":
				f.action(0, "marker", "Independent mass", 0, numeric(0), "kg")
			}
			f.mot(phone, 1000, 0)
			f.mot(phone, 12000, 0)
			f.mot(phone, 27000, 0)
			f.add(duo, "ENV", 500, 12, `{"rain_raw":3920,"soil_raw":2100}`)
			f.action(30000, "abort", "", 0, nil, "")
			r := f.report()
			var body bytes.Buffer
			r.markdown(&body)
			s := body.String()
			if !strings.Contains(s, tc.title) || strings.Contains(s, "0.000 events") || strings.Contains(s, "wet = 1") {
				t.Fatal(s)
			}
			if tc.kind != "EXP-02" && tc.kind != "EXP-04" && strings.Contains(s, "RMSE") {
				t.Fatal("unrelated reference errors")
			}
			if tc.kind == "EXP-02" && !strings.Contains(s, "repeated 0°") {
				t.Fatal("missing repeatability")
			}
			if tc.kind == "CUSTOM" && !strings.Contains(s, "Independent mass · 0 kg") {
				t.Fatal(s)
			}
		})
	}
}

func TestAnalysisPlateContinuity(t *testing.T) {
	s := runStream{report: streamReport{Period: 5000}}
	for _, tc := range []struct {
		previous plateSample
		before   string
		changes  int
	}{
		{plateSample{10000, "Dry", "a", "g"}, "Dry", 1},
		{plateSample{10000, "Wet", "a", "g"}, "Wet", 0},
		{plateSample{10000, "Unknown", "a", "g"}, "Unknown", 0},
		{plateSample{10000, "Dry", "a", "h"}, "Unknown", 0},
		{plateSample{10000, "Dry", "b", "g"}, "Unknown", 0},
		{plateSample{5000, "Dry", "a", "g"}, "Unknown", 0},
	} {
		s.plateHistory = []plateSample{tc.previous, {15000, "Wet", "a", "g"}, {20000, "Dry", "a", "g"}}
		p := s.plateWindow(11000, 20000)
		if p.Before != tc.before || p.Final != "Wet" || p.Dry != nil || p.Wet == nil || *p.Wet != 4000 || len(p.Changes) != tc.changes {
			t.Fatal(tc, p)
		}
	}
	if s.plateWindow(11000, 30000).Final != "Unknown" || s.plateWindow(11000, 15000).Final != "Unavailable" {
		t.Fatal("missing or stale final state")
	}
}

func TestAnalysisCombinedCarriedWet(t *testing.T) {
	a := lab(t)
	var err error
	a.profiles, err = calibration.Load("deploy/calibration.example.json")
	if err != nil {
		t.Fatal(err)
	}
	f := startAnalysis(t, a, "EXP-06")
	f.action(10000, "marker", "Wet rain plate", 0, nil, "")
	f.action(20000, "finish", "", 0, nil, "")
	for i := int64(0); i < 4; i++ {
		f.add(duo, "ENV", i*5000+500, 100, `{"rain_raw":2000}`)
	}
	r := f.report()
	if len(r.Trials) != 1 || len(r.Trials[0].Matches) != 1 {
		t.Fatal(r.Trials)
	}
	m := r.Trials[0].Matches[0]
	if m.ResponseMS != nil || m.Note != "Already wet before marker" {
		t.Fatal(m)
	}
}

func TestAnalysisPlateReferencesAndClock(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05A")
	for _, v := range []*float64{nil, numeric(1)} {
		e := runEvent(1, "confirm", 1)
		e.Event.Value = v
		if v != nil {
			e.Event.Unit = "drops"
		}
		e.Event.AppliedTarget = true
		if _, err := f.a.recordExperiment(t.Context(), f.id, e, saiTime); err == nil {
			t.Fatal("accepted a missing or mismatched suggestion")
		}
	}
	f.action(0, "confirm", "", 1, numeric(0), "drops")
	f.action(5000, "extend", "", 1, nil, "")
	f.action(65000, "advance", "", 1, nil, "")
	f.action(66000, "skip", "", 2, nil, "")
	f.action(67000, "abort", "", 0, nil, "")
	r := f.report()
	if r.Run.referenceBasis(1) != "entered value" || !strings.Contains(r.View.Actions[1], "entered 0 drops") || !strings.Contains(r.View.Actions[3], "ended early") || !strings.Contains(r.View.Actions[4], "Skipped · One droplet") {
		t.Fatal(r.View.Actions)
	}
	r.Run.Started = time.Date(2026, 12, 18, 16, 59, 59, 0, time.UTC).UnixMilli()
	end := r.Run.Started + 2000
	r.Run.Ended = &end
	_, stamp := displayClock("Asia/Ho_Chi_Minh", r.Run)
	if stamp(r.Run.Started) != "2026-12-18 23:59:59.000" || stamp(end) != "2026-12-19 00:00:01.000" {
		t.Fatal(stamp(end))
	}
	if fixedText(numeric(-0.0001), 1) != "0.0" || metricText(indicator{Unit: "events", Value: numeric(1)}) != "1 event" {
		t.Fatal("human formatting")
	}
}

func TestAnalysisUnsupportedPlate(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05A")
	f.sql(`UPDATE experiments SET data=json_set(data,'$.context.participants[0].capabilities',json('{"surface_wetness":false}')) WHERE id=?`, f.id)
	f.action(0, "confirm", "", 1, nil, "")
	f.action(30000, "finish", "", 0, nil, "")
	r := f.report()
	var b bytes.Buffer
	r.markdown(&b)
	node := r.Run.Context.Participants[0].ID
	if !strings.Contains(b.String(), node+" · Rain unsupported at start.") || len(r.Plate) > 0 || len(r.View.Primary) > 0 {
		t.Fatal(b.String())
	}
}
