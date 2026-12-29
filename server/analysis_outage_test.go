package main

import (
	"bytes"
	"encoding/csv"
	"reflect"
	"strings"
	"testing"
)

func outageFixture(t *testing.T, a *app, base int64) *analysisFixture {
	in := runStart("EXP-07")
	in.Start.Name = "Synthetic repeated arrivals"
	in.Start.Nodes = []string{duo}
	out, err := a.recordExperiment(t.Context(), 0, in, base)
	if err != nil {
		t.Fatal(err)
	}
	f := &analysisFixture{t, a, out.ID, 1}
	offset := base - saiTime
	f.action(offset+1000, "marker", "Disable gateway connectivity", 0, nil, "")
	f.action(offset+4000, "marker", "Restore gateway connectivity", 0, nil, "")
	f.action(offset+5000, "finish", "", 0, nil, "")
	for at := int64(0); at < 5000; at += 1000 {
		f.mot(duo, offset+at, 1)
	}
	f.sql("UPDATE readings SET repeated=1,seen=? WHERE node=? AND kind='MOT' AND at>=? AND at<?", base+4100, duo, base+1000, base+4000)
	return f
}

func TestOutageRepeatedArrivals(t *testing.T) {
	f := outageFixture(t, lab(t), saiTime)
	a := f.report()
	m, r := a.Trials[0].Matches[0], a.Streams[0]
	if m.Count != 3 || m.Distinct != 0 || m.Excluded["repeated"] != 3 || *m.UsableAfter != 0 || m.Valid != 0 || *m.Missing != 3 || m.Recovered != 3 || r.Valid != 2 || *r.Missing != 3 {
		t.Fatalf("outage valid=%d missing=%d arrived=%d, stream valid=%d missing=%d", m.Valid, *m.Missing, m.Recovered, r.Valid, *r.Missing)
	}
	var b bytes.Buffer
	a.markdown(&b)
	for _, want := range []string{"Usable delivered after restore", "3 repeated", "3 | 3 | 0 | 3 | 0 | 0"} {
		if !strings.Contains(b.String(), want) {
			t.Error("markdown missing", want)
		}
	}
	b.Reset()
	a.resultsCSV(&b)
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row[9] == "outage" {
			found = true
			if strings.Join(row[len(row)-7:], ",") != "3,0,0,3,3,3,0" || row[27] != `{"repeated":3}` {
				t.Fatal(row)
			}
		}
	}
	if !found {
		t.Fatal("missing outage CSV row")
	}
	b.Reset()
	if err := a.writeJSON(&b); err != nil || !strings.Contains(b.String(), `"usable_after_restore": 0`) {
		t.Fatal("missing usable count", err)
	}
	b.Reset()
	if _, err := f.a.analyze(t.Context(), f.id, saiTime+day, &observationsCSV{w: csv.NewWriter(&b)}); err != nil || !strings.Contains(b.String(), ",true,false\n") {
		t.Fatal("missing repeat flags", err)
	}
}

func TestOutageEligibility(t *testing.T) {
	// All three envelopes have identical sensor values and arrive at restoration.
	for _, tc := range []struct {
		flags           string
		distinct, valid int
	}{
		{"vvv", 3, 3}, {"rrr", 0, 0}, {"iii", 3, 0}, {"vir", 2, 1}, {"sss", 0, 0}, {"vsi", 2, 1},
	} {
		t.Run(tc.flags, func(t *testing.T) {
			f := startAnalysis(t, lab(t), "EXP-07")
			f.action(0, "marker", "Stop collector", 0, nil, "")
			f.action(3000, "marker", "Restart collector", 0, nil, "")
			f.action(3000, "finish", "", 0, nil, "")
			for i, flag := range tc.flags {
				at := int64(i) * 1000
				if flag == 'i' {
					f.add(duo, "MOT", at, 0, `{"valid":false}`)
				} else {
					f.mot(duo, at, 1)
				}
				f.sql("UPDATE readings SET repeated=?,suspect=?,seen=? WHERE at=?", flag == 'r', flag == 's', saiTime+3000, saiTime+at)
			}
			a := f.report()
			m, r := a.Trials[0].Matches[0], a.Streams[0]
			if !reflect.DeepEqual(m.observationCounts, r.observationCounts) || *m.Expected != r.Expected || *m.Missing != *r.Missing || m.Distinct != tc.distinct || m.Valid != tc.valid || m.Recovered != 3 || *m.UsableAfter != tc.valid || *m.Missing != int64(3-tc.distinct) || *r.Coverage != 100*float64(tc.valid)/3 {
				t.Fatal(m, r)
			}
		})
	}
}

func TestOutageBoundaries(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-07")
	for _, interval := range [][2]int64{{0, 0}, {100, 1200}, {1200, 2050}, {2300, 3400}} {
		f.action(interval[0], "marker", "Stop collector", 0, nil, "")
		f.action(interval[1], "marker", "Restart collector", 0, nil, "")
	}
	f.action(5000, "finish", "", 0, nil, "")
	for _, at := range []int64{100, 700, 1199, 1200, 3400} {
		f.mot(duo, at, 1)
	}
	a := f.report()
	for i, want := range [][3]int64{{0, 0, 0}, {2, 3, 0}, {1, 1, 0}, {2, 0, 2}} {
		m := a.Trials[i].Matches[0]
		if [3]int64{*m.Expected, int64(m.Valid), *m.Missing} != want {
			t.Error(i, m)
		}
	}
	m := a.Trials[3].Matches[0]
	if m.First == nil || *m.First != saiTime+3400 || *m.UsableAfter != 0 || m.Recovered != 0 {
		t.Fatal(m)
	}
}

func TestOutageEnvironmentalAge(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-07")
	f.action(5000, "marker", "Stop collector", 0, nil, "")
	f.action(15000, "marker", "Restart collector", 0, nil, "")
	f.action(25000, "finish", "", 0, nil, "")
	// Old readings on either side cannot establish acquisition in the new interval.
	f.add(duo, "ENV", 5000, 10000, `{"temperature_c":21,"temperature_c_age_s":1}`)
	f.add(duo, "ENV", 10000, 5000, `{"temperature_c":21,"temperature_c_age_s":1}`)
	f.add(duo, "ENV", 15000, 50, `{"temperature_c":21,"temperature_c_age_s":1}`)
	f.add(duo, "ENV", 20000, 50, `{"temperature_c":21}`)
	m := f.report().Trials[0].Matches[0]
	if m.Count != 2 || m.Valid != 1 || m.Recovered != 2 || *m.UsableAfter != 1 || m.Excluded["before interruption"] != 1 || *m.First != saiTime+20000 {
		t.Fatal(m)
	}
}

func TestOutagePublisherIdentity(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-07")
	f.action(0, "marker", "Stop collector", 0, nil, "")
	f.action(3000, "marker", "Restart collector", 0, nil, "")
	f.action(4000, "finish", "", 0, nil, "")
	p := fixture(t, "gateway_motion")
	p.at, p.seen = saiTime, saiTime+3100
	repeat := p
	repeat.key = "second transmission of the same tick"
	repeat.at += 1000
	if c := put(t, f.a.db, p, p, repeat); c.duplicates != 1 || c.stored != 2 {
		t.Fatal(c)
	}
	m := f.report().Trials[0].Matches[0]
	if m.Count != 2 || m.Distinct != 1 || m.Valid != 1 || m.Recovered != 2 || *m.UsableAfter != 1 || *m.Missing != 2 {
		t.Fatal(m)
	}
}

func TestOutageCutoffAndUnpairedFault(t *testing.T) {
	f := startAnalysis(t, lab(t), "EXP-07")
	f.action(1000, "marker", "Stop collector", 0, nil, "")
	f.action(3000, "marker", "Restart collector", 0, nil, "")
	f.action(4000, "marker", "Stop collector", 0, nil, "")
	f.action(5000, "finish", "", 0, nil, "")
	f.mot(duo, 0, 0)
	f.mot(duo, 3000, 0)
	f.add(duo, "MOT", 1000, 5000, `{"valid":true,"rms_g":0,"peak_g":0}`)
	early, err := f.a.analyze(t.Context(), f.id, saiTime+5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	late := f.report()
	before, after := early.Trials[0].Matches[0], late.Trials[0].Matches[0]
	if *before.Missing != 2 || *before.UsableAfter != 0 || *after.Missing != 1 || *after.UsableAfter != 1 || after.Valid != 1 {
		t.Fatal(before, after)
	}
	if m := late.Trials[1].Matches[0]; m.UsableAfter != nil || m.First != nil || *m.Missing != 1 {
		t.Fatal(m)
	}
}
