package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"slopewatch/internal/calibration"
	"strings"
	"testing"
	"time"
)

func calibratedService(t *testing.T) *app {
	a := service(t)
	p, e := calibration.Load("deploy/calibration.example.json")
	if e != nil {
		t.Fatal(e)
	}
	a.profiles = p
	return a
}
func observation(t *testing.T, base int64, i int, adc int) sample {
	s := fixture(t, "gateway_environment_valid")
	s.at = base + int64(i)*5000
	s.seen = s.at
	*s.tick += int64(i) * 5000
	s.seq = fmt.Sprint(i)
	s.key = s.seq
	rain := fmt.Sprint(adc)
	mask := 15
	if adc < 0 {
		rain = "null"
		mask = 11
	}
	s.data = fmt.Sprintf(`{"valid_mask":%d,"temperature_c":21,"humidity_percent":60,"soil_raw":2265,"rain_raw":%s}`, mask, rain)
	return s
}
func TestRainReplayAndRestart(t *testing.T) {
	a := calibratedService(t)
	base := now() - 15000
	first := observation(t, base, 0, 2600)
	repeat := first
	repeat.key = "different transmission"
	latest := observation(t, base, 2, 2140)
	put(t, a.db, first, repeat, first)
	check := func(want string) {
		t.Helper()
		var nodes []struct {
			Latest map[string]struct {
				Derived map[string]struct{ Value any }
			}
		}
		body := request(t, a, "nodes", 200)
		if e := json.Unmarshal([]byte(body), &nodes); e != nil {
			t.Fatal(e)
		}
		derived := nodes[0].Latest["ENV"].Derived
		if fmt.Sprint(derived["rain_state"].Value) != want || derived["soil_relative_percent"].Value != nil {
			t.Fatal(body)
		}
	}
	check("<nil>")
	put(t, a.db, latest)
	check("Wet")
	a.db.close()
	db, e := openStore(a.db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	a.db = db
	check("Wet")
	interrupted := observation(t, base, 1, -1)
	interrupted.seen = now()
	put(t, a.db, interrupted, latest)
	check("<nil>")
	put(t, a.db, observation(t, base, 3, 1950))
	check("Wet")
	var at int64
	if e := db.reader.QueryRow("SELECT max(at) FROM readings").Scan(&at); e != nil || at != base+15000 {
		t.Fatal(at, e)
	}
}
func TestHistoricalCalibration(t *testing.T) {
	a := calibratedService(t)
	const base = 1000000
	for i, v := range []int{2600, 2140, 3300, 4085, 4085, 4085, 4085, 4085, 4085, 0, 0, -1} {
		put(t, a.db, observation(t, base, i, v))
	}
	for _, from := range []int{base + 5000, base + 10000, base + 30000} {
		q := fmt.Sprintf("?node=duo-s-01&field=rain_state&from=%d&to=1060000", from)
		exported := request(t, a, "export.csv"+q, 200)
		records, e := csv.NewReader(strings.NewReader(exported)).ReadAll()
		if e != nil || records[1][13] != "Wet" || records[0][10] != "rain_raw_adc_counts" || records[0][13] != "rain_state" || records[len(records)-1][13] != "" {
			t.Fatal(e, exported)
		}
		var buckets []bucket
		body := request(t, a, "history"+q+"&width=1000000", 200)
		if json.Unmarshal([]byte(body), &buckets) != nil || len(buckets) != 1 {
			t.Fatal(body)
		}
		b := buckets[0]
		if !b.Outside || b.Missing != 1 || *b.Steps[0].Value != 1 || *b.LowAt != 1040000 || *b.HighAt != int64(from) {
			t.Fatal(body)
		}
	}
	q := "?node=duo-s-01&field=soil_relative_percent&from=1020000&to=1020001"
	if body := request(t, a, "history"+q, 200); !strings.Contains(body, `"low":50`) {
		t.Fatal(body)
	}
	if body := request(t, a, "export.csv"+q, 200); !strings.Contains(body, ",2265,0,0,50,1,true,false,false") {
		t.Fatal(body)
	}
}

func TestCalibrationLoad(t *testing.T) {
	if os.Getenv("SW_LOAD") != "1" {
		t.Skip("set SW_LOAD=1")
	}
	a := calibratedService(t)
	const n = 7 * day / 5000
	put(t, a.db, fixture(t, "gateway_metadata"))
	at := now()
	_, err := a.db.writer.Exec(`WITH RECURSIVE seq(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM seq WHERE i<?)
	INSERT INTO readings(node,kind,session,gateway,seq,tick,extended,stamp,basis,at,seen,suspect,data)
	SELECT 'duo-s-01','ENV','load','gateway',i,i*5000,i*5000,'','received_at',?+i*5000,?,0,
	json_object('rain_raw',CASE WHEN i%720<360 THEN 2600 ELSE 4085 END,'soil_raw',1270+i%1991) FROM seq`, n-1, at-7*day, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"rain_state", "soil_relative_percent", "soil_raw&pairs=1"} {
		start := time.Now()
		body := request(t, a, fmt.Sprintf("history?node=duo-s-01&field=%s&from=%d&to=%d", field, at-7*day, at), 200)
		elapsed := time.Since(start)
		var data []bucket
		if json.Unmarshal([]byte(body), &data) != nil || len(data) < 500 || len(data) > 501 {
			t.Fatal(len(data))
		}
		if strings.Contains(field, "pairs=1") {
			for _, b := range data {
				if len(b.Pairs) < 1 || len(b.Pairs) > 6 {
					t.Fatal("unbounded or missing comparison data", len(b.Pairs))
				}
			}
		}
		t.Log(field, n, elapsed, len(body), "bytes", len(data), "buckets")
	}
}
func TestProfilesAndIsolation(t *testing.T) {
	a := calibratedService(t)
	b, _ := os.ReadFile("deploy/calibration.example.json")
	config := strings.TrimSpace(string(b))
	next := strings.NewReplacer(`"version": 1`, `"version": 2`, "1970-01-01T00:00:00Z", "1970-01-01T00:16:50Z", "3260", "3000").Replace(config)
	parse := func(v string) (calibration.Catalog, error) {
		return calibration.Parse(strings.NewReader(strings.TrimSuffix(config, "]") + "," + strings.TrimPrefix(v, "[")))
	}
	if _, e := parse(config); e == nil {
		t.Fatal("duplicate")
	}
	c, e := parse(next)
	if e != nil {
		t.Fatal(e)
	}
	a.profiles = c
	for i := 0; i < 4; i++ {
		put(t, a.db, observation(t, 1000000, i, 2600))
	}
	body := request(t, a, "export.csv?node=duo-s-01&field=rain_state&from=1000000&to=1020000", 200)
	records, _ := csv.NewReader(strings.NewReader(body)).ReadAll()
	if records[2][13] != "Wet" || records[3][13] != "" || records[3][14] != "2" || records[4][13] != "Wet" {
		t.Fatal(body)
	}
	if c.At("duo-s-01", "soil", 1009999).RelativeSoil(2265) != 50 || c.At("duo-s-01", "soil", 1010000).RelativeSoil(2265) == 50 {
		t.Fatal("effective boundary")
	}
	a.profiles["other"] = a.profiles["duo-s-01"]
	other := observation(t, 1000000, 2, 2600)
	other.node = "other"
	put(t, a.db, other)
	if body := request(t, a, "history?node=other&field=rain_state&from=1000000&to=1020000", 200); !strings.Contains(body, `"low":null`) {
		t.Fatal(body)
	}
	if body := request(t, a, "nodes", 200); strings.Contains(body, `"value":"Wet"`) {
		t.Fatal("stale rain", body)
	}
	a.profiles = nil
	if body := request(t, a, "nodes", 200); strings.Contains(body, "derived") {
		t.Fatal("disabled", body)
	}
}

func TestDryRequiresFreshValidRain(t *testing.T) {
	a := calibratedService(t)
	base := now() - 30000
	for i := 0; i < 7; i++ {
		put(t, a.db, observation(t, base, i, 4085))
	}
	check := func(dry bool) {
		t.Helper()
		body := request(t, a, "nodes", 200)
		if strings.Contains(body, `"value":"Dry"`) != dry || !strings.Contains(body, `"value":50`) {
			t.Fatal(body)
		}
	}
	check(true)
	h := fixture(t, "gateway_health")
	h.at = base + 30000
	h.seen = h.at
	put(t, a.db, h)
	check(false) // Only the rain field is flagged stale in the shared HEALTH fixture.
	invalid := observation(t, base, 7, -1)
	invalid.at = h.at + 1
	invalid.seen = invalid.at
	put(t, a.db, invalid)
	check(false)
}

func TestRainRangeIndependence(t *testing.T) {
	a := calibratedService(t)
	const base = 1000000
	for i, raw := range []int{4085, 4085, 4085, 4085, 4085, 4085, 2600, -1, 2600, 2600, 3400, 4085, 4085, 4085, 4085, 4085, 4085, 3300} {
		put(t, a.db, observation(t, base, i, raw))
	}
	export := func(from int) [][]string {
		t.Helper()
		body := request(t, a, fmt.Sprintf("export.csv?node=duo-s-01&field=rain_raw&from=%d&to=1100000", from), 200)
		rows, e := csv.NewReader(strings.NewReader(body)).ReadAll()
		if e != nil {
			t.Fatal(e)
		}
		return rows[1:]
	}
	full := export(base)
	for i, want := range full {
		got := export(base + i*5000)
		if got[0][13] != want[13] {
			t.Fatalf("window %d: got %q, want %q", i, got[0][13], want[13])
		}
	}
}
