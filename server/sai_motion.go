package main

import (
	"math"
	"slices"
)

// All windows are right closed and end at the explicit evaluation time.
// Each sample can account for at most one nominal interval.
type saiPoint struct {
	at, seen int64
	value    float64
}

func (p saiProfile) window(key string, points []saiPoint, t, seconds, step int64) (saiMetric, []saiPoint) {
	m := missingMetric(key, "insufficient_coverage")
	m.Window = seconds
	from := t - seconds*1000
	i := 0
	for i < len(points) && points[i].at <= from {
		i++
	}
	points = points[i:]
	last := from
	for _, x := range points {
		if x.at <= last || x.at > t || x.seen > t || !finiteScore(x.value) {
			m.Quality = "invalid"
			return m, nil
		}
		m.Eligible += min(step, x.at-last)
		last = x.at
	}
	m.Samples = len(points)
	fraction := float64(m.Eligible) / float64(seconds*1000)
	m.Coverage = &fraction
	if len(points) > 0 {
		m.At = last
	}
	if len(points) < 2 {
		return m, nil
	}
	// A burst with well-spaced source stamps cannot fill a live interval.
	m.ShortReceiptSpan = float64(points[len(points)-1].seen-points[0].seen+step) < float64(seconds*1000)*p.Minimum
	if fraction < p.Minimum || m.ShortReceiptSpan {
		return m, nil
	}
	return m, points
}

// Bucket medians use the actual middle sample time(s). Centering on
// the first observation avoids cancellation on epoch-sized timestamps.
func regression(points []saiPoint, t, bucketMS int64) (float64, bool) {
	var n, sx, sy, sxx, sxy float64
	if len(points) < 3 {
		return 0, false
	}
	start := points[0].at
	for i := 0; i < len(points); {
		j := i + 1
		for bucketMS > 0 && j < len(points) && (t-points[j].at)/bucketMS == (t-points[i].at)/bucketMS {
			j++
		}
		for k := i; k < j; k++ {
			if points[k].at > t || points[k].seen > t || k > 0 && points[k].at <= points[k-1].at || !finiteScore(points[k].value) {
				return 0, false
			}
		}
		mid := i + (j-i)/2
		x := float64(points[mid].at - start)
		if (j-i)%2 == 0 {
			x = (x + float64(points[mid-1].at-start)) / 2
		}
		x /= 60000
		y := points[i].value
		if j-i > 1 {
			values := make([]float64, 0, j-i)
			for _, point := range points[i:j] {
				values = append(values, point.value)
			}
			y = median(values)
		}
		n++
		sx += x
		sy += y
		sxx += x * x
		sxy += x * y
		i = j
	}
	den := n*sxx - sx*sx
	if n < 3 || den <= 0 {
		return 0, false
	}
	result := (n*sxy - sx*sy) / den
	return result, finiteScore(result)
}

func (p saiProfile) trend(key string, points []saiPoint, t, seconds, step, bucketMS int64) saiMetric {
	m, valid := p.window(key, points, t, seconds, step)
	if slope, ok := regression(valid, t, bucketMS); ok {
		m.measure(slope, p.Curves[key])
	}
	return m
}

// Use a contiguous segment within one installation and boot. Do not
// bridge a long period of rejected samples, even if coverage looks high.
func appendSAI(points []saiPoint, x saiPoint, gap int64) []saiPoint {
	if len(points) > 0 && x.at-points[len(points)-1].at > gap {
		points = points[:0]
	}
	return append(points, x)
}

func (p saiProfile) motionFeatures(n *saiNode, rows []motionPoint, ref *reference, t, since int64) {
	reason := "insufficient_history"
	if ref == nil {
		reason = "baseline_required"
	}
	var angles []saiPoint
	var activity saiDuration
	var previous motionPoint
	var origin vector
	if ref != nil {
		origin = up(ref.Roll, ref.Pitch)
	}
	// Reverse pass discards backfill with a later insertion ID than a
	// newer already-committed measurement. No publisher replay bit exists.
	minID := int64(math.MaxInt64)
	eligible := make([]motionPoint, 0, min(len(rows), int(max(p.Rate, p.Vibration))+1))
	for i := len(rows) - 1; i >= 0; i-- {
		x := rows[i]
		if x.at > t || x.seen > t || x.at < since || x.seen < since || x.id > minID {
			continue
		}
		if len(eligible) > 0 && x.at == eligible[len(eligible)-1].at {
			continue
		}
		minID = min(minID, x.id)
		eligible = append(eligible, x)
	}
	slices.Reverse(eligible)
	vibrationReason := "insufficient_coverage"
	for _, x := range eligible {
		if activity.step == 0 || x.session != previous.session || x.gateway != previous.gateway || x.mode != previous.mode || x.at-previous.at > p.MotionGap {
			angles = nil
			activity = saiDuration{from: t - p.Vibration*1000, step: 1000, gap: p.MotionGap}
		}
		previous = x
		vibrationReason = ""
		switch {
		case x.mode == "portable":
			vibrationReason = "portable"
		case x.seen-x.at > p.Delay:
			vibrationReason = "delayed"
		case !x.valid || x.fault:
			vibrationReason = "invalid"
		}
		activity.add(x.at, x.seen, vibrationReason == "", x.active)
		if vibrationReason != "" {
			angles = nil
			reason = vibrationReason
			continue
		}
		if ref == nil || x.at < ref.Start {
			angles = nil
			reason = "baseline_required"
			continue
		}
		q := x.quality(ref.Limits)
		if q != "available" {
			angles = nil
			reason = q
			continue
		}
		angle := origin.angle(x.vector())
		if !finiteScore(angle) {
			angles = nil
			reason = "invalid"
			continue
		}
		angles = appendSAI(angles, saiPoint{x.at, x.seen, angle}, p.MotionGap)
		reason = ""
	}
	n.Features["V"] = p.duration("V", vibrationReason, activity, p.Vibration)
	n.quiet = angles
	tilt, xs := p.window("T", angles, t, p.Tilt, 1000)
	d := p.trend("D", angles, t, p.Rate, 1000, p.Bucket*1000)
	if reason != "" {
		tilt.Quality = reason
		d.Quality = reason
	} else if len(xs) >= 3 {
		values := make([]float64, 0, len(xs))
		for _, x := range xs {
			values = append(values, x.value)
		}
		tilt.measure(median(values), p.Curves["T"])
	}
	if !tilt.Available && d.Available {
		d.Available = false
		d.Score = nil
		d.Quality = "tilt_unavailable"
	}
	for k, m := range map[string]saiMetric{"T": tilt, "D": d} {
		f := p.feature(k, m)
		if ref != nil {
			f.Baseline = ref.Revision
		}
		if k == "T" && len(angles) > 0 {
			f.RawDeviation = &angles[len(angles)-1].value
		}
		n.Features[k] = f
	}
	for _, key := range []string{"T", "D", "V"} {
		f := n.Features[key]
		if f.Available {
			f.clock = evidenceClock{At: previous.at, Seen: previous.seen, Session: previous.session, Gateway: previous.gateway, Mode: previous.mode, Step: 1000, Revision: f.Baseline}
			n.Features[key] = f
		}
	}
}
