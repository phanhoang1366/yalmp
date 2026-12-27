package main

import (
	"context"
	"slices"
	"slopewatch/internal/calibration"
)

type soilReferences struct {
	Dry         int   `json:"dry"`
	Wet         int   `json:"wet"`
	Provisional bool  `json:"provisional"`
	First       int64 `json:"first"`
}

// Retain exact pairs at the endpoints and both signals' extrema. Independent
// minima may be minutes apart, so they cannot be used to compute a difference.
type soilPair struct {
	At            int64  `json:"at"`
	Raw           *int   `json:"raw"`
	Filtered      *int   `json:"filtered"`
	RawRange      string `json:"raw_range,omitempty"`
	FilteredRange string `json:"filtered_range,omitempty"`
	Break         bool   `json:"break,omitempty"`
	segment       int
}
type soilExtrema struct {
	first, last, rawMin, rawMax, filteredMin, filteredMax *soilPair
}

func (x *soilExtrema) add(p *soilPair) {
	if x.first == nil {
		x.first = p
	}
	x.last = p
	if p.Raw != nil {
		if x.rawMin == nil || *p.Raw < *x.rawMin.Raw {
			x.rawMin = p
		}
		if x.rawMax == nil || *p.Raw > *x.rawMax.Raw {
			x.rawMax = p
		}
	}
	if p.Filtered != nil {
		if x.filteredMin == nil || *p.Filtered < *x.filteredMin.Filtered {
			x.filteredMin = p
		}
		if x.filteredMax == nil || *p.Filtered > *x.filteredMax.Filtered {
			x.filteredMax = p
		}
	}
}

func (x *soilExtrema) flush(b *bucket, previous *int) {
	if x.first == nil {
		return
	}
	points := []*soilPair{x.first, x.last, x.rawMin, x.rawMax, x.filteredMin, x.filteredMax}
	points = slices.DeleteFunc(points, func(p *soilPair) bool { return p == nil })
	slices.SortStableFunc(points, func(a, b *soilPair) int { return int(a.At - b.At) })
	for _, p := range slices.Compact(points) {
		p.Break = p.segment != *previous
		*previous = p.segment
		b.Pairs = append(b.Pairs, *p)
	}
	*x = soilExtrema{}
}

func (a *app) soilHistory(ctx context.Context, node, field string, from, to, width int64, pairs bool) ([]bucket, error) {
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	f := a.intervals[node].soilFilter(false, 0)
	d := evaluator{profiles: a.profiles, node: node, sensor: "soil"}
	out := []bucket{}
	var extrema soilExtrema
	var previous, segment int
	var b *bucket
	e = a.soilRows(ctx, tx, node, &f, from, to, func(p soilReading, s soilSignal, profile *calibration.Profile) {
		at := p.at
		start := at / width * width
		version := 0
		if profile != nil {
			version = profile.Version
		}
		if b == nil || b.At != start || b.Version != version {
			if b != nil {
				extrema.flush(b, &previous)
			}
			out = append(out, bucket{At: start, Version: version})
			b = &out[len(out)-1]
			if profile != nil {
				b.Soil = &soilReferences{*profile.Dry, *profile.Wet, *profile.Provisional, at}
			}
		}
		b.End = at
		b.Break = b.Break || segment != f.segment
		segment = f.segment
		if pairs {
			pair := &soilPair{At: at, Raw: p.raw, Filtered: s.Filtered, segment: segment}
			if p.raw != nil {
				pair.RawRange = profile.SoilRange(float64(*p.raw)).Status
			}
			if s.Filtered != nil {
				pair.FilteredRange = profile.SoilRange(float64(*s.Filtered)).Status
			}
			extrema.add(pair)
		}
		input := s.Filtered
		if field == "soil_raw" {
			input = p.raw
		}
		if input == nil || field == "soil_relative_percent" && profile == nil {
			b.Missing++
			return
		}
		value := float64(*input)
		diagnostic := profile.SoilRange(value)
		b.Outside = b.Outside || diagnostic.Clamped
		if field == "soil_relative_percent" {
			v := d.observe(at, input)
			b.Outside = b.Outside || v.Outside
			value = v.Value.(float64)
		}
		if b.Low == nil || value < *b.Low {
			b.Low = &value
			b.LowAt = &at
			b.LowRange = diagnostic.Status
		}
		if b.High == nil || value > *b.High {
			b.High = &value
			b.HighAt = &at
			b.HighRange = diagnostic.Status
		}
	})
	if b != nil {
		extrema.flush(b, &previous)
	}
	return out, e
}
