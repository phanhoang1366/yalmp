package main

import (
	"math"
	"slices"
	"slopewatch/internal/calibration"
	"strings"
)

// Unavailable measurements and scores encode as null. Durations are in
// milliseconds and cover only observed, eligible time.
type saiMetric struct {
	// Soil subcomponents are shown independently under one selected source.
	PartWeight       float64  `json:"component_weight,omitempty"`
	PartContribution *float64 `json:"component_contribution,omitempty"`
	Value            *float64 `json:"value"`
	Unit             string   `json:"unit"`
	Score            *float64 `json:"score"`
	Available        bool     `json:"available"`
	Quality          string   `json:"quality"`
	At               int64    `json:"at,omitempty"`
	Window           int64    `json:"window_s,omitempty"`
	Samples          int      `json:"samples"`
	Coverage         *float64 `json:"coverage,omitempty"`
	Eligible         int64    `json:"eligible_ms,omitempty"`
	ShortReceiptSpan bool     `json:"short_receipt_span,omitempty"`
	Active           *int64   `json:"active_ms,omitempty"`
}
type saiFeature struct {
	Range *calibration.SoilRange `json:"calibration_range,omitempty"`
	// Preserve the exact acquisition behind the selected measurement.
	clock evidenceClock
	saiMetric
	Weight          float64              `json:"weight"`
	AvailableWeight float64              `json:"available_weight"`
	Contribution    *float64             `json:"contribution"`
	Node            string               `json:"node,omitempty"`
	Selection       string               `json:"selection,omitempty"`
	Parts           map[string]saiMetric `json:"components,omitempty"`
	Calibration     *calibration.Profile `json:"calibration,omitempty"`
	Baseline        int                  `json:"baseline_revision,omitempty"`
	RawDeviation    *float64             `json:"latest_deviation_deg,omitempty"`
}
type saiNode struct {
	quiet                                   []saiPoint
	since                                   int64
	expectsMotion, expectsSoil, expectsRain bool
	ID                                      string                `json:"node"`
	Group                                   string                `json:"comparison_group,omitempty"`
	Connectivity                            string                `json:"connectivity"`
	Features                                map[string]saiFeature `json:"features"`
}
type saiSpread struct {
	Feature  string  `json:"feature"`
	Group    string  `json:"comparison_group"`
	LowNode  string  `json:"low_node"`
	HighNode string  `json:"high_node"`
	Points   float64 `json:"points"`
}
type saiResult struct {
	At           int64                 `json:"at"`
	Site         string                `json:"site"`
	Profile      string                `json:"profile"`
	Version      int                   `json:"version"`
	Status       string                `json:"status"`
	Quality      string                `json:"quality"`
	SAI          *float64              `json:"sai"`
	Observed     float64               `json:"observed_contribution"`
	Weight       float64               `json:"available_weight"`
	Lower        float64               `json:"lower_bound"`
	Upper        float64               `json:"upper_bound"`
	Features     map[string]saiFeature `json:"features"`
	Contributors []string              `json:"contributing_nodes"`
	Reasons      []string              `json:"reasons"`
	Disagreement []saiSpread           `json:"disagreements"`
	Nodes        []saiNode             `json:"nodes"`
}

var saiUnits = map[string]string{"T": "deg", "D": "deg/min", "S": "relative_percent", "R": "wet_percent", "V": "active_percent", "S_level": "relative_percent", "S_trend": "pp/min"}

func missingMetric(key, reason string) saiMetric {
	return saiMetric{Unit: saiUnits[key], Quality: reason}
}
func (p saiProfile) missing(key, reason string) saiFeature {
	f := saiFeature{saiMetric: missingMetric(key, reason), Weight: p.Weights[key]}
	if key == "S" {
		f.Parts = p.soilParts(missingMetric("S_level", reason), missingMetric("S_trend", reason))
	}
	return f
}
func (p saiProfile) node(n member, conn, reason string) saiNode {
	result := saiNode{ID: n.ID, Group: n.ComparisonGroup, Connectivity: conn, Features: map[string]saiFeature{}}
	for _, key := range featureIDs {
		result.Features[key] = p.missing(key, reason)
	}
	return result
}
func (m *saiMetric) measure(x float64, curve saiCurve) {
	if !finiteScore(x) {
		m.Available, m.Value, m.Score = false, nil, nil
		m.Quality = "invalid"
		return
	}
	m.Value = &x
	if curve == nil {
		v := min(100., max(0., x))
		m.Score = &v
	} else {
		m.Score = curve.normalize(x)
	}
	m.Available = true
	m.Quality = "good"
}

// Both R and V count only classified pairs. The interval crossing a
// change of state contributes observed time, but no confirmed active time.
type saiDuration struct {
	from, step, gap           int64
	last, firstSeen, lastSeen int64
	known, active             bool
	observed, confirmed       int64
	samples                   int
}

func (d *saiDuration) add(at, seen int64, known, active bool) {
	if known && at > d.from {
		d.samples++
		if d.samples == 1 {
			d.firstSeen = seen
		}
		d.lastSeen = seen
		if d.known && at > d.last && at-d.last <= d.gap {
			ms := min(d.step, at-max(d.from, d.last))
			d.observed += ms
			if d.active && active {
				d.confirmed += ms
			}
		}
	}
	d.last, d.known, d.active = at, known, active
}

func (p saiProfile) duration(key, reason string, d saiDuration, seconds int64) saiFeature {
	m := missingMetric(key, "insufficient_coverage")
	m.Window, m.At, m.Samples, m.Eligible = seconds, d.last, d.samples, d.observed
	fraction := float64(d.observed) / float64(seconds*1000)
	m.Coverage = &fraction
	if d.observed > 0 {
		m.Active = &d.confirmed
	}
	if reason != "" {
		m.Quality = reason
	} else if d.samples >= 2 && fraction >= p.Minimum &&
		float64(d.lastSeen-d.firstSeen+d.step) >= p.Minimum*float64(seconds*1000) {
		m.measure(100*float64(d.confirmed)/float64(d.observed), nil)
	}
	return p.feature(key, m)
}
func (p saiProfile) feature(key string, m saiMetric) saiFeature {
	f := saiFeature{saiMetric: m, Weight: p.Weights[key]}
	if m.Available && m.Score != nil {
		v := *m.Score * f.Weight
		f.AvailableWeight = f.Weight
		f.Contribution = &v
	}
	return f
}
func (p saiProfile) soilParts(level, trend saiMetric) map[string]saiMetric {
	level.PartWeight = p.Weights["S"] * p.LevelFraction
	trend.PartWeight = p.Weights["S"] * (1 - p.LevelFraction)
	if level.Available {
		points := *level.Score * level.PartWeight
		level.PartContribution = &points
		if trend.Available {
			points := *trend.Score * trend.PartWeight
			trend.PartContribution = &points
		}
	}
	return map[string]saiMetric{"level": level, "trend": trend}
}
func (p saiProfile) soilFeature(level, trend saiMetric, cal *calibration.Profile) saiFeature {
	f := p.missing("S", level.Quality)
	f.Calibration = cal
	f.Parts = p.soilParts(level, trend)
	f.At, f.Value, f.Samples = level.At, level.Value, level.Samples
	if !level.Available {
		return f
	}
	score := p.LevelFraction * *level.Score
	f.AvailableWeight = f.Weight * p.LevelFraction
	f.Quality = "trend_unavailable"
	if trend.Available {
		score += (1 - p.LevelFraction) * *trend.Score
		f.Score = &score
		f.Available = true
		f.AvailableWeight = f.Weight
		f.Quality = "good"
	}
	points := score * f.Weight
	f.Contribution = &points
	return f
}

// Selection uses observed points first, then greater measured weight, then
// lexicographic node ID. A partial winning pair keeps its own missing part.
func (r *saiResult) selectGroup(keys []string, selection string) {
	best := -1
	var points, weight float64
	for i, n := range r.Nodes {
		var sum, w float64
		valid := false
		for _, k := range keys {
			f := n.Features[k]
			if f.Contribution != nil {
				valid = true
				sum += *f.Contribution
				w += f.AvailableWeight
			}
		}
		if valid && (best < 0 || sum > points || sum == points && w > weight) {
			best, points, weight = i, sum, w
		}
	}
	for _, k := range keys {
		if best < 0 {
			// Surface a specific failure when all capable nodes agree.
			// Mixed failures stay separate in the per-node diagnostics.
			reason := ""
			for _, n := range r.Nodes {
				q := n.Features[k].Quality
				if q == "unsupported" {
					continue
				}
				if reason != "" && reason != q {
					reason = "no_eligible_source"
					break
				}
				reason = q
			}
			if reason != "" {
				f := r.Features[k]
				f.Quality = reason
				for id, m := range f.Parts {
					m.Quality = reason
					f.Parts[id] = m
				}
				r.Features[k] = f
			}
			continue
		}
		f := r.Nodes[best].Features[k]
		f.Node = r.Nodes[best].ID
		f.Selection = selection
		r.Features[k] = f
	}
}
func (r *saiResult) compare(p saiProfile, key string) {
	type limits struct {
		lo, hi    float64
		low, high string
	}
	groups := map[string]limits{}
	for _, n := range r.Nodes {
		f := n.Features[key]
		if n.Group == "" || !f.Available {
			continue
		}
		value := *f.Score
		g, ok := groups[n.Group]
		if !ok || value < g.lo {
			g.low, g.lo = n.ID, value
		}
		if !ok || value > g.hi {
			g.high, g.hi = n.ID, value
		}
		groups[n.Group] = g
	}
	for id, g := range groups {
		if g.hi-g.lo >= p.Disagreement {
			r.Disagreement = append(r.Disagreement, saiSpread{key, id, g.low, g.high, g.hi - g.lo})
		}
	}
}

// fuseSAI is pure. Site membership is resolved by the caller. It can be
// evaluated by a later scheduler without HTTP or database writes.
func fuseSAI(p saiProfile, t int64, site string, nodes []saiNode, quality string) saiResult {
	r := saiResult{At: t, Site: site, Profile: p.ID, Version: p.Version, Quality: quality,
		Nodes: slices.Clone(nodes), Features: map[string]saiFeature{}, Reasons: []string{}, Contributors: []string{}, Disagreement: []saiSpread{}}
	slices.SortFunc(r.Nodes, func(a, b saiNode) int { return strings.Compare(a.ID, b.ID) })
	for _, k := range featureIDs {
		r.Features[k] = p.missing(k, "no_eligible_source")
		r.compare(p, k)
	}
	slices.SortFunc(r.Disagreement, func(a, b saiSpread) int {
		if a.Feature != b.Feature {
			return strings.Compare(a.Feature, b.Feature)
		}
		return strings.Compare(a.Group, b.Group)
	})
	r.selectGroup([]string{"T", "D"}, "largest_paired_contribution")
	for _, k := range []string{"S", "R", "V"} {
		r.selectGroup([]string{k}, "largest_observed_contribution")
	}
	complete := true
	for _, k := range featureIDs {
		f := r.Features[k]
		if f.Contribution != nil && f.AvailableWeight > 0 {
			r.Observed += *f.Contribution
			r.Weight += f.AvailableWeight
			r.Contributors = append(r.Contributors, f.Node)
			if f.Calibration != nil && f.Calibration.Provisional != nil && *f.Calibration.Provisional {
				r.Reasons = append(r.Reasons, k+":provisional_calibration")
			}
		}
		if !f.Available && f.Weight > 0 {
			complete = false
			r.Reasons = append(r.Reasons, k+":"+f.Quality)
		}
	}
	slices.Sort(r.Contributors)
	r.Contributors = slices.Compact(r.Contributors)
	if len(r.Disagreement) > 0 {
		r.Reasons = append(r.Reasons, "sensor_disagreement")
	}
	if quality != "available" {
		r.Reasons = append(r.Reasons, "site:"+quality)
	}
	r.Observed = min(100., r.Observed)
	r.Lower = r.Observed
	r.Upper = min(100., r.Lower+100*math.Max(0, 1-r.Weight))
	switch {
	case complete:
		r.Status = "complete"
		r.Weight = 1
		r.Upper = r.Lower
		r.SAI = &r.Lower
	case r.Weight > 0:
		r.Status = "partial"
	default:
		r.Status = "unavailable"
	}
	return r
}
