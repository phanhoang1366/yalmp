package main

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// These short, provider-independent values are frozen in the outbox alongside
// the decision. Older rows carry only the original Measurements text.
type noticeMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Node  string `json:"node,omitempty"`
	Note  string `json:"note,omitempty"`
}

func (x *notification) addMetric(name, value, node, note string) {
	if value != "" && len(x.Metrics) < 3 {
		x.Metrics = append(x.Metrics, noticeMetric{name, value, node, note})
	}
}

func noticeRate(v *float64) string {
	s := fixedText(v, 2)
	if s != "0.00" && !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s
}

// Read the policy paired with this decision only at enqueue time. Missing
// history must never fall back to the current profile or laboratory defaults.
func (c warningChange) noticeLevel() warningLevel {
	v := c.view
	var stored struct {
		Warning warningProfile `json:"warning"`
	}
	if v.Policy == "" || c.policy.digest != v.Policy || json.Unmarshal([]byte(c.policy.definition), &stored) != nil ||
		stored.Warning.ID != v.Profile || stored.Warning.Version != v.Version {
		return warningLevel{}
	}
	switch v.State {
	case "WATCH":
		return stored.Warning.Watch
	case "WARNING":
		return stored.Warning.Warning
	case "CRITICAL":
		return stored.Warning.Critical
	}
	return warningLevel{}
}

func (x *notification) describeDecision(c warningChange) {
	v := c.view
	proof := v.Confirmed
	var node, minimum string
	if proof != nil {
		node = proof.Node
		if proof.Required > 0 {
			minimum = strconv.FormatFloat(float64(proof.Required)/1000, 'f', -1, 64) + " s"
		}
	}
	switch {
	case x.Rule == "initial_normal":
		x.Reason = "The initial assessment met the conditions for NORMAL."
	case x.Category == "recovery":
		x.Reason = "Score and movement checks met the recovery conditions for a lower warning level."
		if x.State == "NORMAL" {
			x.Reason = "Measurements met the recovery conditions for a return to NORMAL."
		}
		x.movement(v, "")
	case strings.HasPrefix(x.Rule, "inclination_"):
		x.Reason = "Relative inclination stayed at or above the " + strings.ToLower(x.State) + " threshold."
		x.movement(v, node)
		if limit := c.noticeLevel().Tilt; limit > 0 {
			x.addMetric("Inclination threshold", fixedText(&limit, 2)+"°", "", "")
		}
		x.addMetric("Minimum hold", minimum, "", "")
	case x.Rule == "progressive_critical":
		x.Reason = "Inclination reached the warning threshold and both short and long trends confirmed continued movement."
		x.movement(v, node)
	case strings.HasPrefix(x.Rule, "score_"):
		x.Reason = "The combined contributions and supporting evidence met the escalation conditions."
		if limit := c.noticeLevel().Score; limit > 0 {
			x.Reason = "The combined contributions met the " + strconv.FormatFloat(limit, 'f', -1, 64) + "-point threshold and the required evidence checks passed."
		}
		x.contributors(v)
	default:
		x.Reason = "The evaluator confirmed the change in warning level."
		x.movement(v, node)
	}
	if minimum != "" && !strings.HasPrefix(x.Rule, "inclination_") {
		x.Reason += " The rule required at least " + minimum + " of eligible evidence."
	}
}

// A direct override can come from a different instrument than the scored
// pair. Never borrow a missing channel from a different instrument.
func (x *notification) movement(v *warningView, node string) {
	trend := !strings.HasPrefix(x.Rule, "inclination_")
	features := v.Result.Features
	if node != "" {
		for _, m := range v.Motion {
			if m.Node != node {
				continue
			}
			x.addMetric("Inclination", fixedText(&m.Tilt, 2)+"°", node, "")
			if trend && m.Rate != nil {
				x.addMetric("Inclination trend", noticeRate(m.Rate)+"°/min", node, "")
			}
			if x.Rule == "progressive_critical" && m.Recent != nil {
				x.addMetric("Short-term trend", noticeRate(m.Recent)+"°/min", node, "")
			}
			return
		}
		for _, n := range v.Result.Nodes {
			if n.ID == node {
				features = n.Features
				break
			}
		}
	}
	for _, key := range []string{"T", "D"} {
		f := features[key]
		if !f.Available || f.Value == nil || (node != "" && f.Node != "" && f.Node != node) {
			continue
		}
		source := cmp.Or(f.Node, node)
		if source == "" {
			continue
		}
		if key == "T" {
			x.addMetric("Inclination", fixedText(f.Value, 2)+"°", source, "")
		} else if trend {
			x.addMetric("Inclination trend", noticeRate(f.Value)+"°/min", source, "")
		}
	}
}

func calibrationNote(f saiFeature) string {
	var notes []string
	if cal := f.Calibration; cal != nil && cal.Provisional != nil && *cal.Provisional {
		notes = append(notes, "Provisional calibration")
	}
	if r := f.Range; r != nil {
		switch r.Status {
		case "beyond_wet_reference":
			notes = append(notes, "Beyond wet reference")
		case "beyond_dry_reference":
			notes = append(notes, "Beyond dry reference")
		default:
			if r.Clamped {
				notes = append(notes, "Outside calibration range")
			}
		}
	}
	return strings.Join(notes, " · ")
}

// Score rules have no dedicated soil or vibration trigger. Rank actual
// weighted contributions, including individually available soil components.
func (x *notification) contributors(v *warningView) {
	type contribution struct {
		points float64
		metric noticeMetric
	}
	var ranked []contribution
	for _, key := range []string{"T", "D", "S", "R", "V"} {
		f := v.Result.Features[key]
		if f.Node == "" || f.Contribution == nil || *f.Contribution <= 0 {
			continue
		}
		add := func(label, unit string, m saiMetric, points *float64, rate bool) {
			if !m.Available || m.Value == nil || points == nil || *points <= 0 {
				return
			}
			value := fixedText(m.Value, 1)
			if rate {
				value = noticeRate(m.Value)
			} else if key == "T" {
				value = fixedText(m.Value, 2)
			}
			ranked = append(ranked, contribution{*points, noticeMetric{label, value + unit, f.Node, calibrationNote(f)}})
		}
		switch key {
		case "T":
			add("Inclination", "°", f.saiMetric, f.Contribution, false)
		case "D":
			add("Inclination trend", "°/min", f.saiMetric, f.Contribution, true)
		case "S":
			level, trend := f.Parts["level"], f.Parts["trend"]
			add("Relative soil moisture", "%", level, level.PartContribution, false)
			add("Wetting trend", " pp/min", trend, trend.PartContribution, true)
		case "R":
			add("Surface wetness", "%", f.saiMetric, f.Contribution, false)
		case "V":
			add("Vibration activity", "%", f.saiMetric, f.Contribution, false)
		}
	}
	slices.SortStableFunc(ranked, func(a, b contribution) int { return cmp.Compare(b.points, a.points) })
	for _, item := range ranked[:min(3, len(ranked))] {
		x.Metrics = append(x.Metrics, item.metric)
	}
}
