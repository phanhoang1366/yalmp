package main

import (
	"context"
	"database/sql"
	"slopewatch/internal/calibration"
)

var derivedFields = map[string]string{"soil_relative_percent": "soil", "soil_filtered": "soil", "rain_state": "rain"}
var derivedNames = map[string]string{"soil": "soil_relative_percent", "rain": "rain_state"}

type derived struct {
	Profile *calibration.Profile `json:"profile"`
	Value   any                  `json:"value"`
	Outside bool                 `json:"out_of_range"`
}

type evaluator struct {
	profiles     calibration.Catalog
	node, sensor string
	plate        calibration.Plate
}

func (d *evaluator) observe(at int64, raw *int) derived {
	p := d.profiles.At(d.node, d.sensor, at)
	result := derived{Profile: p}
	if p == nil {
		return result
	}
	if raw != nil {
		result.Outside = p.Outside(*raw)
	}
	if d.sensor == "rain" {
		if state := d.plate.Observe(p, at, raw); state != calibration.Unknown {
			result.Value = state
		}
	} else if raw != nil {
		result.Value = p.RelativeSoil(*raw)
	}
	return result
}

const plateRows = `SELECT at,rain_raw FROM readings WHERE node=? AND kind='ENV' AND json_type(data,'$.rain_raw') IS NOT NULL AND suspect=0 AND repeated=0 AND at>=? AND at<? AND seen<=?`

// A complete run of identical threshold tests is decisive in either scan
// direction. Find the newest one, then replay forward from its earliest row.
// No fixed lookback is safe: a neutral band can last indefinitely.
func (a *app) anchor(ctx context.Context, tx *sql.Tx, node string, before, cutoff int64) (int64, calibration.State, error) {
	p := a.profiles.At(node, "rain", before-1)
	if p == nil {
		return before, calibration.Unknown, nil
	}
	start := p.Effective.UnixMilli()
	rows, e := tx.QueryContext(ctx, plateRows+" ORDER BY at DESC,extended DESC,id DESC", node, start, before, cutoff)
	if e != nil {
		return 0, "", e
	}
	defer rows.Close()
	var reverse calibration.Plate
	for rows.Next() {
		var at int64
		var raw *int
		if e = rows.Scan(&at, &raw); e != nil {
			return 0, "", e
		}
		if state := reverse.Observe(p, -at, raw); state != calibration.Unknown {
			return at, state, nil
		}
	}
	return start, calibration.Unknown, rows.Err()
}

func (a *app) prepareCalibration(ctx context.Context, tx *sql.Tx, node, sensor string, from int64) (*evaluator, error) {
	return a.prepareCalibrationSince(ctx, tx, node, sensor, from, 0, allCommitted)
}

func (a *app) prepareCalibrationSince(ctx context.Context, tx *sql.Tx, node, sensor string, from, since, cutoff int64) (*evaluator, error) {
	d := &evaluator{profiles: a.profiles, node: node, sensor: sensor}
	if sensor != "rain" {
		return d, nil
	}
	p := a.profiles.At(node, sensor, from)
	if p == nil || p.Effective.UnixMilli() == from || from <= since {
		return d, nil
	}
	start, _, e := a.anchor(ctx, tx, node, from, cutoff)
	if e != nil {
		return nil, e
	}
	rows, e := tx.QueryContext(ctx, plateRows+" ORDER BY at,extended,id", node, max(start, since), from, cutoff)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var raw *int
		if e = rows.Scan(&at, &raw); e != nil {
			return nil, e
		}
		d.plate.Observe(p, at, raw)
	}
	return d, rows.Err()
}

func (a *app) calibrateLatest(ctx context.Context, tx *sql.Tx, node string, r object, since int64, last object) error {
	data, _ := r["fields"].(fieldSet)
	fields, _ := r["field_stale"].(object)
	values := map[string]derived{}
	// A sparse publisher may continue sending other channels after the
	// last soil reading has aged out of the field lookup.
	if _, ok := data["soil_raw"]; !ok && last["soil_raw"] != nil {
		filter := a.intervals[node].soilFilter(true, since)
		r["soil"] = soilSignal{Quality: "stale", Required: soilWindow, Swing: soilSwing, Period: filter.period}
		if p := a.profiles.At(node, "soil", last["soil_raw"].(int64)); p != nil {
			values["soil_relative_percent"] = derived{Profile: p}
		}
	}
	for _, sensor := range []string{"soil", "rain"} {
		f, ok := data[sensor+"_raw"]
		if !ok {
			continue
		}
		at := f.At
		p := a.profiles.At(node, sensor, at)
		if sensor == "soil" {
			filter := a.intervals[node].soilFilter(true, since)
			s := soilSignal{Quality: "insufficient", Required: soilWindow, Swing: soilSwing, Period: filter.period}
			err := a.soilRows(ctx, tx, node, &filter, at, at+1, func(row soilReading, signal soilSignal, profile *calibration.Profile) {
				s = signal
				if row.raw != nil {
					s.RawRange = profile.SoilRange(float64(*row.raw)).Status
				}
				if s.Filtered != nil {
					d := profile.SoilRange(float64(*s.Filtered))
					s.Range = &d
				}
			})
			if err != nil {
				return err
			}
			if fields["soil_raw"] == true {
				s.Quality = "stale"
			}
			r["soil"] = s
			if p != nil {
				d := evaluator{profiles: a.profiles, node: node, sensor: sensor}
				values[derivedNames[sensor]] = d.observe(at, s.Filtered)
			}
			continue
		}
		if p == nil {
			continue
		}
		v := derived{Profile: p}
		if f.Value != nil {
			raw := int(*f.Value)
			v.Outside = p.Outside(raw)
			if r["stale"] != true && fields["rain_raw"] != true {
				_, state, e := a.anchor(ctx, tx, node, at+1, allCommitted)
				if e != nil {
					return e
				}
				if state != calibration.Unknown {
					v.Value = state
				}
			}
		}
		values[derivedNames[sensor]] = v
	}
	if len(values) > 0 {
		r["derived"] = values
	}
	return nil
}

type step struct {
	At    int64    `json:"at"`
	Value *float64 `json:"value"`
}

func (a *app) plateHistory(ctx context.Context, node string, from, to, width int64) ([]bucket, error) {
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	d, e := a.prepareCalibration(ctx, tx, node, "rain", from)
	if e != nil {
		return nil, e
	}
	rows, e := tx.QueryContext(ctx, plateRows+" ORDER BY at,extended,id", node, from, to, allCommitted)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []bucket{}
	var previous int64
	for rows.Next() {
		var at int64
		var raw *int
		if e = rows.Scan(&at, &raw); e != nil {
			return nil, e
		}
		v := d.observe(at, raw)
		start := at / width * width
		version := 0
		if v.Profile != nil {
			version = v.Profile.Version
		}
		if len(out) == 0 || out[len(out)-1].At != start || out[len(out)-1].Version != version {
			out = append(out, bucket{At: start, Version: version})
		}
		b := &out[len(out)-1]
		b.End = at
		b.Outside = b.Outside || v.Outside
		var value *float64
		if x, ok := v.Value.(calibration.State); ok {
			num := 0.0
			if x == calibration.Wet {
				num = 1
			}
			value = &num
		}
		if previous > 0 && v.Profile != nil && at-previous > v.Profile.MaxGap {
			b.Steps = append(b.Steps, step{At: at})
		}
		b.addStep(at, value)
		previous = at
		if value == nil {
			b.Missing++
			continue
		}
		if b.Low == nil || *value < *b.Low {
			b.Low = value
			b.LowAt = &at
		}
		if b.High == nil || *value > *b.High {
			b.High = value
			b.HighAt = &at
		}
	}
	return out, rows.Err()
}

// Keep the endpoints of each constant run. A wet pulse in a dry bucket
// must survive even if both the first and last observations are dry.
func (b *bucket) addStep(at int64, value *float64) {
	n := len(b.Steps)
	if n > 0 && value == nil && b.Steps[n-1].Value == nil {
		return
	}
	if n >= 2 && value != nil {
		a, z := b.Steps[n-2].Value, b.Steps[n-1].Value
		if a != nil && z != nil && *a == *z && *z == *value {
			b.Steps[n-1].At = at
			return
		}
	}
	b.Steps = append(b.Steps, step{At: at, Value: value})
}
