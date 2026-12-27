package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"slopewatch/internal/calibration"
)

func TestCalibrationRange(t *testing.T) {
	a := lab(t)
	profile := a.profiles.At(duo, "soil", saiTime)
	for _, tc := range []struct {
		adc     float64
		status  string
		clamped bool
	}{
		{2600, "within_range", false}, {3260, "at_dry_reference", false}, {1270, "at_wet_reference", false},
		{1189.2, "beyond_wet_reference", true}, {3400, "beyond_dry_reference", true}, {-1, "invalid_input", false},
	} {
		d := profile.SoilRange(tc.adc)
		if d.Input != tc.adc || d.Status != tc.status || d.Clamped != tc.clamped {
			t.Fatal(tc, d)
		}
	}
	if profile.RelativeSoil(1189) != 100 || profile.RelativeSoil(3400) != 0 {
		t.Fatal("unbounded relative result")
	}
	reversed := *profile
	reversed.Wet, reversed.Dry = profile.Dry, profile.Wet
	for _, p := range []*calibration.Profile{nil, {}, &reversed} {
		if d := p.SoilRange(2400); d.Status != "calibration_unavailable" || d.Clamped {
			t.Fatal(d)
		}
	}
}

func TestSoilHistoricalReferencesAndEvidence(t *testing.T) {
	a := soilLab(t)
	base := now() - 45000
	first := a.profiles.At("bench-b", "soil", base)
	next := *first
	wet := 1100
	next.Wet = &wet
	next.Effective = time.UnixMilli(base + 25000)
	next.Version++
	a.profiles["bench-b"]["soil"] = append(a.profiles["bench-b"]["soil"], &next)
	var rows []soilReading
	adc := 1189
	for i := range 10 {
		put(t, a.db, soilPacket(t, base, i, adc))
		at := base + int64(i)*5000
		rows = append(rows, soilReading{at: at, seen: at + 100, tick: at, raw: &adc})
	}
	b, err := a.soilHistory(t.Context(), "bench-b", "soil_raw", base, base+50000, day, true)
	if err != nil {
		t.Fatal(err)
	}
	if b[0].Soil.Wet != 1270 || b[0].Version != 1 || b[0].Pairs[0].RawRange != "beyond_wet_reference" || !b[0].Outside {
		t.Fatal(b)
	}
	last := b[len(b)-1]
	if last.Soil.Wet != 1100 || last.Version != 2 || last.Pairs[len(last.Pairs)-1].FilteredRange != "within_range" || last.Outside {
		t.Fatal(last)
	}
	if s := latestSoil(t, a); s.Range == nil || s.Range.Status != "within_range" || s.RawRange != "within_range" {
		t.Fatal(s)
	}
	f := a.scoring.soilEvidence(rows, first, a.intervals["bench-b"].soilFilter(true, 0), base+46000)
	if f.Range == nil || !f.Range.Clamped || f.Range.Status != "beyond_wet_reference" || !f.Parts["level"].Available || f.Contribution == nil {
		t.Fatal(f)
	}
	nearAnalysis(t, f.Value, 100)
}

func (f *analysisFixture) soilAt(ms int64, adc int) {
	f.add(duo, "ENV", ms, 100, fmt.Sprintf(`{"soil_raw":%d}`, adc))
}
func (f *analysisFixture) confirmWithSource(offset int64, step int, v *float64, unit, source string) {
	f.t.Helper()
	in := runEvent(f.rev, "confirm", step)
	in.Event.Value, in.Event.Unit, in.Event.Provenance = v, unit, source
	out, err := f.a.recordExperiment(f.t.Context(), f.id, in, saiTime+offset)
	if err != nil {
		f.t.Fatal(err)
	}
	f.rev = out.Revision
}
func findIndicator(t *testing.T, a *analysis, step int, name string) indicator {
	t.Helper()
	for _, m := range a.Indicators {
		if m.Step == step && m.Name == name {
			return m
		}
	}
	t.Fatal("missing", step, name)
	return indicator{}
}

func TestAnalysisSoilPowerInterruption(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05B")
	f.confirmWithSource(0, 1, numeric(0), "mL", "measured")
	f.action(30000, "advance", "", 1, nil, "")
	f.confirmWithSource(30000, 2, numeric(50), "mL", "estimated")
	for i := range 12 {
		f.action(31000+int64(i)*60000, "extend", "", 2, nil, "")
	}
	f.action(870000, "finish", "", 0, nil, "")
	for i := -4; i < 6; i++ {
		f.soilAt(int64(i)*5000, 2700)
	}
	// Two continuous groups of 20 and 23, with a restart in between.
	for i := range 168 {
		if i < 20 {
			f.soilAt(30000+int64(i)*5000, 2700)
		}
		if i >= 145 {
			f.soilAt(30000+int64(i)*5000, 1189)
		}
	}
	f.sql("UPDATE readings SET session='second' WHERE at>=?", saiTime+755000)
	a := f.report()
	first := findResult(t, a, duo, "Soil raw", "step", 1)
	if first.Observation.Interrupted || first.Observation.Expected != 6 || first.Provenance != "measured" || *first.Reference != 0 {
		t.Fatal(first)
	}
	row := findResult(t, a, duo, "Soil raw", "step", 2)
	o := row.Observation
	if row.Count != 43 || row.Mean == nil || row.Provenance != "estimated" || !o.Interrupted || o.Expected != 168 || o.Included != 43 || o.Duration != 840000 || o.Segments != 2 || o.Gaps != 1 || o.Longest != 630000 || o.Warmups != 1 || o.WarmSamples != 4 {
		t.Fatal(row, *o)
	}
	nearAnalysis(t, o.Coverage, 100.*43/168)
	c := o.Range
	if c == nil || c.Revision != 1 || !c.Provisional || c.Eligible != 39 || c.Within != 20 || c.BeyondWet != 19 || c.BeyondDry != 0 {
		t.Fatal(c)
	}
	nearAnalysis(t, c.Clamped, 100.*19/39)
	if m := findIndicator(t, a, 2, "Half-response delay"); m.Value != nil || !strings.Contains(m.Note, "gap") {
		t.Fatal(m)
	}
	if findIndicator(t, a, 2, "Relative soil trend").Value != nil {
		t.Fatal("trend crossed a gap")
	}
	var md bytes.Buffer
	a.markdown(&md)
	for _, want := range []string{"Interrupted · 25.6%", "Mixed", "Beyond wet reference", "Indeterminate", "48.7% clamped"} {
		if !strings.Contains(md.String(), want) {
			t.Fatal("missing", want, o.label())
		}
	}
	for _, format := range []string{"results.csv", "observations.csv", "analysis.json"} {
		body := request(t, f.a, "experiments/1/analysis?format="+format, 200)
		if format == "analysis.json" {
			if !json.Valid([]byte(body)) || !strings.Contains(body, `"beyond_wet": 19`) {
				t.Fatal("missing range summary")
			}
			continue
		}
		if _, err := csv.NewReader(strings.NewReader(body)).ReadAll(); err != nil {
			t.Fatal(err)
		}
		if format == "observations.csv" && !strings.Contains(body, "beyond_wet_reference,beyond_wet_reference,true,1,true,3260,1270") {
			t.Fatal("observation diagnostics")
		}
		if format == "results.csv" && !strings.Contains(body, "840000,168,630000,1,2,true,1,4,1,true,3260,1270,39,0,0,20,0,19") {
			t.Fatal("interval diagnostics")
		}
	}
}

func TestAnalysisSoilDelayAndVariation(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05B")
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(30000, "advance", "", 1, nil, "")
	f.action(30000, "confirm", "", 2, numeric(10), "mL")
	f.action(90000, "advance", "", 2, nil, "")
	f.confirmWithSource(90000, 3, nil, "", "unknown")
	f.action(150000, "finish", "", 0, nil, "")
	for i := -4; i < 6; i++ {
		f.soilAt(int64(i)*5000, 3000)
	}
	for i, v := range []int{2000, 3000, 2000, 3000, 2000, 2000, 2000, 2000, 2000, 2000, 2000, 2000} {
		f.soilAt(30000+int64(i)*5000, v)
	}
	// A changing input that settles early in the paired comparison window.
	for i := range 12 {
		v := 1800
		if i < 5 {
			v = 2000
		}
		f.soilAt(90000+int64(i)*5000, v)
	}
	a := f.report()
	nearAnalysis(t, findIndicator(t, a, 2, "Half-response delay").Value, 0)
	if a.metricValue(duo, 2, "Half-response delay") != "Same sampling interval" {
		t.Fatal(a.Indicators)
	}
	if findIndicator(t, a, 3, "Half-response delay").Value != nil {
		t.Fatal("unknown quantity compared")
	}
	if m := findIndicator(t, a, 3, "SD reduction"); m.Value == nil || *m.Value >= 0 {
		t.Fatal(m)
	}
	r := findResult(t, a, duo, "Soil filtered", "step", 3)
	if r.Mean == nil || r.Reference != nil || r.Provenance != "unknown" {
		t.Fatal(r)
	}
	// Lose just the action boundary. Neither plateau mean can date the crossing.
	f.sql("DELETE FROM readings WHERE at BETWEEN ? AND ?", saiTime+25000, saiTime+35000)
	if findIndicator(t, f.report(), 2, "Half-response delay").Value != nil {
		t.Fatal("crossing through an outage")
	}
}

func TestExperimentMeasurementSourcesAndClarification(t *testing.T) {
	a := lab(t)
	for _, src := range []string{"unknown", "not_applicable", "estimated", "measured", ""} {
		in := runStart("EXP-05B")
		p := &in.Start.Parameters
		p.MassSource = src
		p.DepthSource = "estimated"
		p.Depth = numeric(40)
		p.InitialMoisture = "Unknown"
		if src == "measured" || src == "estimated" || src == "" {
			p.Mass = numeric(500)
		}
		if _, err := a.newExperiment(*in.Start, saiTime); err != nil {
			t.Fatal(src, err)
		}
		if src != "" {
			if p.Mass == nil {
				p.Mass = numeric(0)
			} else {
				p.Mass = nil
			}
			if _, err := a.newExperiment(*in.Start, saiTime); err == nil {
				t.Fatal("accepted conflicting source", src)
			}
		}
	}
	in := runStart("EXP-05B")
	in.Start.Parameters.Mass = numeric(500)
	out, err := a.recordExperiment(t.Context(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, a, out.ID, 1}
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(120000, "finish", "", 0, nil, "")
	data := func() string {
		var raw string
		if err := a.db.reader.QueryRow("SELECT data FROM experiments WHERE id=?", f.id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := data()
	note := runEvent(f.rev, "retrospective", 0)
	note.Event.Notes = "The mass was an estimate."
	note.Event.Value = numeric(100)
	if _, err = a.recordExperiment(t.Context(), f.id, note, saiTime+130000); err == nil {
		t.Fatal("edited a closed reference")
	}
	note.Event.Value = nil
	for range 2 {
		rec, err := a.recordExperiment(t.Context(), f.id, note, saiTime+130000)
		if err != nil || rec.Revision != 4 {
			t.Fatal(rec, err)
		}
	}
	r := f.report()
	if data() != before || *r.Run.Ended != saiTime+120000 || len(r.Actions) != 4 || r.Actions[3].At != saiTime+130000 || r.Actions[3].Type != "clarification" || r.Run.source(r.Run.Steps[0]) != "unspecified" {
		t.Fatal(r.Actions)
	}
	for _, format := range []string{"report.md", "results.csv", "analysis.json"} {
		body := request(t, a, "experiments/1/analysis?format="+format, 200)
		if !strings.Contains(body, "Retrospective clarification") && !strings.Contains(body, "clarification") || !strings.Contains(body, note.Event.Notes) || !strings.Contains(body, "500 g (source unspecified)") {
			t.Fatal(format)
		}
	}
}

func TestAnalysisReferenceGroups(t *testing.T) {
	a := lab(t)
	laboratoryBaseline(t, a, "lab-01", saiTime-1)
	in := runStart("EXP-04")
	in.Start.Parameters.LengthSource = "unknown"
	out, err := a.recordExperiment(t.Context(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, a, out.ID, 1}
	bad := runEvent(1, "confirm", 1)
	bad.Event.Value, bad.Event.Unit = numeric(5), "mm"
	if _, err = a.recordExperiment(t.Context(), out.ID, bad, saiTime); err == nil {
		t.Fatal("height without pivot")
	}
	for i, src := range []string{"measured", "estimated", "unknown", ""} {
		at := int64(i) * 60000
		if src == "unknown" {
			f.confirmWithSource(at, i+1, nil, "", src)
		} else {
			f.confirmWithSource(at, i+1, numeric(0), "deg", src)
		}
		f.mot(phone, at+1000, float64(i+1))
		f.action(at+5000, "advance", "", i+1, nil, "")
	}
	f.action(200000, "finish", "", 0, nil, "")
	r := f.report()
	missing := findResult(t, r, phone, "Inclination", "step", 3)
	if missing.Reference != nil || missing.MAE != nil || missing.RMSE != nil || missing.Mean == nil || missing.Provenance != "unknown" {
		t.Fatal(missing)
	}
	groups := map[string]float64{"measured": 1, "estimated": 2, "unspecified": 4}
	for _, row := range r.Results {
		if row.Basis == "equal steps" && row.Node == phone {
			if row.Count != 1 {
				t.Fatal(row)
			}
			nearAnalysis(t, row.RMSE, groups[row.Provenance])
			delete(groups, row.Provenance)
		}
	}
	if len(groups) > 0 {
		t.Fatal(groups)
	}
	nearAnalysis(t, findIndicator(t, r, 0, "Measured slope").Value, 1)
}

func TestAnalysisCapabilitiesAndExpiry(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05B")
	caps := func(id, key string, enabled bool) {
		x := runRead(t, f.a, f.id)
		for i, n := range x.Context.Participants {
			if n.ID == id {
				f.sql(`UPDATE experiments SET data=json_set(data,?,json(?)) WHERE id=?`, fmt.Sprintf("$.context.participants[%d].capabilities", i), encode(map[string]bool{key: enabled}), f.id)
				return
			}
		}
		t.Fatal(id)
	}
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(30000, "finish", "", 0, nil, "")
	notes := func(a *analysis) string { return strings.Join(a.Limitations, " ") }
	if !strings.Contains(notes(f.report()), phone+" · Soil raw · Capability metadata unavailable") {
		t.Fatal(notes(f.report()))
	}
	caps(phone, "pressure", true)
	caps(duo, "soil_moisture", true)
	f.add(phone, "ENV", 5000, 0, `{"pressure_hpa":1000}`)
	r := f.report()
	if strings.Contains(notes(r), phone+" · Soil") || !strings.Contains(notes(r), duo+" · Soil raw · Configured or supported") {
		t.Fatal(notes(r))
	}
	expired, err := f.a.analyze(t.Context(), f.id, saiTime+365*day, nil)
	if err != nil || !strings.Contains(notes(expired), "Outside retention") {
		t.Fatal(err, notes(expired))
	}
	caps(phone, "soil_moisture", false)
	f.add(duo, "ENV", 5000, 0, `{"soil_raw":null}`)
	r = f.report()
	if !strings.Contains(notes(r), phone+" · Soil raw unsupported") || !strings.Contains(notes(r), "No eligible observations") || findResult(t, r, duo, "Soil raw", "step", 1).Excluded["invalid"] != 1 {
		t.Fatal(notes(r))
	}
	f.soilAt(10000, 1280)
	r = f.report()
	if findResult(t, r, duo, "Soil raw", "step", 1).Count != 1 || r.Observations != 3 {
		t.Fatal(r.Results)
	}
	for _, v := range r.Results {
		if v.Node == phone && strings.Contains(v.Field, "Soil") {
			t.Fatal(v)
		}
	}
}

func TestAnalysisInitialWarningState(t *testing.T) {
	f := startAnalysis(t, lab(t), "CUSTOM")
	f.action(10000, "finish", "", 0, nil, "")
	f.sql("INSERT INTO warning_policies VALUES('archived','{}')")
	f.sql(`INSERT INTO warning_samples VALUES('lab-01',?,?,NULL,20,0.7,'degraded','available','archived')`, saiTime/5000, saiTime+100)
	if w := f.report().Warnings; w.Initial != "Unknown" || w.Final != "Unknown" || w.Origin != "unavailable" {
		t.Fatal(w)
	}
	transition := func(at int64, from, to string) {
		f.sql(`INSERT INTO warning_events(site,at,kind,policy,detail) VALUES('lab-01',?,'transition','archived',json_object('previous_state',?,'state',?))`, saiTime+at, from, to)
	}
	transition(-1, "WARNING", "CRITICAL")
	w := f.report().Warnings
	if w.Initial != "CRITICAL" || w.Origin != "earlier decision" || w.Highest != "CRITICAL" || w.Final != w.Initial || w.Transitions != 0 || w.HighestNew != "" || !strings.Contains(w.summary(), "already active") {
		t.Fatal(w)
	}
	transition(5000, "CRITICAL", "WARNING")
	w = f.report().Warnings
	if w.Highest != "CRITICAL" || w.HighestNew != "WARNING" || w.Final != "WARNING" || w.Transitions != 1 || w.StateMS["CRITICAL"] != 5000 {
		t.Fatal(w)
	}
}

func TestAnalysisInitialRetainedWarning(t *testing.T) {
	rig := buildRig(t, "ios_motion", saiTime)
	rig.series(-63, 0, 5.1)
	rig.at(0)
	for i := 1; i <= 10; i++ {
		rig.tick(i, 5.1)
	}
	if v := rig.at(140000); v.State != "CRITICAL" || v.Supported {
		t.Fatal(v.warningDecision)
	}
	out, err := rig.a.recordExperiment(t.Context(), 0, runStart("EXP-06"), saiTime+140100)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, rig.a, out.ID, 1}
	f.action(150000, "finish", "", 0, nil, "")
	w := f.report().Warnings
	if w.Retained == nil || !*w.Retained || w.Initial != "CRITICAL" || w.Transitions != 0 || !strings.Contains(w.summary(), "retained without current support") {
		t.Fatal(w)
	}
}

func TestAnalysisReferenceQualitative(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05A")
	f.confirmWithSource(0, 1, nil, "", "unknown")
	f.action(15000, "advance", "", 1, nil, "")
	f.confirmWithSource(15000, 2, nil, "", "unknown")
	f.action(30000, "finish", "", 0, nil, "")
	f.add(duo, "ENV", 1000, 50, `{"rain_raw":3900}`)
	f.add(duo, "ENV", 16000, 50, `{"rain_raw":3100}`)
	a := f.report()
	if a.Run.condition(1) != "Dry plate" || strings.Contains(a.Run.condition(2), "One droplet") || findResult(t, a, duo, "Rain", "step", 2).Reference != nil {
		t.Fatal(a.View)
	}
}

func TestAnalysisReferenceGapDuringSettling(t *testing.T) {
	a := lab(t)
	in := runStart("EXP-05B")
	settle := 400
	in.Start.Parameters.Settle = &settle
	out, err := a.recordExperiment(t.Context(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, a, out.ID, 1}
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(430000, "advance", "", 1, nil, "")
	f.action(430000, "confirm", "", 2, numeric(10), "mL")
	f.action(860000, "finish", "", 0, nil, "")
	for i := 380000; i < 860000; i += 5000 {
		if i < 440000 {
			f.soilAt(int64(i), 2800)
		}
		if i >= 800000 {
			f.soilAt(int64(i), 1200)
		}
	}
	r := f.report()
	for step := 1; step <= 2; step++ {
		row := findResult(t, r, duo, "Soil raw", "step", step)
		if row.Observation.Interrupted || row.Count != 6 {
			t.Fatal(row)
		}
	}
	if m := findIndicator(t, r, 2, "Half-response delay"); m.Value != nil || !strings.Contains(m.Note, "gap") {
		t.Fatal(m)
	}
}
