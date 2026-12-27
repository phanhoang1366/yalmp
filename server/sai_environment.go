package main

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"slopewatch/internal/calibration"
)

// The day cache supports charts and endpoint deltas. SAI also needs source
// identity, receipt times, per-channel capture ages and commit order.
type saiReading struct {
	soilReading
	id int64
}

func (a *app) scoreEnvironment(ctx context.Context, tx *sql.Tx, out *saiNode, n member, t int64, latest object, soil, rain bool) error {
	p := a.scoring
	fields, _ := latest["fields"].(fieldSet)
	stale, _ := latest["field_stale"].(object)
	eligible := func(key, sensor string, supported bool) *calibration.Profile {
		if !supported {
			return nil
		}
		profile := a.profiles.At(n.ID, sensor, t)
		field, present := fields[sensor+"_raw"]
		reason := ""
		switch {
		case !present:
			reason = "no_readings"
		case profile == nil:
			reason = "uncalibrated"
		case field.At-field.Age < n.since:
			reason = "awaiting_measurement"
		case stale[sensor+"_raw"] == true:
			reason = "stale"
		case field.At-field.Age < profile.Effective.UnixMilli():
			reason = "profile_changed"
		case field.Value == nil:
			reason = "invalid"
		default:
			return profile
		}
		f := p.missing(key, reason)
		f.Calibration = profile
		out.Features[key] = f
		return nil
	}
	s, r := eligible("S", "soil", soil), eligible("R", "rain", rain)
	if s == nil && r == nil {
		return nil
	}
	filter := a.intervals[n.ID].soilFilter(true, n.since)
	rainFrom := max(n.since, t-(p.Wet+p.PlateLookback)*1000)
	soilFrom := max(t-(p.Soil+3600)*1000, filter.start(t-p.Soil*1000))
	from := min(rainFrom, soilFrom)
	if r == nil {
		from = soilFrom
	}
	if s == nil {
		from = rainFrom
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+soilColumns+`,0,r.id,json_type(data,'$.soil_raw') IS NOT NULL,
 rain_raw,json_type(data,'$.rain_raw') IS NOT NULL,coalesce(CAST((data->>'rain_raw_age_s')*1000 AS INTEGER),0)
 FROM readings r WHERE node=? AND kind='ENV' AND suspect=0 AND repeated=0
 AND at BETWEEN ? AND ? AND seen BETWEEN ? AND ? ORDER BY at,extended,id`, n.ID, from, t, n.since, t)
	if err != nil {
		return err
	}
	defer rows.Close()
	var soilRows, rainRows []saiReading
	for rows.Next() {
		var x saiReading
		var raw *int
		var hasSoil, hasRain bool
		var age int64
		if err = x.scan(rows, &x.id, &hasSoil, &raw, &hasRain, &age); err != nil {
			return err
		}
		if s != nil && hasSoil && x.at >= soilFrom {
			soilRows = append(soilRows, x)
		}
		if r != nil && hasRain && x.at >= rainFrom {
			x.raw, x.age = raw, age
			rainRows = append(rainRows, x)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if s != nil {
		out.Features["S"] = p.soilEvidence(currentStream(soilRows, s, n.since), s, filter, t)
	}
	if r != nil {
		out.Features["R"] = p.wetEvidence(currentStream(rainRows, r, n.since), r, t, filter.step)
	}
	return nil
}

// Resolve late inserts per channel before cutting at the latest boot.
// Packets may contain independent or cached measurements.
func currentStream(rows []saiReading, cal *calibration.Profile, since int64) []soilReading {
	var series []soilReading
	minID := int64(math.MaxInt64)
	for i := len(rows) - 1; i >= 0; i-- {
		x := rows[i]
		if x.id > minID {
			continue
		}
		if len(series) > 0 {
			next := series[len(series)-1]
			if x.at == next.at {
				continue
			}
			if x.session != next.session || x.gateway != next.gateway || x.mode != next.mode {
				break
			}
		}
		minID = x.id
		if x.at-x.age >= max(since, cal.Effective.UnixMilli()) {
			series = append(series, x.soilReading)
		}
	}
	slices.Reverse(series)
	return series
}

func (p saiProfile) soilEvidence(rows []soilReading, cal *calibration.Profile, filter soilFilter, t int64) saiFeature {
	level := missingMetric("S_level", "insufficient")
	var diagnostic calibration.SoilRange
	var points []saiPoint
	for _, x := range rows {
		at := x.at - x.age
		level = missingMetric("S_level", "delayed")
		if at < filter.since || x.seen-at > filter.step {
			continue
		}
		signal := filter.observe(x, cal)
		level.At, level.Samples, level.Quality = at, signal.Samples, signal.Quality
		if signal.Quality != "good" || signal.Filtered == nil {
			points = nil
			continue
		}
		value := cal.RelativeSoil(*signal.Filtered)
		diagnostic = cal.SoilRange(float64(*signal.Filtered))
		level.measure(value, p.Curves["S_level"])
		points = appendSAI(points, saiPoint{at, x.seen, value}, int64(p.EnvGap*float64(filter.step)))
	}
	trend := p.trend("S_trend", points, t, p.Soil, filter.step, 0)
	if !level.Available {
		trend = missingMetric("S_trend", level.Quality)
	}
	f := p.soilFeature(level, trend, cal)
	if level.Available {
		f.Range = &diagnostic
		f.clock = environmentClock(filter.last, filter.step, cal.Version)
	}
	return f
}

func environmentClock(x soilReading, step int64, version int) evidenceClock {
	return evidenceClock{At: x.at - x.age, Seen: x.seen, Session: x.session, Gateway: x.gateway, Mode: x.mode, Step: step, Revision: version}
}

func (p saiProfile) wetEvidence(rows []soilReading, cal *calibration.Profile, t, step int64) saiFeature {
	from := t - p.Wet*1000
	gap := min(cal.MaxGap, int64(p.EnvGap*float64(step)))
	d := saiDuration{from: from, step: step, gap: gap}
	reason := ""
	var plate calibration.Plate
	var tick int64
	var last soilReading
	for _, x := range rows {
		at := x.at - x.age
		if x.seen-at > step || x.age > step {
			reason = "delayed"
			continue
		}
		if d.last != 0 && (at <= d.last || x.tick-x.age <= tick) {
			continue
		}
		state := plate.Observe(cal, at, x.raw)
		reason = ""
		if state == calibration.Unknown {
			reason = "unknown_plate"
		}
		d.add(at, x.seen, state != calibration.Unknown, state == calibration.Wet)
		last = x
		tick = x.tick - x.age
	}
	f := p.duration("R", reason, d, p.Wet)
	if f.Available {
		f.clock = environmentClock(last, step, cal.Version)
	}
	f.Calibration = cal
	return f
}
