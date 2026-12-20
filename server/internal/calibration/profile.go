// Package calibration interprets raw gateway observations at their source times.
package calibration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Profile struct {
	Node         string    `json:"node"`
	Sensor       string    `json:"sensor"`
	Version      int       `json:"version"`
	Effective    time.Time `json:"effective_at"`
	Reference    string    `json:"reference"`
	Provisional  *bool     `json:"provisional"`
	Method       string    `json:"method"`
	Dry          *int      `json:"dry_adc"`
	Wet          *int      `json:"wet_adc"`
	WetThreshold int       `json:"wet_threshold,omitempty"`
	DryThreshold int       `json:"dry_threshold,omitempty"`
	WetSamples   int       `json:"wet_samples,omitempty"`
	DrySamples   int       `json:"dry_samples,omitempty"`
	MaxGap       int64     `json:"max_gap_ms,omitempty"`
}

type Catalog map[string]map[string][]*Profile

func Load(path string) (Catalog, error) {
	if path == "" {
		return nil, nil
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return Parse(f)
}

func Parse(r io.Reader) (Catalog, error) {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	var profiles []*Profile
	if e := d.Decode(&profiles); e != nil {
		return nil, e
	}
	if d.Decode(new(any)) != io.EOF || profiles == nil {
		return nil, errors.New("expected one JSON profile array")
	}
	out := Catalog{}
	for i, p := range profiles {
		if p == nil || !p.valid() {
			return nil, fmt.Errorf("invalid calibration profile %d", i+1)
		}
		if out[p.Node] == nil {
			out[p.Node] = map[string][]*Profile{}
		}
		series := out[p.Node][p.Sensor]
		if len(series) > 0 {
			prev := series[len(series)-1]
			if p.Version <= prev.Version || !p.Effective.After(prev.Effective) {
				return nil, fmt.Errorf("profile %d must advance both version and effective_at", i+1)
			}
		}
		out[p.Node][p.Sensor] = append(series, p)
	}
	return out, nil
}

var id = regexp.MustCompile("^[A-Za-z0-9_.-]{1,64}$")

func (p Profile) valid() bool {
	if !id.MatchString(p.Node) || p.Version < 1 || p.Effective.IsZero() || p.Effective.UnixMilli() < 0 || p.Effective.Nanosecond()%1000000 != 0 || strings.TrimSpace(p.Reference) == "" || p.Provisional == nil || p.Dry == nil || p.Wet == nil || *p.Wet < 0 || *p.Dry > 4095 || *p.Wet >= *p.Dry {
		return false
	}
	switch p.Sensor {
	case "soil":
		return p.Method == "linear" && p.WetThreshold == 0 && p.DryThreshold == 0 && p.WetSamples == 0 && p.DrySamples == 0 && p.MaxGap == 0
	case "rain":
		return p.Method == "hysteresis" && *p.Wet <= p.WetThreshold && p.WetThreshold < p.DryThreshold && p.DryThreshold <= *p.Dry && p.WetSamples > 0 && p.DrySamples > 0 && p.MaxGap > 0
	}
	return false
}

func (c Catalog) At(node, sensor string, at int64) *Profile {
	series := c[node][sensor]
	i := sort.Search(len(series), func(i int) bool { return series[i].Effective.UnixMilli() > at })
	if i == 0 {
		return nil
	}
	return series[i-1]
}

func (p *Profile) Outside(raw int) bool { return raw < *p.Wet || raw > *p.Dry }

// RelativeSoil is an instrument response, not a soil water fraction.
func (p *Profile) RelativeSoil(raw int) float64 {
	return math.Max(0, math.Min(100, 100*float64(raw-*p.Dry)/float64(*p.Wet-*p.Dry)))
}
