package main

import (
	"context"
	"database/sql"
	"slices"
)

type coverage struct {
	State    string  `json:"state"`
	Seconds  int64   `json:"seconds"`
	Fraction float64 `json:"coverage"`
	Valid    int     `json:"valid"`
	Invalid  int     `json:"invalid"`
}

func (c *coverage) finish(covered, span, step int64, minimum float64) {
	duration := c.Seconds * 1000
	c.Fraction = float64(covered) / float64(duration)
	c.State = "available"
	if span+step < duration {
		c.State = "insufficient_history"
	} else if c.Fraction < minimum {
		c.State = "insufficient_coverage"
	}
}
func median(x []float64) float64 {
	slices.Sort(x)
	n := len(x)
	return (x[n/2] + x[(n-1)/2]) / 2
}
func motionWindow(points []motionPoint, b *reference, s settings, seconds int64) object {
	last := points[len(points)-1]
	from := last.at - seconds*1000
	c := coverage{Seconds: seconds}
	angles := c
	var covered, angular, active, impacts, starts int64
	var rms []float64
	var peak, sx, sy, sxx, sxy, firstY, lastY float64
	var prev motionPoint
	var firstX int64
	var v vector
	if b != nil {
		v = up(b.Roll, b.Pitch)
	}
	for _, p := range points {
		if p.at < from {
			prev = p
			continue
		}
		gap := p.at - prev.at
		connected := prev.valid && !prev.fault && p.session == prev.session && p.gateway == prev.gateway && gap <= 2000
		valid := p.valid && !p.fault
		dt := min(1000, p.at-max(prev.at, from))
		if p.at > from {
			if valid {
				c.Valid++
				covered += dt
				impacts += p.impacts
				starts += p.starts
				peak = max(peak, p.peak)
				rms = append(rms, p.rms)
				if connected && p.active && prev.active {
					active += dt
				}
			} else {
				c.Invalid++
			}
		}
		// Fit only the uninterrupted quiet tail, including the left endpoint.
		if !connected || b == nil || p.at < b.Start || p.quality(b.Limits) != "available" {
			angles.Valid = 0
			angular = 0
			sx = 0
			sy = 0
			sxx = 0
			sxy = 0
		}
		if b != nil && p.at >= b.Start && p.quality(b.Limits) == "available" {
			x := float64(p.at-last.at) / 60000
			y := v.angle(p.vector())
			if angles.Valid == 0 {
				firstX = p.at
				firstY = y
			} else {
				angular += dt
			}
			lastY = y
			angles.Valid++
			sx += x
			sy += y
			sxx += x * x
			sxy += x * y
		} else {
			angles.Invalid++
		}
		prev = p
	}
	c.finish(covered, last.at-points[0].at, 1000, s.Minimum)
	angles.finish(angular, last.at-firstX, 1000, s.Minimum)
	if b == nil {
		angles.State = "baseline_required"
	} else if last.at-b.Start+1000 < seconds*1000 {
		angles.State = "insufficient_history"
	} else if angles.Valid < 2 || angles.State != "available" {
		angles.State = "insufficient_coverage"
	}
	out := object{"motion": c, "orientation": angles}
	if c.State == "available" && len(rms) > 0 {
		out["peak_g"] = peak
		out["median_rms_g"] = median(rms)
		out["impacts"] = impacts
		out["vibration_starts"] = starts
		out["active_s"] = float64(active) / 1000
	}
	n := float64(angles.Valid)
	if den := n*sxx - sx*sx; angles.State == "available" && den > 0 {
		out["trend_deg_min"] = (n*sxy - sx*sy) / den
		out["change_deg"] = lastY - firstY
	}
	return out
}
func persistence(points []motionPoint, b *reference, s settings, out object) {
	var prev motionPoint
	var since int64
	disturbed := false
	recovery := "no_disturbance_observed"
	ref := up(b.Roll, b.Pitch)
	for _, p := range points {
		if p.at < b.Start {
			continue
		}
		q := p.quality(b.Limits)
		if p.session != prev.session || p.gateway != prev.gateway || p.at-prev.at > 2000 || q == "invalid" {
			since = 0
			disturbed = false
			recovery = "no_disturbance_observed"
		}
		prev = p
		if q == "dynamic" {
			disturbed = true
			since = 0
			recovery = "pending"
			continue
		}
		if q != "available" {
			continue
		}
		if ref.angle(p.vector()) > s.Band {
			if since == 0 {
				since = p.at
			}
			disturbed = true
			recovery = "outside_band"
		} else {
			since = 0
			if disturbed {
				recovery = "returned"
			}
		}
	}
	out["recovery"] = recovery
	out["persistence_s"] = 0.
	if since > 0 {
		out["persistence_s"] = float64(prev.at-since) / 1000
	}
}
func (a *app) movement(ctx context.Context, tx *sql.Tx, id string, n member, t int64, latest map[string]object, score *saiNode) (object, error) {
	r := latest["MOT"]
	if r == nil {
		return object{"state": "unsupported"}, nil
	}
	last := r["at"].(int64)
	for _, item := range latest {
		if n.Role == "portable" || item["mode"] == "portable" && item["at"].(int64) >= last {
			return object{"state": "portable"}, nil
		}
	}
	b, e := referenceAt(tx, id, n, t)
	if e != nil {
		return nil, e
	}
	out := object{"at": last, "reference": b, "state": "stale", "baseline_state": "baseline_required"}
	if b != nil {
		out["age_s"] = (t - b.Start) / 1000
		out["baseline_state"] = "available"
	}
	if last < n.since {
		out["state"] = "awaiting_measurement"
		return out, nil
	}
	if r["stale"] == true {
		return out, nil
	}
	s := a.inventory.Settings
	measurementFrom := last - max(s.Long, s.Events)*1000
	scoreFrom := t - max(a.scoring.Rate, a.scoring.Vibration)*1000
	from := max(n.since, min(measurementFrom, scoreFrom))
	// POS, HEALTH or ENV may be the only evidence of a portable interval.
	var moved int64
	if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(at),0) FROM readings WHERE node=? AND mode='portable' AND suspect=0 AND at BETWEEN ? AND ? AND seen<=?", n.ID, from, last, t).Scan(&moved); e != nil {
		return nil, e
	}
	if moved == last {
		return object{"state": "portable"}, nil
	}
	from = max(from, moved+1)
	var points []motionPoint
	e = eachMotion(ctx, tx, n.ID, from, last+1, func(p motionPoint) {
		if p.seen > t {
			return
		}
		if p.mode == "portable" {
			points = nil
		} else {
			points = append(points, p)
		}
	})
	if e != nil {
		return nil, e
	}
	if len(points) == 0 {
		return object{"state": "portable"}, nil
	}
	a.scoring.motionFeatures(score, points, b, t, max(from, scoreFrom))
	// A longer scoring profile must not extend the existing persistence
	// and recovery diagnostics.
	for len(points) > 1 && points[0].at < measurementFrom {
		points = points[1:]
	}
	// The first counter difference after downtime may include the entire
	// experiment. Establish a new counter origin per session in this view only.
	if n.since > 0 {
		seen := map[string]bool{}
		for i, p := range points {
			if !p.valid || seen[p.session] {
				continue
			}
			seen[p.session] = true
			if p.impacts == 0 && p.starts == 0 {
				continue
			}
			var prior bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readings WHERE node=? AND kind='MOT' AND session=? AND valid=1 AND suspect=0 AND repeated=0 AND at>=? AND at<? AND seen<=?)`, n.ID, p.session, n.since, p.at, t).Scan(&prior); e != nil {
				return nil, e
			}
			if !prior {
				points[i].impacts = 0
				points[i].starts = 0
			}
		}
	}
	p := points[len(points)-1]
	limits := s
	if b != nil {
		limits = b.Limits
	}
	q := p.quality(limits)
	out["state"] = q
	out["roll_deg"] = p.roll
	out["pitch_deg"] = p.pitch
	if p.valid && !p.fault {
		out["active"] = p.active
	}
	out["inclination_state"] = q
	if q == "available" && b == nil {
		out["inclination_state"] = "baseline_required"
	} else if q == "available" && p.at < b.Start {
		out["inclination_state"] = "insufficient_history"
	} else if q == "available" {
		out["inclination_deg"] = up(b.Roll, b.Pitch).angle(p.vector())
		persistence(points, b, s, out)
	}
	for key, seconds := range map[string]int64{"recent": s.Recent, "short": s.Short, "long": s.Long, "events": s.Events} {
		out[key] = motionWindow(points, b, s, seconds)
	}
	return out, nil
}
