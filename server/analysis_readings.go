package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"slopewatch/internal/calibration"
)

type nodeArchive struct {
	ref                   *reference
	refEnd, calEnd, delay int64
}

func (a *analysis) nodeHistory(ctx context.Context, tx *sql.Tx, n participant) (nodeArchive, error) {
	m := nodeArchive{calEnd: a.configStop, refEnd: a.configStop}
	if n.NextCalibration > 0 && n.NextCalibration < a.to {
		m.calEnd = min(m.calEnd, n.NextCalibration)
		a.interval(n.ID, "Calibration change", n.NextCalibration, a.to, "Later derivations withheld")
	}
	if n.Baseline > 0 {
		var data string
		var end *int64
		err := tx.QueryRowContext(ctx, "SELECT reference,stop FROM baselines WHERE node=? AND site=? AND installation=? AND revision=? AND start<=?", n.ID, a.Run.Site, n.Installation, n.Baseline, a.from).Scan(&data, &end)
		if err == nil {
			if err = json.Unmarshal([]byte(data), &m.ref); err != nil {
				return m, err
			}
			m.ref.Revision = n.Baseline
			if end != nil {
				m.refEnd = min(m.refEnd, *end)
			}
		} else if err != sql.ErrNoRows {
			return m, err
		}
	}
	if a.Run.Context.Policy != "" {
		err := tx.QueryRowContext(ctx, `SELECT coalesce(definition->>'$.scoring.max_motion_delay_ms',0) FROM warning_policies WHERE digest=?`, a.Run.Context.Policy).Scan(&m.delay)
		if err != nil && err != sql.ErrNoRows {
			return m, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT 'Maintenance',started_at,coalesce(ended_at,expires_at,?2),id FROM maintenance
 WHERE node=?1 AND started_at<?2 AND coalesce(ended_at,expires_at,?2)>?3
 UNION ALL SELECT 'Baseline',start,coalesce(stop,?2),revision FROM baselines WHERE node=?1 AND start<?2 AND coalesce(stop,?2)>?3 ORDER BY 2 LIMIT 257`, n.ID, a.to, a.from)
	if err != nil {
		return m, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > 256 {
			return m, errAnalysisLimit
		}
		var kind string
		var start, stop, id int64
		if err = rows.Scan(&kind, &start, &stop, &id); err != nil {
			return m, err
		}
		a.interval(n.ID, kind, max(start, a.from), min(stop, a.to), fmt.Sprintf("#%d", id))
		if kind == "Baseline" && int(id) != n.Baseline {
			m.refEnd = min(m.refEnd, start)
		}
	}
	if m.refEnd < a.to {
		a.note(n.ID + " · Inclination comparisons exclude changed reference or policy intervals.")
	}
	return m, rows.Err()
}

// Count envelopes once across fields. Ingestion already handles transport
// duplicates. Failure reports can be distinct but unusable.
type observationCounts struct {
	Count    int            `json:"count"`
	Distinct int            `json:"distinct_estimate"`
	Valid    int            `json:"valid"`
	Excluded map[string]int `json:"excluded"`
}

func (c *observationCounts) record(e observedPoint) {
	c.Count++
	if e.distinct {
		c.Distinct++
	}
	if e.valid {
		c.Valid++
	} else {
		c.Excluded[e.reason]++
	}
}

func (c observationCounts) missing(expected int64) *int64 {
	n := max(0, expected-int64(c.Distinct))
	return &n
}

func expectedObservations(from, to, period int64) int64 {
	return (max(0, to-from) + period - 1) / period
}

type streamReport struct {
	observationCounts
	Node       string         `json:"node"`
	Kind       string         `json:"stream"`
	Period     int64          `json:"period_ms"`
	Expected   int64          `json:"expected_estimate"`
	Missing    *int64         `json:"missing_estimate"`
	MaxGap     *int64         `json:"max_gap_ms"`
	Coverage   *float64       `json:"coverage_pct"`
	Phases     map[string]int `json:"phases,omitempty"`
	DelayCount int            `json:"delay_count"`
	DelayLimit int64          `json:"delay_limit_ms,omitempty"`
	Delayed    *int           `json:"delayed"`
	AfterEnd   int            `json:"received_after_end"`
	Median     *float64       `json:"median_ms"`
	P95        *float64       `json:"p95_ms"`
	Max        *float64       `json:"max_ms"`
	Live       *int           `json:"live_eligible"`
	Status     string         `json:"status"`
}

type rawRecord struct {
	at, seen, tick, impacts, starts           int64
	session, gateway, mode, seq, stamp, basis string
	suspect, repeat                           bool
	data                                      object
}
type observedPoint struct {
	at, seen        int64
	latest          int64 // newest eligible field acquisition, or MOT envelope time
	distinct        bool
	reason          string
	valid, active   bool
	impacts, starts int64
}
type channel struct {
	name, unit string
	points     []seriesPoint
	excluded   map[int]map[string]int
	broken     bool
}
type runStream struct {
	a                *analysis
	n                participant
	meta             nodeArchive
	report           streamReport
	events           []observedPoint
	delays           []float64
	fields           []*channel
	channels         map[string]*channel
	filter           soilFilter
	plate            calibration.Plate
	plateHistory     []plateSample
	last             map[string]int64
	soilQuality      map[int]map[string]int
	paired           []seriesPoint
	pairedFrom       []int64
	session, gateway string
}

func newRunStream(a *analysis, n participant, m nodeArchive, kind string) *runStream {
	period, limit := n.MotionMS, m.delay
	if kind == "ENV" {
		period = n.EnvMS
		limit = n.EnvMS
	}
	r := streamReport{Node: n.ID, Kind: kind, Period: max(1, period), DelayLimit: limit}
	r.Excluded = map[string]int{}
	if limit > 0 && a.configStop == a.to {
		r.Delayed = new(int)
	}
	return &runStream{a: a, n: n, meta: m, report: r, channels: map[string]*channel{}, last: map[string]int64{}, filter: n.Cadence.soilFilter(false, 0), soilQuality: map[int]map[string]int{}}
}

func (s *runStream) scan(ctx context.Context, tx *sql.Tx, export *observationsCSV) error {
	a, r := s.a, &s.report
	if export != nil {
		export.node, export.kind = r.Node, r.Kind
	}
	from := a.from
	if r.Kind == "ENV" {
		from = max(0, s.filter.start(from))
		if p := s.n.Rain; p != nil {
			from = min(from, max(p.Effective.UnixMilli(), a.from-600000))
		}
	}
	// Retain pre-run soil context and a bounded plate prelude. An unresolved
	// threshold band stays unknown until a complete confirming sequence.
	rows, err := tx.QueryContext(ctx, `SELECT at,seen,coalesce(extended,tick,at),session,coalesce(gateway,''),coalesce(mode,''),coalesce(seq,''),stamp,basis,suspect,repeated,impacts,vibrations,data
 FROM readings WHERE node=? AND kind=? AND at>=? AND at<? AND seen<=? ORDER BY at,extended,id LIMIT ?`, s.n.ID, r.Kind, from, *a.Run.Ended, a.Cutoff.UnixMilli(), maxStreamRows+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		total++
		a.scanned++
		if total > maxStreamRows || a.scanned > maxAnalysisRows {
			return errAnalysisLimit
		}
		var p rawRecord
		var data []byte
		if err = rows.Scan(&p.at, &p.seen, &p.tick, &p.session, &p.gateway, &p.mode, &p.seq, &p.stamp, &p.basis, &p.suspect, &p.repeat, &p.impacts, &p.starts, &data); err != nil {
			return err
		}
		fmt.Fprintf(a.inputs, "%q %q %d %d %d %q %q %q %q %q %q %t %t %d %d %d:", r.Node, r.Kind, p.at, p.seen, p.tick, p.session, p.gateway, p.mode, p.seq, p.stamp, p.basis, p.suspect, p.repeat, p.impacts, p.starts, len(data))
		a.inputs.Write(data)
		if err = json.Unmarshal(data, &p.data); err != nil {
			return err
		}
		reason := ""
		if p.suspect {
			reason = "suspect clock"
		} else if p.repeat {
			reason = "repeated"
		}
		distinct := reason == ""
		if p.at >= a.from && p.at < a.to {
			if len(a.Run.Steps) > 0 {
				_, phase := a.Run.phase(p.at)
				if r.Phases == nil {
					r.Phases = map[string]int{}
				}
				r.Phases[phase]++
			}
			a.Observations++
			if distinct {
				delay := p.seen - p.at
				s.delays = append(s.delays, float64(delay))
				if r.Delayed != nil && deliveryGate(delay, r.DelayLimit) == "delayed" {
					*r.Delayed++
				}
				if p.seen > *a.Run.Ended {
					r.AfterEnd++
				}
			}
		}
		if s.session != p.session || s.gateway != p.gateway {
			for _, c := range s.fields {
				c.broken = true
			}
			s.session, s.gateway = p.session, p.gateway
		}
		var valid bool
		latest := p.at
		if r.Kind == "MOT" {
			valid, reason = s.motion(p, reason, export)
		} else {
			latest, reason = s.environment(p, reason, export)
			valid = reason == ""
		}
		if p.at < a.from || p.at >= a.to {
			continue
		}
		e := observedPoint{at: p.at, seen: p.seen, latest: latest, distinct: distinct, valid: valid, reason: reason,
			active: p.data["vibration_active"] == true, impacts: p.impacts, starts: p.starts}
		r.record(e)
		s.events = append(s.events, e)
	}
	// Failed acquisitions use the envelope time. A later envelope may
	// contain an older, valid acquisition with a field-specific age.
	slices.SortStableFunc(s.plateHistory, func(x, y plateSample) int { return cmp.Compare(x.at, y.at) })
	return rows.Err()
}

func (s *runStream) add(name, unit string, at int64, v *float64, reason string) {
	if at < s.a.from || at >= s.a.to {
		return
	}
	c := s.channels[name]
	if c == nil {
		c = &channel{name: name, unit: unit, excluded: map[int]map[string]int{}}
		s.channels[name] = c
		s.fields = append(s.fields, c)
	}
	step, phase := s.a.Run.phase(at)
	if reason == "" && v == nil {
		reason = "missing"
	}
	if reason == "" {
		c.points = append(c.points, seriesPoint{at, *v, c.broken})
		c.broken = false
	} else {
		c.broken = true
	}
	// Count each retained acquisition once. A valid point outside the
	// measurement window still contributes to the response trace.
	if step > 0 && phase != "observation" {
		reason = phase
	}
	if reason != "" {
		if c.excluded[step] == nil {
			c.excluded[step] = map[string]int{}
		}
		c.excluded[step][reason]++
	}
}
func rawNumber(d object, key string) *float64 {
	if v, ok := d[key].(float64); ok {
		return &v
	}
	return nil
}
func (s *runStream) motion(p rawRecord, reason string, export *observationsCSV) (bool, string) {
	d := p.data
	peak, rms, roll, pitch := rawNumber(d, "peak_g"), rawNumber(d, "rms_g"), rawNumber(d, "roll_deg"), rawNumber(d, "pitch_deg")
	if reason == "" && (d["valid"] != true || d["overrun"] == true || d["i2c_fault"] == true || peak == nil || rms == nil) {
		reason = "invalid"
	}
	extra := reason
	var angle *float64
	ref := s.meta.ref
	if extra == "" {
		switch {
		case s.n.Role == "portable" || p.mode == "portable":
			extra = "portable"
		case roll == nil || pitch == nil:
			extra = "orientation unavailable"
		case ref == nil:
			extra = "missing baseline"
		case p.at >= s.meta.refEnd:
			extra = "configuration changed"
		default:
			m := motionPoint{valid: true, roll: roll, pitch: pitch, peak: *peak, rms: *rms, hit: d["impact"] == true, active: d["vibration_active"] == true}
			if q := m.quality(ref.Limits); q != "available" {
				extra = q
			} else {
				angle = numeric(up(ref.Roll, ref.Pitch).angle(m.vector()))
			}
		}
	}
	s.add("Inclination", "deg", p.at, angle, extra)
	for i, v := range []*float64{rms, peak, roll, pitch} {
		name := []string{"RMS", "Peak", "Roll", "Pitch"}[i]
		unit := "g"
		if i >= 2 {
			unit = "deg"
		}
		q := reason
		if q == "" && v == nil {
			q = "missing"
		}
		s.add(name, unit, p.at, v, q)
		if export != nil {
			export.field(p, p.at, motion[i], unit, v, q, nil, nil, "", "")
		}
	}
	if export != nil {
		export.field(p, p.at, "relative_inclination", "deg", nil, extra, nil, angle, "", "")
	}
	return reason == "", reason
}

func (s *runStream) environment(p rawRecord, base string, export *observationsCSV) (int64, string) {
	var latest int64
	why := "no fresh fields"
	if base != "" {
		why = base
	}
	for i, c := range envChannels {
		if !has(p.data, c.key) {
			continue
		}
		raw := rawNumber(p.data, c.key)
		age, _ := p.data[c.key+"_age_s"].(float64)
		ageMS := int64(age * 1000)
		at := p.at - ageMS
		q := base
		var adc *int
		if q == "" {
			switch {
			case raw == nil:
				q = "invalid"
				why = "invalid"
			case ageMS > s.filter.gap:
				q = "stale"
			case at <= s.last[c.key]:
				q = "cached"
			case at < s.a.from && p.at >= s.a.from:
				q = "before run"
			default:
				s.last[c.key] = at
				latest = max(latest, at)
				if c.key == "soil_raw" || c.key == "rain_raw" {
					v := int(*raw)
					adc = &v
				}
			}
		}
		unit := []string{"°C", "%", "ADC", "ADC", "hPa", "lx"}[i]
		name := []string{"Temperature", "Humidity", "Rain", "Soil raw", "Pressure", "Light"}[i]
		// A failed acquisition belongs to the envelope. Otherwise apply the
		// channel's own clock, including when it crosses a step boundary.
		if q != "" {
			at = p.at
		}
		var filtered, relative *float64
		var state, quality string
		if c.key == "soil_raw" {
			warmStart := false
			windowStart := at
			profile := s.n.Soil
			if p.at >= s.meta.calEnd || !profile.SoilUsable() || profile.Effective.UnixMilli() > at {
				profile = nil
			}
			if export != nil {
				export.soil = profile
			}
			if base == "" && q != "cached" {
				signal := s.filter.observe(soilReading{at: p.at, seen: p.seen, tick: p.tick, age: ageMS, session: p.session, gateway: p.gateway, mode: p.mode, raw: adc}, profile)
				quality = signal.Quality
				if signal.Filtered != nil {
					windowStart = at - signal.Span
					filtered = numeric(float64(*signal.Filtered))
					if profile != nil {
						relative = numeric(profile.RelativeSoil(*signal.Filtered))
					}
				} else if quality == "insufficient" && signal.Samples > 0 {
					quality = "warm-up"
					warmStart = signal.Samples == 1
				}
			}
			if q != "" {
				quality = q
			}
			if at >= s.a.from && at < s.a.to {
				step, phase := s.a.Run.phase(at)
				if phase != "observation" {
					step = 0
				}
				if s.soilQuality[step] == nil {
					s.soilQuality[step] = map[string]int{}
				}
				s.soilQuality[step][quality]++
				if warmStart {
					s.soilQuality[step]["warm-up starts"]++
				}
			}
			invalid := ""
			if quality != "good" && quality != "noisy" {
				invalid = quality
			}
			if p.at >= s.meta.calEnd {
				invalid = "configuration changed"
				filtered = nil
				relative = nil
			}
			s.add("Soil filtered", "ADC", at, filtered, invalid)
			if invalid == "" && raw != nil && filtered != nil && at >= s.a.from && at < s.a.to {
				s.paired = append(s.paired, seriesPoint{at, *raw, false})
				s.pairedFrom = append(s.pairedFrom, windowStart)
			}
			if invalid == "" && profile == nil {
				invalid = "missing calibration"
			}
			s.add("Relative soil", "%", at, relative, invalid)
		} else if c.key == "rain_raw" {
			var wet *float64
			profile := s.n.Rain
			if p.at >= s.meta.calEnd || profile != nil && profile.Effective.UnixMilli() > p.at {
				profile = nil
			}
			if base == "" && q != "cached" {
				state = string(s.plate.Observe(profile, at, adc))
				if state != "" && q == "" {
					v := 0.
					if state == "Wet" {
						v = 1
					}
					wet = &v
				}
			}
			invalid := q
			if invalid == "" && wet == nil {
				invalid = "unclassified"
			}
			s.add("Plate", "wet", at, wet, invalid)
			if (s.a.Run.Template == "EXP-05A" || s.a.Run.Template == "EXP-06") && base == "" && q != "cached" {
				if state == "" {
					state = "Unknown"
				}
				s.plateHistory = append(s.plateHistory, plateSample{at, state, p.session, p.gateway})
			}
		}
		s.add(name, unit, at, raw, q)
		if export != nil && p.at >= s.a.from {
			export.field(p, at, c.key, unit, raw, q, filtered, relative, state, quality)
		}
	}
	if latest > 0 {
		return latest, ""
	}
	return 0, why
}

func temporalCoverage(points []seriesPoint, from, to, period int64) *float64 {
	if to <= from {
		return nil
	}
	end, covered := from, int64(0)
	for _, p := range points {
		if p.At < from || p.At >= to {
			continue
		}
		next := min(to, p.At+period)
		covered += max(0, next-max(p.At, end))
		end = max(end, next)
	}
	return numeric(100 * float64(covered) / float64(to-from))
}

func (s *runStream) summarize() {
	a, r := s.a, &s.report
	r.Expected = expectedObservations(a.from, a.to, r.Period)
	r.Status = "Capability metadata unavailable at start"
	if r.Kind == "MOT" && r.Count == 0 {
		if enabled, known := s.n.Capabilities["accelerometer"]; known && !enabled {
			r.Status = "Unsupported at start"
			r.Expected = 0
		} else if enabled || s.n.Baseline > 0 {
			r.Status = "Supported motion stream unavailable"
		}
	}
	if r.Kind == "ENV" && r.Count == 0 {
		allDisabled := true
		for _, k := range []string{"soil_moisture", "surface_wetness", "temperature", "humidity", "pressure", "ambient_light"} {
			if s.n.unsupported(k) {
				continue
			}
			allDisabled = false
			if s.n.Capabilities[k] || k == "soil_moisture" && s.n.Soil != nil || k == "surface_wetness" && s.n.Rain != nil {
				r.Status = "Configured environmental stream unavailable"
				break
			}
		}
		if allDisabled {
			r.Status, r.Expected = "Unsupported at start", 0
		}
	}
	if r.Count == 0 && r.Expected > 0 && a.History["outside_retention"] == true {
		r.Status += " · History may have expired"
	}
	if r.Count > 0 {
		r.Status = "Available"
		if r.Valid == 0 {
			r.Status = "No valid observations"
		}
		r.Missing = r.missing(r.Expected)
	} else {
		r.Delayed = nil
	}
	r.DelayCount = len(s.delays)
	if len(s.delays) > 0 {
		slices.Sort(s.delays)
		r.Median = numeric(quantile(s.delays, .5))
		r.Max = numeric(s.delays[len(s.delays)-1])
		if len(s.delays) >= p95Minimum {
			r.P95 = numeric(s.delays[(95*len(s.delays)-1)/100])
		}
	}
	var impacts, starts, active int64
	prev, until := a.from, a.from
	var good []seriesPoint
	gaps := 0
	gap := func(t int64) {
		if r.MaxGap == nil || t-prev > *r.MaxGap {
			d := t - prev
			r.MaxGap = &d
		}
		if t-prev > 2*r.Period {
			if gaps < 32 {
				a.interval(r.Node, r.Kind+" gap", prev, t, "Valid observation gap")
			}
			gaps++
		}
		prev = t
	}
	for _, e := range s.events {
		if !e.valid {
			continue
		}
		gap(e.at)
		good = append(good, seriesPoint{e.at, 1, false})
		impacts += e.impacts
		starts += e.starts
		if e.active {
			end := min(a.to, e.at+r.Period)
			active += max(0, end-max(until, e.at))
			until = end
		}
	}
	if r.Count > 0 {
		gap(a.to)
		r.Coverage = temporalCoverage(good, a.from, a.to, r.Period)
		if gaps > 32 {
			a.note("Only the first 32 gaps per stream are shown. Coverage uses every observation.")
		}
		if a.Run.Template == "EXP-07" {
			a.chart(r.Node, r.Kind+" availability", "valid", good, r.Period)
		}
	}
	a.Streams = append(a.Streams, *r)
	if r.Kind == "MOT" && r.Valid > 0 && !s.n.unsupported("accelerometer") {
		a.metric(r.Node, 0, "Valid motion", "%", numeric(100*float64(r.Valid)/float64(r.Count)), "Received windows")
		a.metric(r.Node, 0, "Impact count", "events", numeric(float64(impacts)), "Stored counter deltas")
		a.metric(r.Node, 0, "Vibration starts", "events", numeric(float64(starts)), "Stored counter deltas")
		a.metric(r.Node, 0, "Vibration active", "s", numeric(float64(active)/1000), "Estimated using nominal periods")
	}
	s.measurements()
	s.matchTrials()
}

func valuesOf(points []seriesPoint) []float64 {
	values := make([]float64, len(points))
	for i, p := range points {
		values[i] = p.Value
	}
	return values
}
func subSeries(points []seriesPoint, start, end int64) []seriesPoint {
	index := func(t int64) int {
		i, _ := slices.BinarySearchFunc(points, t, func(p seriesPoint, t int64) int { return cmp.Compare(p.At, t) })
		return i
	}
	return points[index(start):index(end)]
}
