package main

import (
	"context"
	"database/sql"
	"slices"
	"slopewatch/internal/calibration"
)

type envPoint struct {
	at         int64
	soil, rain *calibration.Profile
	moisture   float64
	filtered   int
	soilOK     bool
	quality    string
	plate      calibration.State
}
type envSeries struct {
	through int64
	since   int64
	points  []envPoint
	high    int64
	plate   calibration.Plate
	filter  soilFilter
}

// A cursor on the SQLite row id also sees late arrivals. Rebuild in source
// order on backfill because a changed plate transition can affect every successor.
func (a *app) series(ctx context.Context, tx *sql.Tx, node string, end, since, cutoff int64) ([]envPoint, error) {
	if a.envCache == nil {
		a.envCache = map[string]*envSeries{}
	}
	x := a.envCache[node]
	if x != nil && (x.since != since || cutoff < x.through) {
		x = nil
	}
	var high int64
	if e := tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM readings").Scan(&high); e != nil {
		return nil, e
	}
	// A fresh plate observation may predate the most recent ENV packet.
	oldest := end - day - a.intervals[node].limit("ENV")
	from := max(oldest, since)
	if x != nil && len(x.points) > 0 {
		last := x.points[len(x.points)-1].at
		var late bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readings NOT INDEXED WHERE id>? AND node=? AND kind='ENV' AND suspect=0 AND repeated=0 AND at<=?)`, x.high, node, last).Scan(&late); e != nil {
			return nil, e
		}
		if late || end < last || high < x.high || last < from {
			x = nil
		} else {
			from = last + 1
		}
	}
	if x == nil {
		d, e := a.prepareCalibrationSince(ctx, tx, node, "rain", from, since, cutoff)
		if e != nil {
			return nil, e
		}
		x = &envSeries{plate: d.plate, since: since, filter: a.intervals[node].soilFilter(true, since)}
		x.filter.cutoff = cutoff
		if e = a.soilRows(ctx, tx, node, &x.filter, from, from, nil); e != nil {
			return nil, e
		}
	}
	cacheable := true
	if from <= end {
		rows, e := tx.QueryContext(ctx, `SELECT `+soilColumns+","+soilLate+`,
			rain_raw,json_type(data,'$.soil_raw') IS NOT NULL,json_type(data,'$.rain_raw') IS NOT NULL
			FROM readings r WHERE node=? AND kind='ENV' AND suspect=0 AND repeated=0
			AND at BETWEEN ? AND ? ORDER BY at,extended,id`, x.filter.step, cutoff, cutoff, node, from, end)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		plate := x.plate
		filter := x.filter
		filter.turns = slices.Clone(filter.turns)
		points := x.points
		for rows.Next() {
			var p envPoint
			var soil soilReading
			var rain *int
			var hasSoil, hasRain bool
			if e = soil.scan(rows, &rain, &hasSoil, &hasRain); e != nil {
				return nil, e
			}
			if soil.seen > cutoff {
				cacheable = false
				continue
			}
			if !hasSoil && !hasRain {
				continue
			}
			p.at = soil.at
			if hasSoil {
				p.soil = a.profiles.At(node, "soil", p.at)
				signal := filter.observe(soil, p.soil)
				p.quality = signal.Quality
				if p.soil != nil && signal.Quality == "good" {
					p.moisture = p.soil.RelativeSoil(*signal.Filtered)
					p.filtered = *signal.Filtered
					p.soilOK = true
				}
			}
			if hasRain {
				p.rain = a.profiles.At(node, "rain", p.at)
				p.plate = plate.Observe(p.rain, p.at, rain)
			}
			points = append(points, p)
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
		x.points = points
		x.plate = plate
		x.filter = filter
	}
	for len(x.points) > 0 && x.points[0].at < oldest {
		x.points = x.points[1:]
	}
	x.high = high
	x.through = cutoff
	if cacheable {
		a.envCache[node] = x
	} else {
		delete(a.envCache, node)
	}
	return x.points, nil
}
func envWindow(points []envPoint, sec, step int64, minimum float64, soil bool) object {
	last := points[len(points)-1]
	from := last.at - sec*1000
	start, _ := slices.BinarySearchFunc(points, from, func(p envPoint, x int64) int { return int(p.at - x) })
	c := coverage{Seconds: sec}
	var covered, wet int64
	var left, right []float64
	var prev envPoint
	var prevOK bool
	gap := step + step/2
	if !soil {
		gap = min(gap, last.rain.MaxGap)
	}
	edge := min(60000, sec*100)
	for _, p := range points[start:] {
		if soil && p.soil == nil || !soil && p.rain == nil {
			continue
		}
		ok := p.soilOK && p.soil == last.soil
		if !soil {
			ok = p.rain == last.rain && p.plate != calibration.Unknown
		}
		if ok {
			c.Valid++
			covered += min(step, p.at-max(from, prev.at))
			if p.at-from < edge {
				left = append(left, p.moisture)
			}
			if last.at-p.at < edge {
				right = append(right, p.moisture)
			}
			if prevOK && p.at-prev.at <= gap && p.plate == calibration.Wet && prev.plate == calibration.Wet {
				wet += p.at - prev.at
			}
		} else {
			c.Invalid++
		}
		prev = p
		prevOK = ok
	}
	c.finish(covered, last.at-points[0].at, step, minimum)
	profile := last.rain
	if soil {
		profile = last.soil
	}
	if profile.Effective.UnixMilli() > from {
		c.State = "profile_changed"
	} else if soil && c.State == "available" && (len(left) < 3 || len(right) < 3) {
		c.State = "insufficient_coverage"
	}
	o := object{"quality": c}
	if c.State == "available" {
		if soil {
			o["change_pp"] = median(right) - median(left)
		} else {
			o["wet_s"] = float64(wet) / 1000
		}
	}
	return o
}
func (a *app) environment(ctx context.Context, tx *sql.Tx, n member, r object, t int64) (object, error) {
	node := n.ID
	if r == nil || len(a.profiles[node]) == 0 {
		return nil, nil
	}
	data, _ := r["fields"].(fieldSet)
	flags, _ := r["field_stale"].(object)
	step := a.intervals[node].Env * 1000
	if step == 0 {
		step = 5000
	}
	var out object
	var series []envPoint
	for _, sensor := range []string{"soil", "rain"} {
		field, ok := data[sensor+"_raw"]
		if !ok {
			continue
		}
		end := field.At
		p := a.profiles.At(node, sensor, end)
		if p == nil {
			continue
		}
		if out == nil {
			out = object{}
		}
		v := object{"at": end, "profile": p, "state": "stale"}
		out[sensor] = v
		if end < n.since {
			v["state"] = "awaiting_measurement"
			continue
		}
		if flags[sensor+"_raw"] == true {
			continue
		}
		if series == nil {
			var e error
			series, e = a.series(ctx, tx, node, r["at"].(int64), n.since, t)
			if e != nil {
				return nil, e
			}
		}
		v["state"] = "invalid"
		points := series
		for len(points) > 0 {
			first := points[0]
			if first.at >= end-day && (sensor == "soil" && first.soil != nil || sensor == "rain" && first.rain != nil) {
				break
			}
			points = points[1:]
		}
		for len(points) > 0 {
			last := points[len(points)-1]
			if last.at <= end && (sensor == "soil" && last.soil != nil || sensor == "rain" && last.rain != nil) {
				break
			}
			points = points[:len(points)-1]
		}
		if len(points) == 0 {
			continue
		}
		last := points[len(points)-1]
		if sensor == "soil" {
			v["state"] = last.quality
			if !last.soilOK {
				continue
			}
			v["state"] = "available"
			v["percent"] = last.moisture
			v["calibration_range"] = last.soil.SoilRange(float64(last.filtered))
			for key, sec := range map[string]int64{"10m": 600, "1h": 3600, "6h": 21600} {
				v[key] = envWindow(points, sec, step, a.inventory.Settings.Minimum, true)
			}
		} else {
			if last.plate != calibration.Unknown {
				v["state"] = "available"
				v["plate"] = last.plate
				start := end
				if last.plate == calibration.Wet {
					for i := len(points) - 2; i >= 0; i-- {
						x := points[i]
						if x.rain == nil {
							continue
						}
						if x.plate != calibration.Wet || x.rain != p || start-x.at > min(p.MaxGap, step+step/2) {
							break
						}
						start = x.at
					}
					v["lower_bound"] = start == points[0].at
				}
				v["continuous_s"] = float64(end-start) / 1000
			}
			v["1h"] = envWindow(points, 3600, step, a.inventory.Settings.Minimum, false)
			v["24h"] = envWindow(points, 86400, step, a.inventory.Settings.Minimum, false)
		}
	}
	return out, nil
}
