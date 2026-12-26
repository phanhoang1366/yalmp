package main

import (
	"fmt"
	"math"
	"slices"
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
				s.plateResult(i+1, p, step)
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
	if to <= from {
		row.Reason = "No observation interval"
		return row
	}
	if len(p) == 0 {
		row.Reason = "No eligible measurements"
		if len(row.Excluded) == 0 {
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

func (s *runStream) plateResult(i int, p []seriesPoint, step experimentStep) {
	if len(p) == 0 {
		s.a.metric(s.n.ID, i, "Plate classification", "", nil, "No classified readings")
		return
	}
	label := "Dry"
	if p[len(p)-1].Value == 1 {
		label = "Wet"
	}
	s.a.metric(s.n.ID, i, "Last plate state", "wet = 1", numeric(p[len(p)-1].Value), label)
	wetSeen := false
	for _, v := range p {
		if wetSeen && v.Value == 1 {
			continue
		}
		if v.Value == 1 || i == 6 && v.Value == 0 {
			state := "wet"
			wetSeen = v.Value == 1
			if v.Value == 0 {
				state = "dry"
			}
			s.a.metric(s.n.ID, i, "First "+state+" reading", "s", numeric(float64(v.At-step.Confirmed)/1000), "May already have been "+state)
			if i != 6 || v.Value == 0 {
				break
			}
		}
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
	raw := subSeries(s.paired, step.ObserveFrom, step.ObserveUntil)
	filtered := subSeries(c.points, step.ObserveFrom, step.ObserveUntil)
	var delay *float64
	if len(before) >= 3 && len(raw) >= 3 && len(raw) == len(filtered) {
		x, y := *describe(valuesOf(before)).Median, *describe(valuesOf(raw)).Median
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
