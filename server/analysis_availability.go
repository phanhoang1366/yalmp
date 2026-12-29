package main

import (
	"fmt"
	"strings"
)

// Summarize the calculations already made against the recorded plan.
// Lifecycle, individual statistics and acceptance criteria stay independent.
func (a *analysis) summarizeAvailability() {
	status, reason := a.readiness()
	if status == "available" && a.Run.Status == "aborted" {
		status = "partial"
	}
	a.AnalysisStatus = status
	if status == "unavailable" && a.Observations == 0 {
		a.Availability = "No retained measurements"
		return
	}
	title := map[string]string{"available": "Results available", "partial": "Partial results", "unavailable": "Results unavailable"}
	a.Availability = title[status] + " · " + reason
}

func (a *analysis) readiness() (string, string) {
	switch a.Run.Template {
	case "EXP-01", "EXP-02", "EXP-04":
		return a.stepReadiness("Inclination")
	case "EXP-05A":
		return a.stepReadiness("Rain")
	case "EXP-05B":
		return a.stepReadiness("Soil raw")
	case "EXP-03", "EXP-06", "EXP-07":
		return a.trialReadiness()
	}
	// CUSTOM has selected participants and optional operator measurements.
	// A numeric marker, including zero, stands on its own.
	values, markers := 0, 0
	for _, r := range a.Results {
		if r.Basis == "run" && r.Field != "Inclination" && r.Field != "Soil filtered" && r.Field != "Relative soil" {
			values += r.Count
		}
	}
	for _, e := range a.Actions {
		if e.Type == "marker" && e.Value != nil {
			markers++
		}
	}
	if values+markers == 0 {
		return "unavailable", "No usable sensor or operator measurements"
	}
	return "available", fmt.Sprintf("%d valid sensor values · %d operator measurements", values, markers)
}

func (a *analysis) stepReadiness(field string) (string, string) {
	steps := map[int]bool{}
	total, filtered, relative := 0, 0, 0
	var interrupted, withheld, missingRef, empty, seen, noMedian bool
	for _, r := range a.Results {
		if r.Basis != "step" && r.Basis != "run" {
			continue
		}
		if r.Field == "Relative soil" {
			relative += r.Count
		}
		if r.Field != field {
			continue
		}
		if r.Count == 0 {
			empty = true
			// result leaves coverage unknown when nothing fell inside
			// the observation window, even if adjustment data exists.
			seen = seen || r.Coverage != nil
			continue
		}
		total += r.Count
		steps[r.Step] = true
		if o := r.Observation; o != nil {
			interrupted = interrupted || o.Interrupted
			withheld = withheld || o.Withheld
			filtered += o.Filtered
			noMedian = noMedian || o.Filtered == 0
		}
		if (field == "Inclination" && r.Step > 0) || field == "Soil raw" {
			missingRef = missingRef || r.Reference == nil
		}
	}
	if total == 0 {
		if field == "Inclination" {
			for _, s := range a.Streams {
				if s.Kind == "MOT" && s.Valid > 0 {
					return "partial", "Motion recorded · no usable inclination in observation windows"
				}
			}
			return "unavailable", "No valid motion observations"
		}
		target := "rain plate"
		if field == "Soil raw" {
			target = "soil ADC"
		}
		if !seen {
			return "unavailable", "No " + target + " observations in measurement windows"
		}
		return "unavailable", "No valid " + target + " observations"
	}
	var counts string
	switch field {
	case "Rain":
		counts = fmt.Sprintf("%d valid rain plate readings", total)
		for _, p := range a.Plate {
			if p.Final != "Dry" && p.Final != "Wet" {
				return "partial", counts + " · plate classification incomplete"
			}
		}
	case "Soil raw":
		counts = fmt.Sprintf("%d raw soil readings", total)
		if withheld {
			return "partial", counts + " · derivations withheld after configuration change"
		}
		if filtered == 0 {
			return "partial", counts + " · filtered values not ready"
		}
		counts += fmt.Sprintf(" · %d filtered", filtered)
		if noMedian {
			return "partial", counts + " · some steps lack filtered values"
		}
		if relative < filtered {
			return "partial", counts + " · calibration unavailable for some readings"
		}
		if missingRef {
			return "partial", counts + " · cumulative water addition unknown"
		}
	case "Inclination":
		counts = fmt.Sprintf("%d valid inclination readings", total)
		if missingRef {
			return "partial", counts + " · reference angle unavailable for some positions"
		}
		if a.Run.Template == "EXP-01" {
			for _, r := range a.Results {
				if r.Field == "Inclination" && r.Count == 1 {
					return "partial", counts + " · too few readings for sample SD"
				}
			}
		}
		if a.Run.Template == "EXP-04" {
			slope := false
			for _, m := range a.Indicators {
				if m.Name == "Measured slope" && m.Value != nil {
					slope = true
				}
			}
			if !slope {
				return "partial", counts + " · measured progression unavailable"
			}
		}
	}
	if interrupted {
		return "partial", counts + " · interrupted observation"
	}
	if len(steps) < len(a.Run.Steps) {
		return "partial", fmt.Sprintf("%s · %d of %d steps observed", counts, len(steps), len(a.Run.Steps))
	}
	if empty || a.missingTarget {
		return "partial", counts + " · some participant windows lack readings"
	}
	return "available", counts
}

func (a *analysis) trialReadiness() (string, string) {
	n := len(a.Trials)
	if n == 0 {
		if a.Observations > 0 || a.Warnings.Transitions > 0 || len(a.Warnings.Samples) > 0 {
			return "partial", "No matching action windows"
		}
		return "unavailable", "No matching actions or observations"
	}
	observed, assessed, complete := 0, 0, 0
	var impacts int64
	for _, t := range a.Trials {
		if t.MaxSAI != nil || t.Partial != nil {
			assessed++
		}
		if t.MaxSAI != nil {
			complete++
		}
		matched := false
		for _, m := range t.Matches {
			switch a.Run.Template {
			case "EXP-07":
				// Silence can be the intended observation. Look for context on
				// both sides of the same fault, on the same stream.
				matched = matched || m.Last != nil && m.First != nil && t.Until > t.At
			case "EXP-03":
				if m.Impacts != nil {
					matched = true
					impacts += *m.Impacts
				}
			case "EXP-06":
				matched = matched || t.hasTarget(m)
			}
		}
		if matched {
			observed++
		}
	}
	status := "available"
	if observed < n {
		status = "partial"
	}
	switch a.Run.Template {
	case "EXP-07":
		if a.Observations == 0 && len(a.Warnings.Samples) == 0 {
			return "unavailable", "No retained records around interruptions"
		}
		return status, fmt.Sprintf("%d of %d interruptions with usable readings before and after", observed, n)
	case "EXP-03":
		if observed == 0 {
			return "unavailable", "No valid motion in disturbance windows"
		}
		return status, fmt.Sprintf("Motion in %d of %d disturbance windows · %d recorded impacts", observed, n, impacts)
	default:
		transitions := a.Warnings.Transitions
		if assessed == 0 && transitions == 0 {
			if observed == 0 {
				return "unavailable", "No action measurements or usable assessments"
			}
			return "partial", "Action measurements available · no usable assessments to evaluate transitions"
		}
		if complete < n || a.Warnings.QualityMS["unknown"] > 0 {
			status = "partial"
		}
		return status, fmt.Sprintf("Target readings in %d of %d windows · %d with assessment evidence · %d recorded transitions in run", observed, n, assessed, transitions)
	}
}

func (t trial) hasTarget(m trialMatch) bool {
	switch {
	case t.Label == "Wet rain plate":
		return m.Rain != nil
	case t.Label == "Increase soil moisture":
		return m.Soil != nil
	case t.Label == "Transient impact":
		return m.Impacts != nil
	case strings.HasPrefix(t.Label, "Raise to about "), t.Label == "Hold displaced position", t.Label == "Return to baseline":
		return m.Inclination != nil
	default:
		return m.Peak != nil || m.Rain != nil || m.Soil != nil
	}
}
