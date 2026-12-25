package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func syntheticSoil(t *testing.T) []int {
	t.Helper()
	data, e := os.ReadFile("testdata/soil.json")
	if e != nil {
		t.Fatal(e)
	}
	var values []int
	if e = json.Unmarshal(data, &values); e != nil {
		t.Fatal(e)
	}
	return values
}

func soilInput(i, raw int) soilReading {
	at := int64(i+1) * 5000
	p := soilReading{at: at, seen: at, tick: at, session: "boot", raw: &raw}
	if raw < 0 {
		p.raw = nil
	}
	return p
}
func TestSoilMedian(t *testing.T) {
	for _, tc := range []struct {
		name      string
		raw, want []int
	}{
		{"example", []int{2456, 2452, 2458, 1976, 2455, 2453, 2457}, []int{2455, 2453, 2455}},
		{"up", []int{2200, 2200, 4000, 2200, 2200}, []int{2200}},
		{"double", []int{2500, 2500, 1900, 1900, 2500}, []int{2500}},
		{"zero", []int{0, 0, 0, 0, 0}, []int{0}},
		{"wet then dry", []int{3000, 3000, 3000, 3000, 3000, 2000, 2000, 2000, 2000, 2000, 3000, 3000, 3000}, []int{3000, 3000, 3000, 2000, 2000, 2000, 2000, 2000, 3000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := cadence{}.soilFilter(true, 0)
			for i, v := range tc.raw {
				got := f.observe(soilInput(i, v), nil)
				if i < 4 {
					if got.Quality != "insufficient" || got.Filtered != nil || got.Samples != i+1 {
						t.Fatal(i, got)
					}
				} else if got.Quality != "good" || got.Filtered == nil || *got.Filtered != tc.want[i-4] {
					t.Fatal(i, got)
				}
			}
		})
	}
}

func TestSoilBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*soilReading)
		quality string
		samples int
	}{
		{"null", func(p *soilReading) { p.raw = nil }, "invalid", 0},
		{"gap", func(p *soilReading) { *p = soilInput(10, 1000) }, "insufficient", 1},
		{"restart", func(p *soilReading) { p.session = "new" }, "insufficient", 1},
		{"gateway", func(p *soilReading) { p.gateway = "new" }, "insufficient", 1},
		{"mode", func(p *soilReading) { p.mode = "portable" }, "insufficient", 1},
		{"stale", func(p *soilReading) { p.age = 16000 }, "stale", 0},
		{"cached", func(p *soilReading) { p.age = 5000 }, "insufficient", 4},
		{"late", func(p *soilReading) { p.late = true }, "insufficient", 4},
		{"replay", func(p *soilReading) { p.seen += 8000 }, "insufficient", 4},
		{"tick", func(p *soilReading) { p.tick -= 5000 }, "insufficient", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := cadence{}.soilFilter(true, 0)
			for i := range 4 {
				f.observe(soilInput(i, 3100), nil)
			}
			p := soilInput(4, 2000)
			tc.change(&p)
			if got := f.observe(p, nil); got.Filtered != nil || got.Quality != tc.quality || f.count != tc.samples {
				t.Fatal(got, f.count)
			}
		})
	}
	f := cadence{Env: 20}.soilFilter(true, 0)
	for i := range 5 {
		if s := f.observe(soilInput(i*4, 1100), nil); i == 4 && s.Quality != "good" {
			t.Fatal(s)
		}
	}
	if s := f.observe(soilInput(29, 1100), nil); s.Samples != 1 {
		t.Fatal(s)
	}
}

func TestSoilNoiseThenRecovery(t *testing.T) {
	f := cadence{}.soilFilter(true, 0)
	for i := range 25 {
		raw := 2455
		if i == 1 || i == 3 {
			raw = 1976
		}
		got := f.observe(soilInput(i, raw), nil)
		if i == 4 && (got.Disturbances != 3 || got.Filtered == nil || *got.Filtered != 2455) {
			t.Fatal(got)
		}
		if i >= 4 && i < 18 && got.Quality != "noisy" {
			t.Fatal(i, got)
		}
		if i >= 18 && got.Quality != "good" {
			t.Fatal(i, got)
		}
	}
}

func soilPacket(t *testing.T, base int64, i, adc int) sample {
	t.Helper()
	p := fixture(t, "esp32_environment_analog")
	p.at = base + int64(i)*5000
	p.seen = p.at
	*p.tick += int64(i) * 5000
	p.key, p.seq = fmt.Sprint(i), fmt.Sprint(i+1)
	p.data = fmt.Sprintf(`{"soil_raw":%d}`, adc)
	if adc < 0 {
		p.data = `{"soil_raw":null}`
	}
	return p
}

func soilLab(t *testing.T) *app {
	a := lab(t)
	a.inventory.Sites[0].Nodes = []member{{ID: "bench-b", Role: "stationary"}}
	a.profiles["bench-b"] = a.profiles["duo-s-01"]
	return a
}

func latestSoil(t *testing.T, a *app) soilSignal {
	t.Helper()
	var nodes []struct {
		Latest map[string]struct{ Soil soilSignal }
	}
	body := request(t, a, "nodes", 200)
	if json.Unmarshal([]byte(body), &nodes) != nil || len(nodes) != 1 {
		t.Fatal(body)
	}
	return nodes[0].Latest["ENV"].Soil
}
func siteSoil(t *testing.T, a *app, want string, filtered int) {
	t.Helper()
	var sites struct {
		Assessments map[string]struct {
			Contributing bool
			Environment  map[string]struct {
				State   string
				Percent *float64
			}
		}
	}
	body := request(t, a, "sites", 200)
	if json.Unmarshal([]byte(body), &sites) != nil {
		t.Fatal(body)
	}
	n := sites.Assessments["bench-b"]
	v := n.Environment["soil"]
	if v.State != want || n.Contributing != (filtered >= 0) || (v.Percent != nil) != (filtered >= 0) {
		t.Fatal(body)
	}
	if v.Percent != nil && *v.Percent != a.profiles.At("bench-b", "soil", now()).RelativeSoil(filtered) {
		t.Fatal(body)
	}
}

func TestSoilLiveSiteAndRestart(t *testing.T) {
	a := soilLab(t)
	base := now() - 20000
	for i, v := range []int{2455, 2455, 2455, 2455, 1976} {
		p := soilPacket(t, base, i, v)
		put(t, a.db, p, p)
	}
	siteSoil(t, a, "available", 2455)
	if s := latestSoil(t, a); s.Quality != "good" || s.Filtered == nil || *s.Filtered != 2455 {
		t.Fatal(s)
	}
	a.db.close()
	db, e := openStore(a.db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	a.db = db
	a.envCache = nil
	siteSoil(t, a, "available", 2455)
	if s := latestSoil(t, a); s.Filtered == nil || *s.Filtered != 2455 {
		t.Fatal(s)
	}
}

func TestSoilLiveExclusions(t *testing.T) {
	for _, name := range []string{"late", "replayed", "duplicate", "invalid", "stale", "noisy", "omitted"} {
		t.Run(name, func(t *testing.T) {
			a := soilLab(t)
			base := now() - 20000
			if name == "stale" {
				base -= 20000
			}
			var batch []sample
			for i := range 5 {
				p := soilPacket(t, base, i, 2455)
				if name == "replayed" {
					p.seen = base + 20000
				}
				if name == "noisy" && i%2 == 1 {
					p = soilPacket(t, base, i, 1976)
				}
				batch = append(batch, p)
			}
			want := "insufficient"
			switch name {
			case "late":
				batch[3].seen = batch[4].seen
				batch[3], batch[4] = batch[4], batch[3]
				put(t, a.db, batch[:4]...)
				siteSoil(t, a, want, -1)
				batch = batch[4:]
			case "duplicate":
				batch[4] = batch[3]
				batch[4].key = "retry"
			case "omitted":
				batch[3].data = `{"light_lux":100}`
			case "invalid":
				batch[4].data = `{"soil_raw":null}`
				want = "invalid"
			case "stale", "noisy":
				want = name
			}
			put(t, a.db, batch...)
			siteSoil(t, a, want, -1)
			if got := latestSoil(t, a); got.Quality != want || name == "noisy" && got.Filtered == nil {
				t.Fatal(got)
			}
			if s := readSummary(t, a); s.State != "unavailable" || !s.MissingEnvironment {
				t.Fatal(s)
			}
		})
	}
}

func TestSoilMaintenanceBoundary(t *testing.T) {
	a := soilLab(t)
	base := now() - 40000
	for i := range 9 {
		put(t, a.db, soilPacket(t, base, i, 2400))
	}
	for _, op := range []struct {
		action string
		at     int64
	}{{"start", base + 5000}, {"end", base + 25000}} {
		if _, e := a.maintain(context.Background(), op.action, "bench-b", maintenanceInput{Duration: "indefinite"}, "", op.at); e != nil {
			t.Fatal(e)
		}
		if op.action == "start" && readSummary(t, a).State != "paused" {
			t.Fatal("active maintenance")
		}
	}
	siteSoil(t, a, "insufficient", -1)
	if got := latestSoil(t, a); got.Samples != 4 || got.Filtered != nil {
		t.Fatal(got)
	}
}

func TestSoilPairedHistoryAndCSV(t *testing.T) {
	a := soilLab(t)
	values := syntheticSoil(t)
	base := now() - int64(len(values)-1)*5000
	for i, v := range values {
		put(t, a.db, soilPacket(t, base, i, v))
	}
	history := func(field string, from, width int64) []bucket {
		t.Helper()
		var buckets []bucket
		q := fmt.Sprintf("history?node=bench-b&field=%s&from=%d&to=%d&width=%d&pairs=1", field, from, base+200000, width)
		body := request(t, a, q, 200)
		if json.Unmarshal([]byte(body), &buckets) != nil || len(buckets) == 0 {
			t.Fatal(body)
		}
		return buckets
	}
	raw := history("soil_raw", base, day)
	var found bool
	for _, b := range raw {
		for _, p := range b.Pairs {
			if p.At == base+30000 && p.Raw != nil && *p.Raw == 1976 && p.Filtered != nil && *p.Filtered == 2455 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("lost spike pair", raw)
	}
	full := history("soil_filtered", base, 1000)
	if len(full) != len(values) || full[3].Low != nil || *full[6].Low != 2455 || *full[22].Low != 2140 {
		t.Fatal(full)
	}
	current := latestSoil(t, a)
	if current.Filtered == nil || float64(*current.Filtered) != *full[len(full)-1].Low {
		t.Fatal(current)
	}
	for _, i := range []int{4, 6, 22, 35} {
		short := history("soil_filtered", base+int64(i)*5000, 1000)
		if *short[0].Low != *full[i].Low {
			t.Fatal(i, short[0])
		}
	}
	for _, field := range []string{"soil_raw", "soil_filtered", "soil_relative_percent"} {
		body := request(t, a, fmt.Sprintf("export.csv?node=bench-b&field=%s&from=%d&to=%d", field, base+30000, base+200000), 200)
		rows, e := csv.NewReader(strings.NewReader(body)).ReadAll()
		if e != nil || len(rows) != 35 || rows[0][18] != "soil_filtered" || rows[1][10] != "1976" || rows[1][18] != "2455" || rows[1][14] != "1" || rows[1][15] != "true" {
			t.Fatal(body, e)
		}
		percent, e := strconv.ParseFloat(rows[1][13], 64)
		if e != nil || percent != a.profiles.At("bench-b", "soil", base).RelativeSoil(2455) {
			t.Fatal(rows[1])
		}
	}
}

func TestSoilNodeIsolationAndHistoryGaps(t *testing.T) {
	a := service(t)
	base := now() - 50000
	for i := range 11 {
		if i == 5 {
			continue
		}
		d := soilPacket(t, base, i, 2455)
		g := observation(t, base, i, 2600)
		g.data = strings.Replace(g.data, "2265", "3260", 1)
		put(t, a.db, d, g)
	}
	var nodes []struct {
		Node   string
		Latest map[string]struct{ Soil soilSignal }
	}
	body := request(t, a, "nodes", 200)
	if e := json.Unmarshal([]byte(body), &nodes); e != nil || len(nodes) != 2 {
		t.Fatal(body, e)
	}
	for _, n := range nodes {
		v := n.Latest["ENV"].Soil
		want := map[string]int{"bench-b": 2455, "duo-s-01": 3260}[n.Node]
		if v.Filtered == nil || *v.Filtered != want || v.Quality != "good" {
			t.Fatal(body)
		}
	}
	// Fill the omitted interval with a late explicit failure. It splits
	// history, while the five measurements after the failure remain usable.
	put(t, a.db, soilPacket(t, base, 5, -1))
	q := fmt.Sprintf("?node=bench-b&field=soil_filtered&from=%d&to=%d", base, base+51000)
	body = request(t, a, "history"+q+"&pairs=1&width=1000", 200)
	var buckets []bucket
	if json.Unmarshal([]byte(body), &buckets) != nil || len(buckets) != 11 || buckets[5].Low != nil || !buckets[5].Pairs[0].Break || buckets[9].High != nil || *buckets[10].Low != 2455 {
		t.Fatal(body)
	}
	rows, e := csv.NewReader(strings.NewReader(request(t, a, "export.csv"+q, 200))).ReadAll()
	if e != nil || len(rows) != 12 || rows[0][14] != "soil_filtered" || rows[6][10] != "" || rows[6][14] != "" || rows[11][14] != "2455" {
		t.Fatal(rows, e)
	}
}

func TestSoilProfileBoundaryAndOutage(t *testing.T) {
	a := soilLab(t)
	base := now() - 90000
	first := a.profiles["bench-b"]["soil"][0]
	next := *first
	next.Effective = time.UnixMilli(base + 25000)
	next.Version++
	a.profiles["bench-b"]["soil"] = append(a.profiles["bench-b"]["soil"], &next)
	for i := range 10 {
		put(t, a.db, soilPacket(t, base, i, 2200))
	}
	for i := 15; i <= 18; i++ {
		put(t, a.db, soilPacket(t, base, i, 1800))
	}
	var data []bucket
	body := request(t, a, fmt.Sprintf("history?node=bench-b&field=soil_relative_percent&from=%d&to=%d&width=1000", base, base+91000), 200)
	if json.Unmarshal([]byte(body), &data) != nil || len(data) != 14 || data[4].Low == nil || data[5].Version != 2 || data[5].Low != nil || data[9].Low == nil || !data[10].Break || data[13].Low != nil {
		t.Fatal(body)
	}
	siteSoil(t, a, "insufficient", -1)
}

func TestSoilSparseChannelGoesQuiet(t *testing.T) {
	a := soilLab(t)
	base := now() - 50000
	for i := range 5 {
		put(t, a.db, soilPacket(t, base, i, 2200))
	}
	p := soilPacket(t, base, 10, 0)
	p.data = `{"light_lux":12}`
	put(t, a.db, p)
	siteSoil(t, a, "stale", -1)
	if s := latestSoil(t, a); s.Quality != "stale" || s.Filtered != nil {
		t.Fatal(s)
	}
}

func TestSoilBackfillOnlyRevisesHistory(t *testing.T) {
	a := soilLab(t)
	base := now() - 25000
	for i, v := range []int{2000, 2100, 2200, 2300, 2350, 2400} {
		if i != 4 {
			put(t, a.db, soilPacket(t, base, i, v))
		}
	}
	check := func(historical float64) {
		t.Helper()
		siteSoil(t, a, "available", 2200)
		signal := latestSoil(t, a)
		if signal.Filtered == nil || *signal.Filtered != 2200 || signal.Quality != "good" {
			t.Fatal(signal)
		}
		body := request(t, a, fmt.Sprintf("history?node=bench-b&field=soil_filtered&from=%d&to=%d", base+25000, base+25001), 200)
		var data []bucket
		if json.Unmarshal([]byte(body), &data) != nil || len(data) != 1 || data[0].Low == nil || *data[0].Low != historical {
			t.Fatal(body)
		}
	}
	check(2200)
	late := soilPacket(t, base, 4, 2350)
	late.seen = base + 25000
	put(t, a.db, late, late)
	check(2300)
}
