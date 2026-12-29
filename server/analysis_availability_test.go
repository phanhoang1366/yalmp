package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
)

func checkSummary(t *testing.T, a *analysis, status, reason string) {
	t.Helper()
	if a.AnalysisStatus != status || !strings.Contains(a.Availability, reason) {
		t.Fatalf("got %q (%s), want %q (%s)", a.Availability, a.AnalysisStatus, reason, status)
	}
	var buf bytes.Buffer
	a.markdown(&buf)
	if !strings.Contains(buf.String(), a.Availability) || strings.Contains(buf.String(), "Complete · No calibrated readings") {
		t.Fatal("inconsistent Markdown", a.Availability)
	}
	buf.Reset()
	a.resultsCSV(&buf)
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil || rows[1][9] != "summary" || rows[1][29] != status || rows[1][30] != a.Availability {
		t.Fatal("inconsistent results CSV", err)
	}
	buf.Reset()
	var exported struct {
		Availability   string
		AnalysisStatus string `json:"analysis_status"`
	}
	if err := a.writeJSON(&buf); err != nil || json.Unmarshal(buf.Bytes(), &exported) != nil || exported.Availability != a.Availability || exported.AnalysisStatus != status {
		t.Fatal("inconsistent JSON", err)
	}
}

func TestTargetChannelReadiness(t *testing.T) {
	for _, tc := range []struct{ kind, unit, data, status, want string }{
		{"EXP-05A", "drops", `{"temperature_c":21,"rain_raw":null}`, "unavailable", "No valid rain plate"},
		{"EXP-05A", "drops", `{"temperature_c":21}`, "unavailable", "No rain plate observations"},
		{"EXP-05B", "mL", `{"soil_raw":2000}`, "partial", "2 raw soil readings · filtered values not ready"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f := startAnalysis(t, lab(t), tc.kind)
			f.action(1000, "confirm", "", 1, numeric(0), tc.unit)
			f.action(11000, "finish", "", 0, nil, "")
			for _, at := range []int64{1000, 6000} {
				f.add(duo, "ENV", at, 90, tc.data)
			}
			a := f.report()
			if a.Run.Status != "completed" || a.Streams[1].Valid != 2 {
				t.Fatal(a.Run.Status, a.Streams)
			}
			checkSummary(t, a, tc.status, tc.want)
			if tc.kind == "EXP-05B" {
				// A late filter prelude changes readiness only in a new snapshot.
				for _, at := range []int64{-19000, -14000, -9000, -4000} {
					f.add(duo, "ENV", at, 12000-at, tc.data)
				}
				frozen, err := f.a.analyze(t.Context(), f.id, saiTime+11000, nil)
				if err != nil {
					t.Fatal(err)
				}
				checkSummary(t, frozen, tc.status, tc.want)
				next := f.report()
				checkSummary(t, next, "partial", "2 filtered")
				if next.Dataset == a.Dataset || next.Run.Revision != a.Run.Revision || len(next.Actions) != len(a.Actions) {
					t.Fatal("recalculation changed experiment or reused stale results")
				}
			}
		})
	}
}

func TestEmptyAngleRunWithSiteSnapshot(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-02")
	f.action(0, "confirm", "", 1, numeric(0), "deg")
	f.action(15000, "finish", "", 0, nil, "")
	checkSummary(t, f.report(), "unavailable", "No retained measurements")
	// An independent five-second site snapshot may land in a short run.
	f.sql("INSERT INTO warning_policies VALUES('archived','{}')")
	f.sql(`INSERT INTO warning_samples VALUES('lab-01',?,?,NULL,0,0,'unavailable','insufficient','archived')`, saiTime/5000, saiTime)
	r := f.report()
	if len(r.Warnings.Samples) != 1 {
		t.Fatal(r.Warnings)
	}
	checkSummary(t, r, "unavailable", "No retained measurements")
}

func TestSoilReadiness(t *testing.T) {
	for _, tc := range []struct{ name, status, reason string }{
		{"unknown mass", "available", "36 filtered"},
		{"uncalibrated", "partial", "calibration unavailable"},
		{"interruption", "partial", "interrupted observation"},
		{"aborted", "partial", "36 filtered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := lab(t)
			if tc.name == "uncalibrated" {
				a.profiles = nil
			}
			f := startAnalysis(t, a, "EXP-05B")
			for i := 0; i < 6; i++ {
				at := int64(i * 30000)
				f.action(at, "confirm", "", i+1, numeric(float64(i*10)), "mL")
				if i < 5 {
					f.action(at+30000, "advance", "", i+1, nil, "")
				}
			}
			end := "finish"
			if tc.name == "aborted" {
				end = "abort"
			}
			f.action(180000, end, "", 0, nil, "")
			for at := int64(-20000); at < 180000; at += 5000 {
				if tc.name == "interruption" && at >= 40000 && at < 55000 {
					continue
				}
				f.soilAt(at, 1200)
			}
			r := f.report()
			checkSummary(t, r, tc.status, tc.reason)
			raw := findResult(t, r, duo, "Soil raw", "step", 1)
			if r.Run.Parameters.Mass != nil || raw.Count != 6 || raw.Observation.Filtered != 6 {
				t.Fatal(raw)
			}
			if tc.name == "uncalibrated" {
				if findResult(t, r, duo, "Relative soil", "step", 1).Count != 0 {
					t.Fatal("invented calibration")
				}
			} else if raw.Observation.Range.BeyondWet != 6 {
				t.Fatal(raw.Observation.Range)
			}
		})
	}
}

func TestInclinationReadiness(t *testing.T) {
	for _, kind := range []string{"EXP-01", "EXP-02", "EXP-04"} {
		t.Run(kind, func(t *testing.T) {
			a := lab(t)
			if kind != "EXP-01" {
				laboratoryBaseline(t, a, "lab-01", saiTime-1)
			}
			f := startAnalysis(t, a, kind)
			if kind != "EXP-01" {
				f.confirmWithSource(0, 1, nil, "", "unknown")
			}
			f.mot(phone, 11000, 0)
			f.mot(phone, 12000, 0)
			f.action(13000, "finish", "", 0, nil, "")
			r := f.report()
			if kind == "EXP-01" {
				checkSummary(t, r, "partial", "no usable inclination")
				return
			}
			checkSummary(t, r, "partial", "reference angle unavailable")
			row := findResult(t, r, phone, "Inclination", "step", 1)
			if row.Mean == nil || row.RMSE != nil || row.MAE != nil {
				t.Fatal(row)
			}
		})
	}
}

func TestTrialReadiness(t *testing.T) {
	t.Run("disturbance", func(t *testing.T) {
		f := startAnalysis(t, lab(t), "EXP-03")
		f.action(0, "marker", "Gentle table tap", 0, nil, "")
		f.action(5000, "finish", "", 0, nil, "")
		f.add(duo, "ENV", 0, 50, `{"temperature_c":21}`)
		checkSummary(t, f.report(), "unavailable", "No valid motion")
		f.mot(duo, 1000, 0)
		checkSummary(t, f.report(), "available", "0 recorded impacts")
	})
	t.Run("transitions", func(t *testing.T) {
		f := startAnalysis(t, lab(t), "EXP-06")
		f.action(0, "marker", "Transient impact", 0, nil, "")
		f.action(5000, "finish", "", 0, nil, "")
		f.mot(duo, 1000, 0)
		checkSummary(t, f.report(), "partial", "no usable assessments")
		f.sql("INSERT INTO warning_policies VALUES('archived','{}')")
		f.sql(`INSERT INTO warning_samples VALUES('lab-01',?,?,0,0,1,'good','available','archived')`, saiTime/5000, saiTime)
		checkSummary(t, f.report(), "available", "0 recorded transitions")
	})
	t.Run("power off", func(t *testing.T) {
		f := startAnalysis(t, lab(t), "EXP-07")
		f.action(1000, "marker", "Stop collector", 0, nil, "")
		f.action(4000, "marker", "Restart collector", 0, nil, "")
		f.action(5000, "finish", "", 0, nil, "")
		f.mot(duo, 0, 0)
		f.mot(duo, 4000, 0)
		r := f.report()
		checkSummary(t, r, "available", "usable readings before and after")
		m := r.Trials[0].Matches[0]
		if m.Valid != 0 || *m.Missing != 3 || *m.UsableAfter != 0 {
			t.Fatal(m)
		}
	})
}

func TestCustomReadiness(t *testing.T) {
	for _, marker := range []bool{false, true} {
		f := startAnalysis(t, lab(t), "CUSTOM")
		if marker {
			f.action(1000, "marker", "Added water", 0, numeric(0), "mL")
		}
		f.action(5000, "finish", "", 0, nil, "")
		if marker {
			checkSummary(t, f.report(), "available", "1 operator measurement")
		} else {
			f.add(duo, "ENV", 0, 50, `{"temperature_c":21}`)
			checkSummary(t, f.report(), "available", "1 valid sensor value")
		}
	}
}
