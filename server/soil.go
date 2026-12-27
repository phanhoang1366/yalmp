package main

import (
	"context"
	"database/sql"
	"slices"
	"slopewatch/internal/calibration"
)

// Provisional stability parameters. These only qualify the signal. They
// never reject an ADC value or change the median.
const (
	soilWindow     = 5
	soilSwing      = 80
	soilNoiseCount = 3
)

type soilSignal struct {
	Range        *calibration.SoilRange `json:"range,omitempty"`
	RawRange     string                 `json:"raw_range,omitempty"`
	Filtered     *int                   `json:"filtered"`
	Quality      string                 `json:"quality"`
	Samples      int                    `json:"samples"`
	Required     int                    `json:"required"`
	Span         int64                  `json:"span_ms"`
	Period       int64                  `json:"period_ms"`
	Disturbances int                    `json:"disturbances"`
	Swing        int                    `json:"swing_counts"`
}

type soilReading struct {
	at, seen, tick, age    int64
	session, gateway, mode string
	raw                    *int
	late                   bool
}

type soilFilter struct {
	step, gap, period, recovery int64
	live                        bool
	cutoff                      int64
	since                       int64
	profile                     *calibration.Profile
	last                        soilReading
	count                       int
	values                      [soilWindow]int
	times, receipts             [soilWindow]int64
	turns                       []int64
	noisyUntil                  int64
	segment                     int
}

func (c cadence) soilFilter(live bool, since int64) soilFilter {
	step := c.Env * 1000
	if step == 0 {
		step = 5000
	}
	return soilFilter{step: step, gap: min(3*step, c.limit("ENV")), period: max(60000, 8*step), recovery: max(20000, 4*step), live: live, since: since, cutoff: allCommitted}
}

func (f *soilFilter) start(end int64) int64 {
	// Include predecessor samples for turns just inside the recovery horizon.
	return max(f.since, end-f.period-f.recovery-soilWindow*f.gap)
}

func (f *soilFilter) reset() {
	f.count = 0
	f.turns = f.turns[:0]
	f.noisyUntil = 0
	f.segment++
}

// One stream in observation order. Omissions and transport repeats are
// removed by the caller. A null is an explicit failed acquisition.
func (f *soilFilter) observe(p soilReading, profile *calibration.Profile) soilSignal {
	out := soilSignal{Required: soilWindow, Quality: "insufficient", Swing: soilSwing, Period: f.period}
	capture := p.at - p.age
	if f.live && p.late {
		return out
	}
	if p.raw == nil || *p.raw < 0 || *p.raw > 4095 {
		f.reset()
		out.Quality = "invalid"
		return out
	}
	if p.age > f.gap {
		f.reset()
		out.Quality = "stale"
		return out
	}
	if f.live && (p.seen-capture > f.step || capture < f.since || p.seen < f.since) {
		return out
	}
	if f.count > 0 {
		prev := f.last
		if p.session != prev.session || p.gateway != prev.gateway || p.mode != prev.mode || profile != f.profile ||
			capture-f.times[f.count-1] > f.gap {
			f.reset()
		} else if capture <= f.times[f.count-1] || p.tick-p.age <= prev.tick-prev.age {
			// A cached field or a repeated tick on a packet with other new fields.
			return out
		}
	}
	if f.count == soilWindow {
		copy(f.values[:], f.values[1:])
		copy(f.times[:], f.times[1:])
		copy(f.receipts[:], f.receipts[1:])
		f.count--
	}
	i := f.count
	f.values[i], f.times[i], f.receipts[i] = *p.raw, capture, p.seen
	f.count++
	f.last, f.profile = p, profile
	for len(f.turns) > 0 && f.turns[0] <= capture-f.period {
		f.turns = f.turns[1:]
	}
	if i >= 2 {
		in, back := f.values[i-1]-f.values[i-2], f.values[i-1]-f.values[i]
		if in >= soilSwing && back >= soilSwing || in <= -soilSwing && back <= -soilSwing {
			f.turns = append(f.turns, capture)
			if len(f.turns) >= soilNoiseCount {
				// Hold through the point where this cluster leaves the
				// observation period, then allow a quiet recovery interval.
				f.noisyUntil = f.turns[len(f.turns)-soilNoiseCount] + f.period + f.recovery
			}
		}
	}
	out.Samples, out.Disturbances, out.Span = f.count, len(f.turns), capture-f.times[0]
	if f.count < soilWindow {
		return out
	}
	sorted := f.values
	slices.Sort(sorted[:])
	median := sorted[soilWindow/2]
	out.Filtered = &median
	if out.Span < 2*f.step || out.Span > 6*f.step || f.live && p.seen-f.receipts[0] < 2*f.step {
		return out
	}
	out.Quality = "good"
	if len(f.turns) >= soilNoiseCount || capture < f.noisyUntil {
		out.Quality = "noisy"
	}
	return out
}

const soilColumns = `r.at,r.seen,coalesce(r.extended,r.tick,r.at),
 coalesce(CAST((r.data->>'soil_raw_age_s')*1000 AS INTEGER),0),
 r.session,coalesce(r.gateway,''),coalesce(r.mode,''),r.soil_raw`

// A newer capture already committed when this row arrived is evidence of
// backfill. Check only the possible clock range, using the history index.
// V1 has no replay flag. A record ID by itself is normal on first delivery.
const soilLate = `CASE WHEN r.seen-r.at>? THEN 0 ELSE EXISTS(
 SELECT 1 FROM readings newer WHERE newer.node=r.node
 AND newer.kind='ENV' AND newer.at>r.at AND newer.at<=r.seen+5000
 AND newer.at<=? AND newer.seen<=?
 AND newer.id<r.id AND newer.suspect=0 AND newer.repeated=0
 AND json_type(newer.data,'$.soil_raw') IS NOT NULL) END`

func (p *soilReading) scan(rows *sql.Rows, extra ...any) error {
	fields := []any{&p.at, &p.seen, &p.tick, &p.age, &p.session, &p.gateway, &p.mode, &p.raw, &p.late}
	return rows.Scan(append(fields, extra...)...)
}

// Query a bounded prefix on restart or at a history boundary. A snapshot
// uses exactly the same transition function as the streaming site cache.
func (a *app) soilRows(ctx context.Context, tx *sql.Tx, node string, f *soilFilter, from, to int64, emit func(soilReading, soilSignal, *calibration.Profile)) error {
	late := "0"
	args := []any{node, f.start(from), to}
	if f.live {
		late = soilLate
		args = append([]any{f.step, f.cutoff, f.cutoff}, args...)
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+soilColumns+","+late+` FROM readings r
 WHERE r.node=? AND r.kind='ENV' AND r.at>=? AND r.at<? AND r.suspect=0 AND r.repeated=0
 AND json_type(r.data,'$.soil_raw') IS NOT NULL ORDER BY r.at,r.extended,r.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p soilReading
		if err = p.scan(rows); err != nil {
			return err
		}
		if p.seen > f.cutoff {
			continue
		}
		profile := a.profiles.At(node, "soil", p.at)
		s := f.observe(p, profile)
		if p.at >= from && emit != nil {
			emit(p, s, profile)
		}
	}
	return rows.Err()
}
