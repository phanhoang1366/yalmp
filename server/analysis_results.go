package main

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

func (s *runStream) measurements() {
	a := s.a
	template := a.Run.Template
	board := template == "EXP-02" || template == "EXP-04"
	soil := template == "EXP-05B"
	rain := template == "EXP-05A"
	if board {
		a.Methods = appendUnique(a.Methods, "Angle error is measured minus confirmed degrees. Equal-step RMSE uses the mean of plateau mean squares. Repeatability uses separate plateau means.")
	}
	if soil {
		a.Methods = appendUnique(a.Methods, "SD reduction uses only paired timestamps with the whole median window inside the step. Negative values indicate greater filtered variation. Half-response compares sustained crossings of the midpoint between adjacent step medians.")
		a.note("Physical wetting may be gradual. Variation includes real changes. Relative soil response is calibration-dependent.")
	}
	if rain {
		a.note("Plate state uses at most ten minutes of pre-run history. Counts do not measure rainfall. Compare ADC only within a node.")
	}
	if s.report.Kind == "ENV" && (soil || rain) {
		key, field := "soil_moisture", "Soil raw"
		if rain {
			key, field = "surface_wetness", "Rain"
		}
		if s.channels[field] == nil {
			if enabled, known := s.n.Capabilities[key]; known && !enabled {
				a.note(s.n.ID + " · " + field + " unsupported at start.")
			} else {
				a.note(s.n.ID + " · No " + field + " measurements in retained history.")
			}
		}
	}
	for _, c := range s.fields {
		if board && c.name != "Inclination" || rain && c.name != "Rain" && c.name != "Plate" || soil && !slices.Contains([]string{"Soil raw", "Soil filtered", "Relative soil"}, c.name) {
			continue
		}
		switch c.name {
		case "Inclination", "RMS", "Peak", "Soil raw", "Soil filtered", "Rain":
			a.chart(s.n.ID, c.name, c.unit, c.points, s.report.Period)
		}
		if c.name == "Plate" && !rain {
			continue
		}
		if !board && !soil && !rain {
			row := s.result(c, c.points, 0, a.from, a.to)
			if c.name == "Inclination" && row.Count == 0 {
				a.note(s.n.ID + " · No comparable inclination. See exclusion counts.")
			}
			a.Results = append(a.Results, row)
			continue
		}
		var sample, equal errorPool
		var steps []measurementResult
		var refs, means []seriesPoint
		for i, step := range a.Run.Steps {
			if step.Confirmed == 0 {
				continue
			}
			lo, hi := step.ObserveFrom, step.ObserveUntil
			p := subSeries(c.points, lo, hi)
			if c.name == "Plate" {
				s.plateResult(i+1, step)
				continue
			}
			row := s.result(c, p, i+1, lo, hi)
			row.Reference, row.ReferenceUnit = step.Value, step.Unit
			if board {
				row.Reference, row.ReferenceUnit = step.Angle, "deg"
				pool := compareReference(valuesOf(p), step.Angle)
				row.accuracy = pool.result()
				if pool.weight > 0 {
					sample.add(pool.bias, pool.absolute, pool.squares, pool.worst, pool.weight)
					equal.add(pool.bias, pool.absolute, pool.squares, pool.worst, 1)
					refs = append(refs, seriesPoint{At: step.Confirmed, Value: *step.Angle})
					means = append(means, seriesPoint{At: step.Confirmed, Value: *row.Mean})
				}
			}
			if c.name == "Soil filtered" {
				paired := subSeries(s.paired, lo, hi)
				if len(paired) == len(p) {
					// Preserve the transient for response analysis, but remove
					// windows still spanning the prior condition from SD reduction.
					offset := len(s.paired) - len(subSeries(s.paired, lo, a.to))
					start := 0
					for start < len(paired) && s.pairedFrom[offset+start] < lo {
						start++
					}
					raw := describe(valuesOf(paired[start:]))
					stable := describe(valuesOf(p[start:]))
					pairedReason := ""
					if raw.Count < 2 {
						pairedReason = "Insufficient pairs for variation"
					}
					for j, summary := range []statistics{raw, stable} {
						a.Results = append(a.Results, measurementResult{Node: s.n.ID, Step: i + 1, Field: []string{"Paired raw", "Paired filtered"}[j], Unit: "ADC", Basis: "paired", statistics: summary, Reference: step.Value, ReferenceUnit: step.Unit, Reason: pairedReason, Excluded: map[string]int{"prior step in window": start}})
					}
					reduction := variationReduction(raw.SD, stable.SD)
					desc := fmt.Sprintf("%d paired observations · %d earlier windows omitted", raw.Count, start)
					if reduction == nil {
						desc += " · need two pairs and nonzero raw SD"
					}
					a.metric(s.n.ID, i+1, "SD reduction", "%", reduction, desc)
				}
				q := s.soilQuality[i+1]
				a.metric(s.n.ID, i+1, "Filter warm-up", "samples", numeric(float64(q["warm-up"])), fmt.Sprintf("Good %d · noisy %d · insufficient %d", q["good"], q["noisy"], q["insufficient"]))
				if i > 0 {
					s.responseDelay(i, c)
				}
			}
			if c.name == "Relative soil" && len(p) > 0 {
				a.metric(s.n.ID, i+1, "Relative soil trend", "pp/min", progression(p), "Regression over this observation interval · minimum three points")
			}
			steps = append(steps, row)
			a.Results = append(a.Results, row)
		}
		if board && sample.weight > 0 {
			for _, entry := range []struct {
				basis string
				pool  errorPool
			}{{"equal steps", equal}, {"samples", sample}} {
				a.Results = append(a.Results, measurementResult{Node: s.n.ID, Field: c.name, Unit: c.unit, Basis: entry.basis, statistics: statistics{Count: int(entry.pool.weight)}, accuracy: entry.pool.result()})
			}
			if template == "EXP-04" {
				reference, measured := progression(refs), progression(means)
				var diff *float64
				if reference != nil && measured != nil {
					diff = numeric(*measured - *reference)
				}
				for j, v := range []*float64{reference, measured, diff} {
					a.metric(s.n.ID, 0, []string{"Reference slope", "Measured slope", "Slope difference"}[j], "deg/min", v, "Matched plateau means at confirmation times · minimum three steps")
				}
			}
		}
		if board || soil {
			s.repeats(steps)
		}
	}
}

func appendUnique(in []string, value string) []string {
	if !slices.Contains(in, value) {
		return append(in, value)
	}
	return in
}
func (s *runStream) result(c *channel, p []seriesPoint, step int, from, to int64) measurementResult {
	row := measurementResult{Node: s.n.ID, Step: step, Field: c.name, Unit: c.unit, Basis: "run", statistics: describe(valuesOf(p)), Coverage: temporalCoverage(p, from, to, s.report.Period), Excluded: c.excluded[step]}
	if step > 0 {
		row.Basis = "step"
	}
	if s.a.Run.Template == "EXP-01" {
		row.Excluded = c.excluded[1]
	}
	if to <= from {
		row.Reason = "No observation interval"
		return row
	}
	if len(p) == 0 {
		row.Reason = "No eligible measurements"
		outside := row.Excluded["adjustment"] + row.Excluded["settling"] + row.Excluded["after observation"]
		count := 0
		for _, n := range row.Excluded {
			count += n
		}
		if count == outside {
			row.Coverage = nil
			row.Reason = "No observations in interval"
		}
	}
	if len(p) == 1 {
		row.Reason = "One observation · SD unavailable"
	}
	return row
}

func (s *runStream) repeats(steps []measurementResult) {
	seen := map[float64]bool{}
	for _, step := range steps {
		if step.Reference == nil || seen[*step.Reference] {
			continue
		}
		target := *step.Reference
		seen[target] = true
		var means, rise, fall []float64
		for i, x := range steps {
			if x.Mean == nil || x.Reference == nil || *x.Reference != target {
				continue
			}
			means = append(means, *x.Mean)
			if i > 0 && steps[i-1].Step == x.Step-1 && steps[i-1].Reference != nil {
				last := *steps[i-1].Reference
				if last < target {
					rise = append(rise, *x.Mean)
				} else if last > target {
					fall = append(fall, *x.Mean)
				}
			}
		}
		if len(means) < 2 {
			continue
		}
		s.a.Results = append(s.a.Results, measurementResult{Node: step.Node, Field: step.Field, Unit: step.Unit, Basis: "repeat means", Reference: step.Reference, ReferenceUnit: step.ReferenceUnit, statistics: describe(means)})
		if len(rise) > 0 && len(fall) > 0 {
			s.a.metric(step.Node, 0, "Falling minus rising", step.Unit, numeric(*describe(fall).Mean-*describe(rise).Mean), fmt.Sprintf("%s at %g %s", step.Field, target, step.ReferenceUnit))
		}
	}
}

type plateSample struct {
	at                      int64
	state, session, gateway string
}
type plateChange struct {
	From        string `json:"prior_state"`
	To          string `json:"new_state"`
	At          int64  `json:"at"`
	SinceAction int64  `json:"since_action_ms"`
}
type plateResponse struct {
	Node    string        `json:"node"`
	Step    int           `json:"step"`
	Before  string        `json:"before"`
	Initial string        `json:"initial"`
	Final   string        `json:"final"`
	Wet     *int64        `json:"first_wet_ms"`
	Dry     *int64        `json:"first_dry_ms"`
	Changes []plateChange `json:"changes"`
}

// Use the preceding acquisition, including during adjustment. Never bridge
// missing, unknown, stale or interrupted classification evidence.
func (s *runStream) plateWindow(from, until int64) plateResponse {
	r := plateResponse{Node: s.n.ID, Before: "Unknown", Initial: "Unavailable", Final: "Unavailable"}
	limit := s.report.Period * 3 / 2
	if s.n.Rain != nil {
		limit = min(limit, s.n.Rain.MaxGap)
	}
	var prior plateSample
	start := sort.Search(len(s.plateHistory), func(j int) bool { return s.plateHistory[j].at >= from })
	if start > 0 {
		prior = s.plateHistory[start-1]
	}
	for _, p := range s.plateHistory[start:] {
		if p.at >= until {
			break
		}
		continuous := prior.at > 0 && prior.session == p.session && prior.gateway == p.gateway && prior.at < p.at && p.at-prior.at <= limit
		if r.Initial == "Unavailable" {
			r.Initial = p.state
			if continuous {
				r.Before = prior.state
			}
		}
		dt := p.at - from
		if p.state == "Wet" && r.Wet == nil {
			r.Wet = &dt
		}
		if p.state == "Dry" && r.Dry == nil {
			r.Dry = &dt
		}
		if continuous && prior.state != "Unknown" && p.state != "Unknown" && p.state != prior.state {
			r.Changes = append(r.Changes, plateChange{prior.state, p.state, p.at, dt})
		}
		r.Final = p.state
		prior = p
	}
	if r.Final != "Unavailable" && until-prior.at > limit {
		r.Final = "Unknown"
	}
	return r
}

func (s *runStream) plateResult(i int, step experimentStep) {
	r := s.plateWindow(step.Confirmed, step.ObserveUntil)
	r.Step = i
	s.a.Plate = append(s.a.Plate, r)
	var state *float64
	if r.Final == "Wet" {
		state = numeric(1)
	} else if r.Final == "Dry" {
		state = numeric(0)
	}
	// Preserve machine-readable indicators for existing CSV consumers.
	s.a.metric(s.n.ID, i, "Last plate state", "wet = 1", state, r.Final)
	if r.Wet != nil {
		s.a.metric(s.n.ID, i, "First wet reading", "s", numeric(float64(*r.Wet)/1000), "From action, including settling")
	}
	if r.Dry != nil {
		s.a.metric(s.n.ID, i, "First dry reading", "s", numeric(float64(*r.Dry)/1000), "From action, including settling")
	}
}

// Both series must cross the same midpoint on two consecutive paired
// samples. This is a descriptive delay, not an estimate of filter physics.
func (s *runStream) responseDelay(i int, c *channel) {
	prev, step := s.a.Run.Steps[i-1], s.a.Run.Steps[i]
	if prev.Value == nil || *step.Value <= *prev.Value {
		return
	}
	before := subSeries(s.paired, prev.ObserveFrom, prev.ObserveUntil)
	after := subSeries(s.paired, step.ObserveFrom, step.ObserveUntil)
	raw := subSeries(s.paired, step.Confirmed, step.ObserveUntil)
	filtered := subSeries(c.points, step.Confirmed, step.ObserveUntil)
	var delay *float64
	if len(before) >= 3 && len(after) >= 3 && len(raw) == len(filtered) {
		x, y := *describe(valuesOf(before)).Median, *describe(valuesOf(after)).Median
		if x != y {
			passed := func(v float64) bool { return math.Copysign(1, y-x)*(v-(x+y)/2) >= 0 }
			crossing := func(p []seriesPoint) int64 {
				for j := 1; j < len(p); j++ {
					if passed(p[j-1].Value) && passed(p[j].Value) && p[j].At-p[j-1].At <= s.report.Period*3/2 {
						return p[j-1].At
					}
				}
				return 0
			}
			r, f := crossing(raw), crossing(filtered)
			if r > 0 && f > 0 {
				delay = numeric(float64(f-r) / 1000)
			}
		}
	}
	s.a.metric(s.n.ID, i+1, "Half-response delay", "s", delay, "Filtered minus raw · requires distinct medians, three pairs per step and sustained crossings")
}
