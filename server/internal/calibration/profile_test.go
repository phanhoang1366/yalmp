package calibration

import (
	"os"
	"strings"
	"testing"
)

func TestReferences(t *testing.T) {
	c, e := Load("../../deploy/calibration.example.json")
	if e != nil {
		t.Fatal(e)
	}
	if c.At("other", "rain", 0) != nil || c.At("duo-s-01", "rain", -1) != nil {
		t.Fatal("unexpected profile")
	}
	p := c.At("duo-s-01", "soil", 0)
	for raw, want := range map[int]float64{3260: 0, 2862: 20, 2464: 40, 2265: 50, 2066: 60, 1668: 80, 1270: 100, 4095: 0, 0: 100} {
		if got := p.RelativeSoil(raw); got != want || p.Outside(raw) != (raw == 4095 || raw == 0) {
			t.Errorf("raw %d got %v", raw, got)
		}
	}
	var plate Plate
	rain := c.At("duo-s-01", "rain", 0)
	for i, adc := range []int{4085, 2600, 2140, 1950, 1820} {
		want := Unknown
		if i >= 2 {
			want = Wet
		}
		if got := plate.Observe(rain, int64(i)*5000, &adc); got != want {
			t.Fatal(i, got)
		}
	}
}
func TestReject(t *testing.T) {
	b, e := os.ReadFile("../../deploy/calibration.example.json")
	if e != nil {
		t.Fatal(e)
	}
	for _, pair := range [][2]string{{"3260", "1270"}, {"3260", "4096"}, {"1270", "-1"}, {"3000", "3900"}, {"3800", "3000"}, {"wet_adc", "unknown"}, {"linear", "invalid"}, {"1970-01-01T00:00:00Z", ""}, {"\"dry_samples\": 6", "\"dry_samples\": 0"}, {"\"max_gap_ms\": 15000", "\"max_gap_ms\": 0"}} {
		if _, e := Parse(strings.NewReader(strings.ReplaceAll(string(b), pair[0], pair[1]))); e == nil {
			t.Errorf("accepted %v", pair)
		}
	}
}
func TestConfirmation(t *testing.T) {
	c, _ := Load("../../deploy/calibration.example.json")
	p := c.At("duo-s-01", "rain", 0)
	var r Plate
	var at int64
	check := func(adc int, want State) {
		t.Helper()
		at += 5000
		var v *int
		if adc >= 0 {
			v = &adc
		}
		if got := r.Observe(p, at, v); got != want {
			t.Fatalf("%d ms, %d: got %q want %q", at, adc, got, want)
		}
	}
	for range 5 {
		check(3800, Unknown)
	}
	check(3800, Dry)
	check(3000, Dry)
	check(3001, Dry)
	check(3000, Dry)
	check(-1, Unknown)
	check(3000, Dry)
	at += 11000
	check(3000, Dry)
	check(3000, Wet)
	for range 5 {
		check(3800, Wet)
	}
	check(3799, Wet)
	for range 5 {
		check(4085, Wet)
	}
	check(3800, Dry)
	next := *p
	next.Version++
	p = &next
	check(3300, Unknown)
}
