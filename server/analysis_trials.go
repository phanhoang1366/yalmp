package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

type trial struct {
	Partial      *float64     `json:"max_partial"`
	Revision     int          `json:"revision"`
	Label        string       `json:"label"`
	Target       string       `json:"target,omitempty"`
	At           int64        `json:"at"`
	Until        int64        `json:"until"`
	Restored     *int64       `json:"restored_at"`
	Before       string       `json:"state_before"`
	During       string       `json:"state_during"`
	After        string       `json:"state_after"`
	MaxSAI       *float64     `json:"max_sai"`
	TransitionMS *int64       `json:"transition_ms"`
	Escalations  int          `json:"escalations"`
	Recoveries   int          `json:"recoveries"`
	DegradedMS   *int64       `json:"degraded_ms"`
	AssessmentMS *int64       `json:"assessment_recovery_ms"`
	Samples      int          `json:"samples"`
	Matches      []trialMatch `json:"matches"`
	Note         string       `json:"note"`
	next         int64
}
type trialMatch struct {
	observationCounts
	Rain        *float64 `json:"last_rain_adc"`
	Soil        *float64 `json:"last_soil_adc"`
	Node        string   `json:"node"`
	Stream      string   `json:"stream"`
	Impacts     *int64   `json:"impacts"`
	Starts      *int64   `json:"starts"`
	Peak        *float64 `json:"peak_g"`
	RMS         *float64 `json:"mean_rms_g"`
	Inclination *float64 `json:"max_deg"`
	ResponseMS  *int64   `json:"response_ms"`
	ReturnMS    *int64   `json:"return_ms"`
	Last        *int64   `json:"last_before_at"`
	First       *int64   `json:"first_after_at"`
	Stale       *int64   `json:"stale_ms"`
	Delayed     *int     `json:"delayed"`
	Recovered   int      `json:"received_after_restore"` // Legacy count of all arrivals.
	UsableAfter *int     `json:"usable_after_restore"`
	Expected    *int64   `json:"expected_estimate"`
	Missing     *int64   `json:"estimated_missing"`
	Note        string   `json:"note"`
}

func faultRestore(label string) string {
	switch label {
	case "Stop mobile publisher", "Disconnect STM32 telemetry", "Disconnect environmental sensor":
		return "Restore normal operation"
	case "Disable gateway connectivity":
		return "Restore gateway connectivity"
	case "Stop collector":
		return "Restart collector"
	case "Enter maintenance":
		return "Exit maintenance"
	case "Interrupt MQTT":
		return "Restore MQTT"
	}
	return ""
}

func (a *analysis) buildTrials() error {
	kind := a.Run.Template
	if kind != "EXP-03" && kind != "EXP-06" && kind != "EXP-07" {
		return nil
	}
	fault := kind == "EXP-07"
	a.note("Trial associations are temporal. Absent detections can reflect missing history. No individual action establishes causation.")
	if fault {
		a.note("Fault staleness is a cadence estimate. No live per-node failure log, acquisition-loss count or exact service downtime was recorded. Recovery uses the first good site sample.")
		a.Methods = append(a.Methods, "Fault windows include the start and exclude restoration. Assignment uses envelope time (gateway receipt or publisher measurement), an estimate of capture time. After restore counts server receipts at or after restoration for those envelopes only. First new reading uses a subsequent envelope. An interruption may prevent acquisition entirely.")
	} else {
		a.note("Response timing uses the first recorded impact, vibration start or relevant classification. Events may precede the operator marker. A missing response time is inconclusive.")
	}
	for i, m := range a.Actions {
		if m.Type != "marker" && m.Type != "disturbance_start" {
			continue
		}
		label := m.Label
		if m.Type == "disturbance_start" {
			label = "Sustained vibration"
		}
		if kind == "EXP-03" && label == "Return to stable conditions" {
			continue
		}
		restore := faultRestore(label)
		if fault && restore == "" {
			continue
		}
		t := trial{Revision: m.Revision, Label: label, Target: m.Node, At: m.At, Until: a.to, next: a.to}
		if !fault {
			span := int64(10000)
			if kind == "EXP-06" {
				span = 120000
			}
			t.Until = min(a.to, m.At+span)
			if m.Type == "disturbance_start" {
				t.Until = min(a.to, m.At+120000)
			}
		}
		for _, e := range a.Actions[i+1:] {
			if e.Type != "marker" && e.Type != "disturbance_start" && e.Type != "disturbance_end" {
				continue
			}
			if fault {
				if m.Node != "" && e.Node != "" && m.Node != e.Node {
					continue
				}
				if e.Label == restore || e.Label == "Restore normal operation" {
					t.Restored = &e.At
					t.Until = e.At
					break
				}
				if faultRestore(e.Label) != "" {
					t.Until = e.At
					t.Note = "Another fault before restoration"
					break
				}
				continue
			}
			if e.At < t.Until && e.Type != "disturbance_end" {
				t.Note = "Window clipped at next action"
			}
			t.Until = min(t.Until, e.At)
			break
		}
		if fault && t.Restored == nil {
			t.Note = "Unpaired interruption · restoration time unknown"
		}
		if t.Until == t.At {
			t.Note = "Ambiguous simultaneous markers"
		}
		a.Trials = append(a.Trials, t)
		if len(a.Trials)*len(a.Run.Nodes) > 2048 {
			return errAnalysisLimit
		}
	}
	for i := range a.Trials {
		t := &a.Trials[i]
		if i+1 < len(a.Trials) {
			t.next = a.Trials[i+1].At
		}
		w := &a.Warnings
		t.Before = w.stateAt(t.At - 1)
		t.During = w.stateAt(max(t.At-1, t.Until-1))
		if t.Restored != nil {
			t.After = w.stateAt(min(t.next-1, t.Until+120000))
		}
		for _, e := range w.Decisions {
			if e.Kind != "transition" || e.At < t.At || e.At >= t.Until {
				continue
			}
			if t.TransitionMS == nil {
				v := e.At - t.At
				t.TransitionMS = &v
			}
			if slices.Index(levels, e.State) > slices.Index(levels, e.Previous) && slices.Index(levels, e.State) >= watch {
				t.Escalations++
			}
			if slices.Index(levels, e.State) < slices.Index(levels, e.Previous) && slices.Index(levels, e.State) >= normal {
				t.Recoveries++
			}
		}
		start := sort.Search(len(w.Samples), func(j int) bool { return w.Samples[j].At >= t.At })
		for _, p := range w.Samples[start:] {
			if p.At >= t.Until {
				if t.Restored == nil || p.At >= min(t.next, t.Until+120000) {
					break
				}
				if p.Quality == "good" {
					dt := p.At - t.Until
					t.AssessmentMS = &dt
					break
				}
				continue
			}
			t.Samples++
			if p.SAI == nil && p.Coverage > 0 && (t.Partial == nil || *t.Partial < p.Observed) {
				t.Partial = numeric(p.Observed)
			}
			if p.SAI != nil && (t.MaxSAI == nil || *p.SAI > *t.MaxSAI) {
				t.MaxSAI = p.SAI
			}
			if p.Quality != "good" && t.DegradedMS == nil {
				dt := p.At - t.At
				t.DegradedMS = &dt
			}
		}
	}
	return nil
}

func (s *runStream) matchTrials() {
	r := s.report
	if r.Count == 0 {
		return
	}
	fault := s.a.Run.Template == "EXP-07"
	if !fault && r.Kind == "MOT" && s.n.unsupported("accelerometer") {
		return
	}
	if !fault && r.Kind == "ENV" && (s.n.unsupported("surface_wetness") || s.channels["Rain"] == nil) && (s.n.unsupported("soil_moisture") || s.channels["Soil raw"] == nil) {
		return
	}
	index := func(at int64) int {
		return sort.Search(len(s.events), func(i int) bool { return s.events[i].at >= at })
	}
	for i := range s.a.Trials {
		t := &s.a.Trials[i]
		if t.Target != "" && t.Target != r.Node || !fault && r.Kind == "ENV" && s.a.Run.Template != "EXP-06" {
			continue
		}
		m := trialMatch{Node: r.Node, Stream: r.Kind}
		m.Excluded = map[string]int{}
		lo, hi := index(t.At), index(t.Until)
		if r.Delayed != nil {
			m.Delayed = new(int)
		}
		if fault {
			for j := lo - 1; j >= 0; j-- {
				e := s.events[j]
				if e.valid && e.seen < t.At {
					m.Last = &e.at
					break
				}
			}
			if t.Restored != nil {
				m.UsableAfter = new(int)
				for _, e := range s.events[hi:] {
					if e.at >= t.next {
						break
					}
					if e.valid && e.latest >= t.Until && e.seen >= t.Until {
						m.First = &e.at
						break
					}
				}
			}
			expected := expectedObservations(t.At, t.Until, r.Period)
			m.Expected = &expected
		}
		for _, e := range s.events[lo:hi] {
			// A fresh field can still predate a short fault. Keep its
			// envelope in transport counts without claiming recovery.
			if fault && e.valid && e.latest < t.At {
				e.valid, e.reason = false, "before interruption"
			}
			m.record(e)
			if e.distinct && m.Delayed != nil && deliveryGate(e.seen-e.at, r.DelayLimit) == "delayed" {
				*m.Delayed++
			}
			if t.Restored != nil && e.seen >= t.Until {
				m.Recovered++
				if e.valid {
					*m.UsableAfter++
				}
			}
			if !e.valid {
				continue
			}
			if r.Kind == "MOT" {
				if m.Impacts == nil {
					m.Impacts = new(int64)
					m.Starts = new(int64)
				}
				*m.Impacts += e.impacts
				*m.Starts += e.starts
			}
			if e.impacts+e.starts > 0 && m.ResponseMS == nil && m.Note == "" && !fault && (s.a.Run.Template == "EXP-03" || t.Label == "Transient impact") {
				dt := e.at - t.At
				if dt == 0 {
					m.Note = "Same timestamp as marker"
				} else {
					m.ResponseMS = &dt
					m.Note = "First counter delta or detection flag"
				}
			}
		}
		if fault {
			m.Missing = m.missing(*m.Expected)
			if m.Last != nil {
				last := *m.Last
				limit := s.n.Cadence.limit(r.Kind)
				for _, e := range s.events[lo:hi] {
					if e.valid && e.latest >= t.At && e.at-last <= limit && e.seen <= last+limit {
						last = e.at
					}
				}
				if last+limit >= t.At && last+limit < t.Until {
					dt := last + limit - t.At
					m.Stale = &dt
				}
			}
		} else {
			points := func(name string) []seriesPoint {
				if s.n.unsupported(sensorForField[name]) {
					return nil
				}
				if c := s.channels[name]; c != nil {
					return subSeries(c.points, t.At, t.Until)
				}
				return nil
			}
			if p := points("Rain"); len(p) > 0 {
				m.Rain = numeric(p[len(p)-1].Value)
			}
			if p := points("Soil filtered"); len(p) > 0 {
				m.Soil = numeric(p[len(p)-1].Value)
			}
			m.Peak = describe(valuesOf(points("Peak"))).Max
			m.RMS = describe(valuesOf(points("RMS"))).Mean
			angles := points("Inclination")
			m.Inclination = describe(valuesOf(angles)).Max
			if ref := s.meta.ref; ref != nil {
				above := false
				if c := s.channels["Inclination"]; c != nil && t.Label == "Return to baseline" {
					before := subSeries(c.points, t.At-r.Period*2, t.At)
					above = len(before) > 0 && before[len(before)-1].Value > ref.Limits.Band
				}
				for _, p := range angles {
					if p.Value > ref.Limits.Band {
						if strings.HasPrefix(t.Label, "Raise to about ") && m.ResponseMS == nil && p.At > t.At {
							v := p.At - t.At
							m.ResponseMS = &v
							m.Note = "First reading outside baseline band · may already be displaced"
						}
						above = true
					} else if above {
						v := p.At - t.At
						m.ReturnMS = &v
						break
					}
				}
			}
			if t.Label == "Wet rain plate" && r.Kind == "ENV" && !s.n.unsupported("surface_wetness") {
				plate := s.plateWindow(t.At, t.Until)
				if plate.Wet != nil {
					m.Note = "First wet observation · preceding state unknown"
					m.ResponseMS = plate.Wet
					if plate.Before == "Wet" && plate.Initial == "Wet" {
						m.Note = "Already wet before marker"
						m.ResponseMS = nil
					} else if *plate.Wet == 0 {
						m.Note = "Wet at marker time"
						m.ResponseMS = nil
					} else if len(plate.Changes) > 0 && plate.Changes[0].To == "Wet" && plate.Changes[0].SinceAction == *plate.Wet {
						m.Note = "First wet reading after dry reading"
					}
				}
			}
			if lo > 0 && t.At-s.events[lo-1].at <= r.Period && s.events[lo-1].impacts+s.events[lo-1].starts > 0 {
				m.Note = "Event also observed just before marker · ambiguous"
				m.ResponseMS = nil
			}
			// A post-outage detection can be counted, but cannot time a response.
			last := t.At
			for _, e := range s.events[lo:hi] {
				if !e.valid || e.at-last > r.Period*3/2 {
					if m.ResponseMS != nil && *m.ResponseMS >= e.at-t.At {
						m.ResponseMS = nil
						m.Note = "Timing indeterminate across an observation gap"
					}
					if m.ReturnMS != nil && *m.ReturnMS >= e.at-t.At {
						m.ReturnMS = nil
						m.Note = "Timing indeterminate across an observation gap"
					}
					break
				}
				last = e.at
			}
		}
		if m.Valid == 0 {
			m.Note = "No valid observations in window"
		}
		t.Matches = append(t.Matches, m)
	}
}
func (a *analysis) finishTrials() {
	if a.Run.Template != "EXP-03" {
		return
	}
	var labels []string
	for _, t := range a.Trials {
		labels = appendUnique(labels, t.Label)
	}
	for _, label := range labels {
		for _, n := range a.Run.Context.Participants {
			if n.unsupported("accelerometer") {
				continue
			}
			node := n.ID
			count, valid, hits, vibs, escalated := 0, 0, 0, 0, 0
			for _, t := range a.Trials {
				if t.Label != label || t.Target != "" && t.Target != node {
					continue
				}
				count++
				if t.Escalations > 0 {
					escalated++
				}
				for _, m := range t.Matches {
					if m.Node != node || m.Valid == 0 {
						continue
					}
					valid++
					if m.Impacts != nil && *m.Impacts > 0 {
						hits++
					}
					if m.Starts != nil && *m.Starts > 0 {
						vibs++
					}
				}
			}
			if count > 0 {
				a.metric(node, 0, label, "trials", numeric(float64(count)), fmt.Sprintf("%d with data · %d impact · %d vibration · %d site escalations", valid, hits, vibs, escalated))
			}
		}
	}
}
