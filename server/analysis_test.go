package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func nearAnalysis(t *testing.T, v *float64, want float64) {
	t.Helper()
	if v == nil || math.Abs(*v-want) > 1e-6 {
		t.Fatalf("got %s want %.9g", decimal(v), want)
	}
}
func TestAnalysisStatistics(t *testing.T) {
	vals := []float64{1.9, 2, 2.1, 2, 2}
	s := describe(vals)
	e := compareReference(vals, numeric(2)).result()
	for i, v := range []*float64{s.Mean, s.Median, s.Min, s.Max, s.Range, s.SD, e.Bias, e.MAE, e.RMSE, e.Worst, s.MAD, s.P05, s.P95} {
		nearAnalysis(t, v, []float64{2, 2, 1.9, 2.1, .2, .070711, 0, .04, .063246, .1, 0, 1.92, 2.08}[i])
	}
	nearAnalysis(t, compareReference([]float64{1, 2}, numeric(3)).result().Bias, -1.5)
	if describe(nil).Mean != nil || describe(vals[:1]).SD != nil || compareReference(vals, nil).result().RMSE != nil || variationReduction(numeric(0), numeric(1)) != nil || displayNumber(numeric(-.000001)) != "0.000" {
		t.Fatal("missing data or rounding")
	}
	nearAnalysis(t, describe([]float64{1, 1}).SD, 0)
	nearAnalysis(t, variationReduction(numeric(2), numeric(3)), -50)
	nearAnalysis(t, progression([]seriesPoint{{1, 2, false}, {30001, 3, false}, {120001, 6, false}}), 2)
	if !strings.HasPrefix(textCell(" \t=cmd"), "'") || !strings.HasPrefix(textCell("-1"), "'") || !strings.Contains(md("<b>|[x]"), "&lt;b&gt;\\|") {
		t.Fatal("unsafe cell")
	}
}

type analysisFixture struct {
	t   *testing.T
	a   *app
	id  int64
	rev int
}

func startAnalysis(t *testing.T, a *app, kind string) *analysisFixture {
	in := runStart(kind)
	if kind == "EXP-05A" || kind == "EXP-05B" {
		in.Start.Parameters.Settle = new(int)
	}
	in.Start.Name = "Synthetic | " + kind
	in.Start.Notes = "Synthetic test fixture only."
	a.inventory.Sites[0].Timezone = "Asia/Ho_Chi_Minh"
	receipt, err := a.recordExperiment(context.Background(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	return &analysisFixture{t, a, receipt.ID, 1}
}
func (f *analysisFixture) action(offset int64, typ, label string, step int, v *float64, unit string) {
	f.t.Helper()
	in := runEvent(f.rev, typ, step)
	in.Event.Label = label
	in.Event.Value = v
	in.Event.Unit = unit
	out, err := f.a.recordExperiment(context.Background(), f.id, in, saiTime+offset)
	if err != nil {
		f.t.Fatal(err)
	}
	f.rev = out.Revision
}
func (f *analysisFixture) report() *analysis {
	f.t.Helper()
	a, err := f.a.analyze(context.Background(), f.id, saiTime+day, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}
func (f *analysisFixture) sql(query string, args ...any) {
	f.t.Helper()
	if _, err := f.a.db.writer.Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}
func (f *analysisFixture) add(node, kind string, offset, delay int64, data string) {
	f.t.Helper()
	f.sql("INSERT OR IGNORE INTO nodes(node,source,site) VALUES(?,'synthetic','lab-01')", node)
	f.sql(`INSERT INTO readings(node,kind,session,seq,stamp,basis,at,seen,suspect,data)
 VALUES(?,?,'=synthetic,session','4',?,'measured_at',?,?,0,?)`, node, kind, iso(saiTime+offset), saiTime+offset, saiTime+offset+delay, data)
}
func (f *analysisFixture) mot(node string, at int64, angle float64) {
	f.add(node, "MOT", at, 80, fmt.Sprintf(`{"valid":true,"roll_deg":%g,"pitch_deg":0,"rms_g":0.001,"peak_g":0.005,"impact":false,"vibration_active":false}`, angle))
}
func findResult(t *testing.T, a *analysis, node, field, basis string, step int) measurementResult {
	t.Helper()
	for _, v := range a.Results {
		if v.Node == node && v.Field == field && v.Basis == basis && v.Step == step {
			return v
		}
	}
	t.Fatalf("missing %v %v %v %d", node, field, basis, step)
	return measurementResult{}
}

const duo = "duo-s-01"
const phone = "iphone6s-01"

func boardAnalysis(t *testing.T) *analysisFixture {
	a := lab(t)
	laboratoryBaseline(t, a, "lab-01", saiTime-1000)
	_, err := a.db.writer.Exec(`INSERT INTO baselines(node,site,installation,start,reference)
 SELECT 'duo-s-01',site,installation,start,reference FROM baselines`)
	if err != nil {
		t.Fatal(err)
	}
	f := startAnalysis(t, a, "EXP-02")
	f.action(1000, "confirm", "", 1, numeric(2), "deg")
	f.action(16000, "advance", "", 1, nil, "")
	f.action(18000, "confirm", "", 2, numeric(1), "deg")
	f.action(29000, "finish", "", 0, nil, "")
	for _, n := range []string{phone, duo} {
		f.mot(n, 0, 9)
		f.mot(n, 2000, 8)
		f.mot(n, 16000, 7)
		for i, x := range []float64{1.9, 2, 2.1, 2, 2} {
			if n == duo {
				x = 2
			}
			f.mot(n, 11000+int64(i)*1000, x)
		}
		f.mot(n, 28000, 2)
	}
	return f
}
func TestAnalysisStaticAndExports(t *testing.T) {
	f := boardAnalysis(t)
	a := f.report()
	if a.Observations != 18 || a.Completed != 2 || len(a.Traces) == 0 {
		t.Fatal(a.Observations, a.Completed)
	}
	v := findResult(t, a, phone, "Inclination", "step", 1)
	if v.Count != 5 {
		t.Fatal(v)
	}
	nearAnalysis(t, v.MAE, .04)
	nearAnalysis(t, v.RMSE, .063246)
	nearAnalysis(t, findResult(t, a, duo, "Inclination", "step", 1).MAE, 0)
	nearAnalysis(t, findResult(t, a, phone, "Inclination", "equal steps", 0).MAE, .52)
	nearAnalysis(t, findResult(t, a, phone, "Inclination", "samples", 0).MAE, .2)
	for _, format := range []string{"results.csv", "observations.csv", "analysis.json", "report.md", ""} {
		body := request(t, f.a, "experiments/1/analysis?format="+format, 200)
		if strings.Contains(body, "latitude") || strings.Contains(body, "longitude") || strings.Contains(body, "NaN") {
			t.Fatal("unexpected export content")
		}
		switch format {
		case "results.csv", "observations.csv":
			rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
			if err != nil || len(rows) < 4 {
				t.Fatal(err, len(rows))
			}
			if format == "observations.csv" && (!strings.Contains(body, "'=synthetic,session") || !strings.Contains(body, "adjustment,duo-s-01,MOT") || !strings.Contains(body, "settling,") || !strings.Contains(body, "observation,")) {
				t.Fatal(body[:800])
			}
		case "analysis.json":
			if !json.Valid([]byte(body)) || !strings.Contains(body, iso(saiTime)) || !strings.Contains(body, `"schema_version": 1`) || !strings.Contains(body, `"live_eligible": null`) {
				t.Fatal(body[:400])
			}
		case "report.md":
			if !strings.Contains(body, "Asia/Ho_Chi_Minh") || !strings.Contains(body, "Synthetic \\| EXP-02") {
				t.Fatal(body)
			}
		case "":
			if !json.Valid([]byte(body)) {
				t.Fatal("invalid dashboard JSON")
			}
		}
	}
	if f.report().Observations != 18 || runRead(t, f.a, 1).Revision != 5 {
		t.Fatal("report changed source records")
	}
	request(t, f.a, "experiments/1/analysis?format=other", 400)
	request(t, f.a, "experiments/222/analysis", 404)
}

func TestAnalysisSoilAndPlate(t *testing.T) {
	for _, kind := range []string{"EXP-05A", "EXP-05B"} {
		f := startAnalysis(t, lab(t), kind)
		unit := "mL"
		if kind == "EXP-05A" {
			unit = "drops"
		}
		f.action(0, "confirm", "", 1, numeric(1), unit)
		f.action(60000, "abort", "", 0, nil, "")
		for i := 0; i < 10; i++ {
			f.add(duo, "ENV", int64(i)*5000, 100, fmt.Sprintf(`{"soil_raw":%d,"rain_raw":2200}`, 2300+10*(i%2)))
		}
		f.add(duo, "ENV", 50000, 20, `{"soil_raw":2400,"soil_raw_age_s":17}`)
		f.add(duo, "ENV", 55000, 120, `{"soil_raw":null}`)
		a := f.report()
		if a.Streams[1].Valid != 10 || a.Streams[1].Period != 5000 {
			t.Fatal(a.Streams)
		}
		if kind == "EXP-05A" {
			if len(a.Indicators) != 2 {
				t.Fatal(a.Indicators)
			}
			nearAnalysis(t, a.Indicators[1].Value, 5)
		} else {
			v := findResult(t, a, duo, "Soil filtered", "step", 1)
			if v.Count != 6 || v.Excluded["warm-up"] != 4 || v.Excluded["stale"] != 1 || v.Excluded["invalid"] != 1 {
				t.Fatal(v)
			}
			if findResult(t, a, duo, "Paired raw", "paired", 1).Count != 6 {
				t.Fatal("unpaired ADC")
			}
			f.a.profiles = nil
			nearAnalysis(t, findResult(t, f.report(), duo, "Relative soil", "step", 1).Mean, *(findResult(t, a, duo, "Relative soil", "step", 1).Mean))
		}
	}
}

func TestAnalysisFaultAndWarning(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-07")
	f.action(2000, "marker", "Stop collector", 0, nil, "")
	f.action(14000, "marker", "Restart collector", 0, nil, "")
	f.action(25000, "finish", "", 0, nil, "")
	f.mot(duo, 1000, 1)
	f.mot(duo, 15000, 2)
	f.sql("INSERT INTO warning_policies VALUES('old','{}')")
	f.sql(`INSERT INTO warning_events(site,at,kind,policy,detail) VALUES('lab-01',?,'transition','old',json_object('previous_state','NORMAL','state','WARNING','candidate',json_object('started_at',?,'rule','old rule')))`, saiTime+9000, saiTime+5000)
	f.sql(`INSERT INTO warning_samples VALUES('lab-01',?,?,50,50,1,'good','available','old')`, (saiTime+16000)/5000, saiTime+16000)
	a := f.report()
	v := a.Trials[0]
	m := v.Matches[0]
	if *v.AssessmentMS != 2000 || *v.TransitionMS != 7000 || *m.Stale != 4000 || *m.First != saiTime+15000 || *m.Missing != 12 || *a.Warnings.Decisions[0].Confirmation != 4000 || a.Warnings.StateMS["WARNING"] != 16000 {
		t.Fatal(v, m, a.Warnings)
	}
	f.add(duo, "MOT", 5000, 50000, `{"valid":true,"peak_g":0,"rms_g":0}`)
	later := f.report()
	if later.Observations != 3 || later.Streams[0].AfterEnd != 1 || later.Trials[0].Matches[0].Recovered != 1 || later.Warnings.Decisions[0].Candidate.Rule != "old rule" {
		t.Fatal(later.Streams)
	}
}

func TestAnalysisDisturbanceAndExpiry(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-03")
	request(t, f.a, "experiments/1/analysis", 409)
	f.action(1000, "marker", "Tap", 0, nil, "")
	f.action(1500, "marker", "Tap", 0, nil, "")
	f.action(15000, "abort", "", 0, nil, "")
	if f.report().Availability != "No retained measurements" {
		t.Fatal("missing history")
	}
	for i, counter := range []int{8, 10, 1, 2} {
		m := laboratoryMotion(t)[i]
		m.at = saiTime + int64(i)*1000 + 200
		m.seen = m.at
		m.data = strings.Replace(m.data, `"impact_events":0`, fmt.Sprintf(`"impact_events":%d`, counter), 1)
		put(t, f.a.db, m)
	}
	a := f.report()
	if len(a.Trials) != 2 || *a.Trials[0].Matches[0].Impacts != 2 || *a.Trials[1].Matches[0].Impacts != 1 || a.Trials[1].Matches[0].Note == "" {
		t.Fatal(a.Trials)
	}
}

func TestAnalysisOvernight(t *testing.T) {
	if testing.Short() {
		t.Skip("synthetic overnight stream")
	}
	a := lab(t)
	in := runStart("EXP-01")
	duration := 12 * 3600
	in.Start.Parameters.Observe = &duration
	_, err := a.recordExperiment(context.Background(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, a, 1, 1}
	f.action(int64(duration)*1000, "finish", "", 0, nil, "")
	f.sql("INSERT INTO nodes(node,site,source) VALUES('duo-s-01','lab-01','gateway')")
	f.sql(`WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<43199)
 INSERT INTO readings(node,kind,session,stamp,basis,at,seen,suspect,data)
 SELECT 'duo-s-01','MOT','synthetic','','received_at',?1+i*1000,?1+i*1000+100,0,'{"valid":true,"rms_g":0,"peak_g":0}' FROM n`, saiTime)
	start := time.Now()
	r := f.report()
	t.Log("12 h synthetic run", time.Since(start))
	if r.Observations != duration || len(r.Traces[0].Points) > 1200 || *r.Streams[0].P95 != 100 {
		t.Fatal(r.Streams)
	}
}

func TestAnalysisExamples(t *testing.T) {
	f := boardAnalysis(t)
	var data bytes.Buffer
	a, err := f.a.analyze(context.Background(), 1, saiTime+day, &observationsCSV{w: csv.NewWriter(&data), generated: iso(saiTime + day + 1000)})
	if err != nil {
		t.Fatal(err)
	}
	a.Generated = a.Cutoff.Add(time.Second)
	for _, name := range []string{"observations.csv", "analysis.json", "results.csv", "report.md"} {
		var b bytes.Buffer
		switch name {
		case "observations.csv":
			b.Write(data.Bytes())
		case "analysis.json":
			if err = a.writeJSON(&b); err != nil {
				t.Fatal(err)
			}
		case "results.csv":
			a.resultsCSV(&b)
		case "report.md":
			a.markdown(&b)
		}
		path := filepath.Join("testdata", "synthetic-experiment", name)
		if os.Getenv("SW_UPDATE_ANALYSIS_EXAMPLES") == "1" {
			if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, b.Bytes(), 0644); err != nil {
				t.Fatal(err)
			}
		}
		expected, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(bytes.ReplaceAll(expected, []byte("\r\n"), []byte("\n")), b.Bytes()) {
			t.Fatal("example differs", path, err)
		}
	}
}

func TestAnalysisProvenance(t *testing.T) {
	f := boardAnalysis(t)
	f.sql("UPDATE baselines SET stop=? WHERE node=?", saiTime+14000, phone)
	f.sql("UPDATE readings SET suspect=1 WHERE node=? AND at=?", duo, saiTime+11000)
	f.sql("UPDATE readings SET repeated=1 WHERE node=? AND at=?", duo, saiTime+12000)
	a := f.report()
	p := findResult(t, a, phone, "Inclination", "step", 1)
	d := findResult(t, a, duo, "Inclination", "step", 1)
	if p.Count != 3 || p.Excluded["configuration changed"] != 2 || d.Count != 3 || d.Excluded["repeated"] != 1 || d.Excluded["suspect clock"] != 1 {
		t.Fatal(p, d)
	}
	if findResult(t, a, phone, "Inclination", "step", 2).MAE != nil {
		t.Fatal("missing reference comparisons")
	}
	f.sql("DELETE FROM readings")
	if f.report().Availability != "No retained measurements" {
		t.Fatal("expired run")
	}
	if runRead(t, f.a, 1).Revision != 5 {
		t.Fatal("lost markers")
	}
}
func TestAnalysisScheduledCalibration(t *testing.T) {
	a := lab(t)
	profiles := a.profiles[duo]["soil"]
	next := *profiles[0]
	next.Effective = time.UnixMilli(saiTime + 30000)
	next.Version++
	a.profiles[duo]["soil"] = append(profiles, &next)
	f := startAnalysis(t, a, "EXP-05B")
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(50000, "finish", "", 0, nil, "")
	for i := 0; i < 10; i++ {
		f.add(duo, "ENV", int64(i)*5000, 100, `{"soil_raw":2400}`)
	}
	r := f.report()
	v := findResult(t, r, duo, "Relative soil", "step", 1)
	if v.Count != 2 || v.Excluded["configuration changed"] != 4 || findResult(t, r, duo, "Soil raw", "step", 1).Count != 10 || !v.Observation.Withheld || v.Observation.Range.Eligible != 2 || v.Observation.Range.Revision != 1 {
		t.Fatal(v)
	}
	if a.profiles[duo]["soil"][1].Version != 2 {
		t.Fatal("profile changed")
	}
}
func TestAnalysisProgression(t *testing.T) {
	a := lab(t)
	laboratoryBaseline(t, a, "lab-01", saiTime-1)
	in := runStart("EXP-04")
	in.Start.Parameters.Uncertainty = numeric(0.25)
	out, err := a.recordExperiment(t.Context(), 0, in, saiTime)
	if err != nil {
		t.Fatal(err)
	}
	f := analysisFixture{t, a, out.ID, 1}
	for i, offset := range []int64{0, 30000, 120000, 180000} {
		v := float64(offset) / 60000
		f.action(offset, "confirm", "", i+1, numeric(300*math.Sin(rad*v)), "mm")
		f.mot(phone, offset+1000, v*2)
		f.action(offset+10000, "advance", "", i+1, nil, "")
	}
	f.action(200000, "finish", "", 0, nil, "")
	r := f.report()
	found := 0
	for _, m := range r.Indicators {
		if m.Name == "Measured slope" {
			found++
			nearAnalysis(t, m.Value, 2)
		}
		if m.Name == "Slope difference" {
			found++
			nearAnalysis(t, m.Value, 1)
		}
		if m.Name == "Height uncertainty" {
			found++
			nearAnalysis(t, m.Value, .25)
		}
	}
	if found != 6 {
		t.Fatal(r.Indicators)
	}
}
func TestAnalysisCombined(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-06")
	f.action(0, "marker", "Transient impact", 0, nil, "")
	f.action(6000, "marker", "Return to baseline", 0, nil, "")
	f.action(22000, "finish", "", 0, nil, "")
	f.sql("INSERT INTO warning_policies VALUES('archived','{}')")
	for i, states := range [][2]string{{"NORMAL", "WATCH"}, {"WATCH", "NORMAL"}} {
		at := saiTime + int64(3000+10000*i)
		f.sql(`INSERT INTO warning_events(site,at,kind,policy,detail) VALUES('lab-01',?,'transition','archived',json_object('previous_state',?,'state',?,'candidate',json_object('started_at',?,'rule','original'),'assessment',json_object('features',json_object('D',json_object('contribution',2)))))`, at, states[0], states[1], at-2000)
	}
	for i := 0; i < 3; i++ {
		at := saiTime + int64(i)*5000
		f.sql(`INSERT INTO warning_samples VALUES('lab-01',?,?,CASE WHEN ?=0 THEN NULL ELSE 25 END,20,0.7,'degraded','available','archived')`, at/5000, at, i)
	}
	r := f.report()
	if r.Warnings.Transitions != 2 || r.Warnings.QualityMS["unknown"] != 7000 || r.Trials[0].Escalations != 1 || r.Trials[1].Recoveries != 1 || *r.Trials[1].TransitionMS != 7000 || r.Warnings.Decisions[0].Components["D"] != 2 {
		t.Fatal(r.Warnings, r.Trials)
	}
	nearAnalysis(t, findResult(t, r, "", "Partial contribution", "recorded", 0).Max, 20)
	nearAnalysis(t, findResult(t, r, "", "Complete SAI", "recorded", 0).Mean, 25)
}
func TestAnalysisAfterReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.db")
	a := lab(t)
	db, err := openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	b := &app{db: db, inventory: a.inventory, scoring: a.scoring}
	f := startAnalysis(t, b, "CUSTOM")
	f.action(500, "marker", "=cmd | <b>", 0, numeric(4), "@g")
	f.mot(duo, 1000, 3)
	db.close()
	b.db, err = openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.close()
	f.action(4000, "abort", "", 0, nil, "")
	if a := f.report(); a.Observations != 1 || len(a.Actions) != 3 || a.Run.Status != "aborted" {
		t.Fatal(a)
	}
	if md := request(t, b, "experiments/1/analysis?format=report.md", 200); strings.Contains(md, "<b>") {
		t.Fatal("raw HTML")
	}
}

func TestAnalysisPairsStayWithinWettingStep(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-05B")
	f.action(0, "confirm", "", 1, numeric(0), "mL")
	f.action(30000, "advance", "", 1, nil, "")
	f.action(30001, "confirm", "", 2, numeric(10), "mL")
	f.action(62000, "finish", "", 0, nil, "")
	// Pre-run readings prime the median without adding to either step.
	for i := -4; i < 12; i++ {
		v := 2800
		if i >= 6 {
			v = 2300
		}
		f.add(duo, "ENV", int64(i)*5000+100, 200, fmt.Sprintf(`{"soil_raw":%d}`, v))
	}
	a := f.report()
	if a.Observations != 12 {
		t.Fatal("pre-run observations counted", a.Observations)
	}
	pairs := findResult(t, a, duo, "Paired filtered", "paired", 2)
	if pairs.Count != 2 || pairs.Excluded["prior step in window"] != 4 || findResult(t, a, duo, "Soil filtered", "step", 2).Count != 6 {
		t.Fatal(pairs)
	}
	for _, v := range a.Indicators {
		if v.Name == "SD reduction" && v.Value != nil {
			t.Fatal("zero denominator", v)
		}
		if v.Name == "Half-response delay" {
			nearAnalysis(t, v.Value, 10)
			return
		}
	}
	t.Fatal("missing half-response")
}
