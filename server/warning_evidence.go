package main

import (
	"slices"
	"strings"
)

// Channel names are node/T, node/D, node/V, node/S or node/R. Node IDs
// cannot contain a slash. Only clocks from admitted SAI evidence enter here.
type evidenceClock struct {
	At       int64  `json:"at"`
	Seen     int64  `json:"seen"`
	Session  string `json:"session"`
	Gateway  string `json:"gateway_session,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Step     int64  `json:"cadence_ms"`
	Gap      int64  `json:"max_gap_ms"`
	Revision int    `json:"revision,omitempty"`
	Since    int64  `json:"eligible_since,omitempty"`
}

type motionEvidence struct {
	Node     string   `json:"node"`
	Tilt     float64  `json:"inclination_deg"`
	Rate     *float64 `json:"rate_deg_min"`
	Recent   *float64 `json:"recent_deg_min"`
	Baseline int      `json:"baseline_revision"`
}

type warningFrame struct {
	Result               saiResult                `json:"assessment"`
	Motion               []motionEvidence         `json:"movement"`
	Clocks               map[string]evidenceClock `json:"observations"`
	quality              string
	Latest               int64    `json:"last_eligible_at,omitempty"`
	ObservationMinimum   float64  `json:"minimum_observation_coverage"`
	ClearCeiling         float64  `json:"clearance_score_ceiling"`
	ClearFraction        float64  `json:"clearance_coverage"`
	Blocks               []string `json:"clearance_blocks"`
	scoreKeys, clearKeys []string
	scoreReady           bool
}

func (p warningProfile) clock(s saiProfile, t int64, key string, f saiFeature, since int64) (evidenceClock, bool) {
	c := f.clock
	c.Since = since
	if c.At <= 0 || c.Seen <= 0 || c.Session == "" || c.Step <= 0 || c.At > t || c.Seen > t || c.Mode == "portable" && key != "S" && key != "R" {
		return c, false
	}
	age, delay := p.MotionAge, s.Delay
	c.Gap = s.MotionGap
	if key == "S" || key == "R" {
		age = int64(p.EnvAge * float64(c.Step))
		delay = c.Step
		c.Gap = int64(s.EnvGap * float64(c.Step))
		if key == "R" && f.Calibration != nil {
			c.Gap = min(c.Gap, f.Calibration.MaxGap)
		}
	}
	return c, t-c.At <= age && t-c.Seen <= age && deliveryGate(c.Seen-c.At, delay) == "within_limits"
}

// The long regression alone can remain steep for most of a minute after
// a single step. Require agreement from a shorter, quiet sample window.
func (p warningProfile) movement(s saiProfile, n saiNode) motionEvidence {
	tilt := n.Features["T"]
	m := motionEvidence{Node: n.ID, Tilt: *tilt.Value, Baseline: tilt.Baseline}
	if d := n.Features["D"]; d.Available {
		m.Rate = d.Value
		_, points := s.window("D", n.quiet, tilt.At, p.Recent, 1000)
		if v, ok := regression(points, tilt.At, 0); ok {
			m.Recent = &v
		}
	}
	return m
}

// Clearance divides two sums of at most five nonnegative weights, with
// one possible soil fraction product. Allow only their rounding error
// (eight binary64 epsilons relative to the required fraction).
func meetsClearanceCoverage(observed, required float64) bool {
	return observed >= required || required-observed <= required*(8*0x1p-52)
}

func (p warningProfile) evidence(s saiProfile, r saiResult) warningFrame {
	b := warningFrame{Result: r, Clocks: map[string]evidenceClock{}, Motion: []motionEvidence{}, Blocks: []string{}, scoreReady: true}
	b.ObservationMinimum = s.Minimum
	expected := map[string]bool{}
	for _, n := range r.Nodes {
		if n.expectsMotion {
			expected["T"], expected["D"], expected["V"] = true, true, true
		}
		expected["S"] = expected["S"] || n.expectsSoil
		expected["R"] = expected["R"] || n.expectsRain
		for _, key := range featureIDs {
			f := n.Features[key]
			if f.Contribution == nil {
				continue
			}
			c, live := p.clock(s, r.At, key, f, n.since)
			if !live {
				continue
			}
			if key == "T" {
				if f.Value == nil || f.Baseline == 0 || !n.expectsMotion {
					continue
				}
				b.Motion = append(b.Motion, p.movement(s, n))
			}
			b.Clocks[n.ID+"/"+key] = c
			if key == "S" && f.Parts["trend"].Available {
				b.Clocks[n.ID+"/S_trend"] = c
			}
			b.Latest = max(b.Latest, c.At)
		}
		// A second quiet instrument cannot demonstrate recovery of an
		// unobserved or still-displaced mount.
		if n.expectsMotion {
			for _, k := range []string{"T", "D", "V"} {
				id := n.ID + "/" + k
				if _, ok := b.Clocks[id]; !ok {
					b.Blocks = append(b.Blocks, "movement_incomplete:"+id)
				} else {
					b.clearKeys = append(b.clearKeys, id)
				}
			}
		}
	}
	var total, observed float64
	b.ClearCeiling = r.Observed
	for _, k := range featureIDs {
		f := r.Features[k]
		id := f.Node + "/" + k
		_, live := b.Clocks[id]
		if f.Contribution != nil && *f.Contribution > 0 {
			if live {
				b.scoreKeys = append(b.scoreKeys, id)
				if trend := f.Parts["trend"]; k == "S" && trend.Available && trend.Score != nil && *trend.Score > 0 {
					b.scoreKeys = append(b.scoreKeys, f.Node+"/S_trend")
				}
			} else {
				b.scoreReady = false
			}
		}
		if !expected[k] {
			continue
		}
		weight := s.Weights[k]
		total += weight
		if !live {
			why := f.Quality
			if f.Contribution != nil {
				why = "ineligible_clock"
				b.ClearCeiling -= *f.Contribution
			}
			b.Blocks = append(b.Blocks, "missing_"+k+":"+why)
			b.ClearCeiling += weight * 100
			continue
		}
		observed += f.AvailableWeight
		b.ClearCeiling += 100 * (weight - f.AvailableWeight)
		if k == "S" || k == "R" {
			b.clearKeys = append(b.clearKeys, id)
			if k == "S" && f.Parts["trend"].Available {
				b.clearKeys = append(b.clearKeys, f.Node+"/S_trend")
			}
		}
	}
	b.ClearCeiling = min(100., b.ClearCeiling)
	if total > 0 {
		b.ClearFraction = observed / total
	}
	if !meetsClearanceCoverage(b.ClearFraction, p.ClearFraction) || len(b.clearKeys) == 0 {
		b.Blocks = append(b.Blocks, "insufficient_evidence")
	}
	if !b.scoreReady {
		b.Blocks = append(b.Blocks, "stale_evidence")
	}
	if len(r.Disagreement) > 0 {
		b.Blocks = append(b.Blocks, "sensor_disagreement")
	}
	if slices.Contains(r.Reasons, "site:maintenance") {
		b.Blocks = append(b.Blocks, "maintenance_active")
	}
	if len(b.scoreKeys) == 0 {
		b.scoreReady = false
	}
	switch {
	case r.Quality == "paused":
		b.quality = "paused"
	case len(b.Clocks) == 0:
		b.quality = "unavailable"
	case len(b.Blocks) > 0:
		b.quality = "insufficient"
	case r.Quality != "available" || r.Status != "complete" || len(r.Reasons) > 0:
		b.quality = "degraded"
	default:
		b.quality = "good"
	}
	return b
}

func (b warningFrame) selectedMotion() (motionEvidence, bool) {
	for _, m := range b.Motion {
		if m.Node == b.Result.Features["T"].Node {
			return m, true
		}
	}
	return motionEvidence{}, false
}

// Angular comparison may differ from an exact degree boundary by a few
// ulps after acos. No tolerance is applied to the score thresholds.
func reaches(v, limit float64) bool { return v >= limit-1e-9 }
func (p warningProfile) progressing(m motionEvidence, rate float64) bool {
	return m.Rate != nil && m.Recent != nil && reaches(*m.Rate, rate) && reaches(*m.Recent, p.RateFraction*rate)
}

func (p warningProfile) scoreCondition(b warningFrame, target int, threshold float64) ([]string, string) {
	if b.Result.Observed < threshold {
		return nil, "score_below_threshold"
	}
	if !b.scoreReady {
		return nil, "score_evidence_unavailable"
	}
	keys := slices.Clone(b.scoreKeys)
	if target == watch {
		for _, key := range keys {
			if !strings.HasSuffix(key, "/V") {
				return keys, ""
			}
		}
		return nil, "vibration_only"
	}
	m, ok := b.selectedMotion()
	if !ok {
		return nil, "movement_required"
	}
	angle, departure, rate := p.Watch.Tilt, p.Departure, p.Credible
	if target == critical {
		angle, departure, rate = p.Warning.Tilt, p.SevereTilt, p.Severe
	}
	growing := p.progressing(m, rate)
	if !reaches(m.Tilt, angle) && !(reaches(m.Tilt, departure) && growing) {
		return nil, "movement_below_threshold"
	}
	if d := b.Result.Features["D"].Contribution; d != nil && b.Result.Observed-*d < threshold && !p.progressing(m, p.Credible) {
		return nil, "progress_unconfirmed"
	}
	keys = append(keys, m.Node+"/T")
	if !reaches(m.Tilt, angle) {
		keys = append(keys, m.Node+"/D")
	}
	return keys, ""
}
