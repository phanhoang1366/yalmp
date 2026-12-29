package main

import (
	"fmt"
	"strings"
)

type observationWindow struct {
	Filtered    int          `json:"filtered_count,omitempty"`
	Duration    int64        `json:"duration_ms"`
	Expected    int64        `json:"expected"`
	Included    int          `json:"included"`
	Coverage    *float64     `json:"coverage_pct"`
	Longest     int64        `json:"longest_gap_ms"`
	Gaps        int          `json:"significant_gaps"`
	Segments    int          `json:"segments"`
	Interrupted bool         `json:"interrupted"`
	Withheld    bool         `json:"derivations_withheld,omitempty"`
	Warmups     int          `json:"warmup_periods"`
	WarmSamples int          `json:"warmup_samples"`
	Range       *rangeCounts `json:"calibration,omitempty"`
}

type rangeCounts struct {
	Revision    int      `json:"revision"`
	Provisional bool     `json:"provisional"`
	Dry         int      `json:"dry_adc"`
	Wet         int      `json:"wet_adc"`
	Eligible    int      `json:"eligible"`
	BeyondDry   int      `json:"beyond_dry"`
	BeyondWet   int      `json:"beyond_wet"`
	AtDry       int      `json:"at_dry"`
	AtWet       int      `json:"at_wet"`
	Within      int      `json:"within"`
	Clamped     *float64 `json:"clamped_pct"`
}

func (c *rangeCounts) label() string {
	if c == nil {
		return "Calibration unavailable"
	}
	if c.Eligible == 0 {
		return "No calibrated readings"
	}
	var parts []string
	for i, n := range []int{c.BeyondWet, c.BeyondDry, c.AtWet, c.AtDry, c.Within} {
		if n > 0 {
			parts = append(parts, []string{"Beyond wet reference", "Beyond dry reference", "At wet reference", "At dry reference", "Within range"}[i])
		}
	}
	if len(parts) > 1 {
		return fmt.Sprintf("Mixed · %s · %.1f%% clamped", strings.Join(parts, " / "), *c.Clamped)
	}
	return parts[0]
}

func (o *observationWindow) label() string {
	text := "Raw interval covered"
	if o.Included == 0 {
		text = "No eligible observations"
	} else if o.Interrupted {
		text = "Interrupted · " + fixedText(o.Coverage, 1) + "%"
	}
	if o.Withheld {
		text += " · Derivations withheld after configuration change"
	} else if o.Included > 0 && o.Filtered == 0 {
		return text + " · Filtered values not ready"
	}
	if o.Range != nil && o.Range.Within == o.Range.Eligible && o.Range.Eligible > 0 {
		return text
	}
	return text + " · " + o.Range.label()
}

// Charge boundary gaps as well as internal gaps. A restarted acquisition
// breaks continuity even when it happens between two on-time packets.
func measureWindow(points []seriesPoint, from, to, period int64) *observationWindow {
	o := &observationWindow{Duration: to - from, Expected: (to - from + period - 1) / period, Included: len(points), Coverage: temporalCoverage(points, from, to, period)}
	last := from
	gap := func(t int64) bool {
		delta := t - last
		last = t
		o.Longest = max(o.Longest, delta)
		if delta > period*3/2 {
			o.Gaps++
			return true
		}
		return false
	}
	for i, p := range points {
		if gap(p.At) || i == 0 || p.Break {
			o.Segments++
		}
	}
	gap(to)
	o.Interrupted = o.Gaps > 0 || o.Segments > 1 || o.Coverage == nil || *o.Coverage < 80
	return o
}

func (s *runStream) soilWindow(i int) *observationWindow {
	step := s.a.Run.Steps[i]
	lo, hi := step.ObserveFrom, step.ObserveUntil
	var p []seriesPoint
	if c := s.channels["Soil raw"]; c != nil {
		p = subSeries(c.points, lo, hi)
	}
	o := measureWindow(p, lo, hi, s.report.Period)
	o.Withheld = hi > s.meta.calEnd
	q := s.soilQuality[i+1]
	o.WarmSamples, o.Warmups = q["warm-up"], q["warm-up starts"]
	var filtered []seriesPoint
	if f := s.channels["Soil filtered"]; f != nil {
		filtered = subSeries(f.points, lo, hi)
		o.Filtered = len(filtered)
	}
	cal := s.n.Soil
	if !cal.SoilUsable() || lo >= s.meta.calEnd {
		return o
	}
	c := &rangeCounts{Revision: cal.Version, Dry: *cal.Dry, Wet: *cal.Wet, Provisional: *cal.Provisional}
	o.Range = c
	for _, v := range filtered {
		switch cal.SoilRange(v.Value).Status {
		case "beyond_wet_reference":
			c.BeyondWet++
		case "beyond_dry_reference":
			c.BeyondDry++
		case "at_wet_reference":
			c.AtWet++
		case "at_dry_reference":
			c.AtDry++
		case "within_range":
			c.Within++
		default:
			continue
		}
		c.Eligible++
	}
	if c.Eligible > 0 {
		c.Clamped = numeric(100 * float64(c.BeyondWet+c.BeyondDry) / float64(c.Eligible))
	}
	return o
}

var sensorForField = map[string]string{
	"Soil raw": "soil_moisture", "Soil filtered": "soil_moisture", "Relative soil": "soil_moisture",
	"Rain": "surface_wetness", "Plate": "surface_wetness", "Temperature": "temperature",
	"Humidity": "humidity", "Pressure": "pressure", "Light": "ambient_light",
}

func (n participant) unsupported(key string) bool {
	enabled, known := n.Capabilities[key]
	return known && !enabled
}

// A capability map may be sparse. Never infer a channel from a publisher
// family, or use today's metadata to fill in an old experiment.
func (s *runStream) applicability() bool {
	var field, key string
	configured := false
	switch s.a.Run.Template {
	case "EXP-05A":
		if s.report.Kind != "ENV" {
			return true
		}
		field, key, configured = "Rain", "surface_wetness", s.n.Rain != nil
	case "EXP-05B":
		if s.report.Kind != "ENV" {
			return true
		}
		field, key, configured = "Soil raw", "soil_moisture", s.n.Soil != nil
	case "EXP-01", "EXP-02", "EXP-03", "EXP-04":
		if s.report.Kind != "MOT" {
			return true
		}
		field, key, configured = "Inclination", "accelerometer", s.n.Baseline > 0
	default:
		return true
	}
	enabled, known := s.n.Capabilities[key]
	prefix := s.n.ID + " · " + field
	c := s.channels[field]
	switch {
	case known && !enabled:
		s.a.note(prefix + " unsupported at start.")
		return false
	case c != nil && len(c.points) > 0:
		return true
	case c != nil:
		s.a.note(prefix + " · No eligible observations. Check invalid readings and exclusions.")
	case enabled || configured:
		s.a.missingTarget = true
		if s.a.History["outside_retention"] == true {
			s.a.note(prefix + " · Outside retention. Observations may have expired.")
		} else {
			s.a.note(prefix + " · Configured or supported, no observations in this run.")
		}
	case len(s.n.Capabilities) == 0:
		s.a.note(prefix + " · Capability metadata unavailable at start.")
	default:
		// No declaration, configured sensor or measurements for this channel.
		return false
	}
	return c != nil
}
