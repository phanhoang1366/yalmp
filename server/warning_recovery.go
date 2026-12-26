package main

import (
	"cmp"
	"slices"
	"strings"
)

type recoveryInfo struct {
	Target   string         `json:"target"`
	Status   string         `json:"status"`
	Required int64          `json:"required_ms"`
	Elapsed  int64          `json:"eligible_ms"`
	Blockers []releaseBlock `json:"blockers"`
}

type releaseBlock struct {
	Code    string   `json:"code"`
	Node    string   `json:"node,omitempty"`
	Channel string   `json:"channel,omitempty"`
	Quality string   `json:"quality,omitempty"`
	Value   *float64 `json:"value,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Below   float64  `json:"below,omitempty"`
}

// Order only the explanation. Keep the FSM's original codes and order
// intact for interruptions, transition history and older clients.
func (x releaseBlock) priority() int {
	switch x.Code {
	case "maintenance_active":
		return 0
	case "baseline_changed", "calibration_changed", "original_source_missing":
		return 1
	case "displacement_persists":
		return 2
	case "rate_not_clear":
		if x.Value != nil {
			return 3
		}
	case "movement_incomplete", "sensor_disagreement":
		return 4
	case "missing_S", "missing_R", "missing_T", "missing_D", "missing_V":
		return 5
	}
	return 6
}

// Project only failed predicates returned by release. No comparisons or
// progress estimates here. A timer exists only if decide proposed one.
func (d *warningDecision) explainRecovery(p warningProfile, b warningFrame, level int, v warningLevel, blocks []string, strongest string) {
	if d.Supported {
		d.SupportRule = strongest
	}
	r := &recoveryInfo{Target: levels[level-1], Status: "ready", Required: v.Recovery * 1000, Blockers: []releaseBlock{}}
	d.Recovery = r
	for _, c := range d.Candidates {
		if c.Rule == "recovery_confirmed" {
			r.Status, r.Elapsed = "pending", c.Elapsed
		}
	}
	if len(blocks) == 0 {
		return
	}
	r.Status = "blocked"
	features := make(map[string]map[string]saiFeature, len(b.Result.Nodes))
	for _, n := range b.Result.Nodes {
		features[n.ID] = n.Features
	}
	motion := make(map[string]motionEvidence, len(b.Motion))
	for _, m := range b.Motion {
		motion[m.Node] = m
	}
	for _, block := range blocks {
		code, arg, _ := strings.Cut(block, ":")
		x := releaseBlock{Code: code}
		switch code {
		case "original_source_missing", "movement_incomplete", "baseline_changed", "calibration_changed":
			x.Node, x.Channel, _ = strings.Cut(arg, "/")
			metric := features[x.Node][x.Channel].saiMetric
			if x.Channel == "S_trend" {
				metric = features[x.Node]["S"].Parts["trend"]
			}
			x.Quality = metric.Quality
			if metric.Available && (code == "original_source_missing" || code == "movement_incomplete") {
				x.Quality = "ineligible_clock"
			}
		case "release_score_not_met":
			x.Value, x.Unit, x.Below = &b.ClearCeiling, "points", v.Release
		case "displacement_persists", "rate_not_clear":
			x.Node = arg
			m := motion[arg]
			if code == "displacement_persists" {
				x.Channel, x.Value, x.Unit, x.Below = "T", &m.Tilt, "deg", v.ReleaseTilt
			} else {
				x.Channel, x.Value, x.Unit, x.Below = "D", m.Rate, "deg/min", p.ReleaseRate
			}
		default:
			if channel, ok := strings.CutPrefix(code, "missing_"); ok {
				x.Channel, x.Quality = channel, arg
			}
		}
		r.Blockers = append(r.Blockers, x)
	}
	slices.SortStableFunc(r.Blockers, func(a, b releaseBlock) int { return cmp.Compare(a.priority(), b.priority()) })
}
