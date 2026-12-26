package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
)

//go:embed deploy/warning.laboratory-v1.json
var laboratoryWarning []byte

type warningLevel struct {
	Score       float64 `json:"score"`
	Hold        int64   `json:"hold_s"`
	Tilt        float64 `json:"inclination_deg"`
	TiltHold    int64   `json:"inclination_s"`
	Release     float64 `json:"release_score"`
	ReleaseTilt float64 `json:"release_deg"`
	Recovery    int64   `json:"recovery_s"`
}

type warningProfile struct {
	ID              string       `json:"id"`
	Version         int          `json:"version"`
	Mode            string       `json:"mode"`
	Scoring         string       `json:"scoring_profile"`
	ScoringVersion  int          `json:"scoring_version"`
	Interval        int64        `json:"interval_ms"`
	Stall           int64        `json:"max_stall_ms"`
	Tolerance       int64        `json:"clock_tolerance_ms"`
	MotionAge       int64        `json:"max_motion_age_ms"`
	EnvAge          float64      `json:"max_env_age_intervals"`
	Initialize      int64        `json:"initial_normal_s"`
	ClearFraction   float64      `json:"minimum_clear_fraction"`
	Recent          int64        `json:"progress_window_s"`
	Departure       float64      `json:"minimum_departure_deg"`
	Credible        float64      `json:"credible_deg_min"`
	Severe          float64      `json:"severe_deg_min"`
	SevereTilt      float64      `json:"severe_departure_deg"`
	CriticalRate    float64      `json:"critical_deg_min"`
	RateFraction    float64      `json:"recent_rate_fraction"`
	ReleaseRate     float64      `json:"release_deg_min"`
	Watch           warningLevel `json:"watch"`
	Warning         warningLevel `json:"warning"`
	Critical        warningLevel `json:"critical"`
	ProgressiveHold int64        `json:"progressive_critical_s"`
}

func loadWarning(path string, s saiProfile) (warningProfile, error) {
	var p warningProfile
	data := laboratoryWarning
	if path != "" {
		b, e := os.ReadFile(path)
		if e != nil {
			return p, e
		}
		data = b
	}
	if e := decodeProfile(data, &p); e != nil {
		return p, e
	}
	return p, p.validate(s)
}

func (p warningProfile) validate(s saiProfile) error {
	if p.Mode != "shadow" && p.Mode != "experimental" {
		return errors.New("mode must be shadow or experimental")
	}
	if !nodeID.MatchString(p.ID) || p.Version < 1 || p.Scoring != s.ID || p.ScoringVersion != s.Version {
		return fmt.Errorf("expected a versioned warning profile for %s version %d", s.ID, s.Version)
	}
	if p.Interval < 250 || p.Interval > 2000 || p.Stall <= p.Interval || p.Stall > 5000 || p.Tolerance < 1 || p.Tolerance >= p.Stall ||
		p.MotionAge < 1000 || p.MotionAge > 5000 || !(p.EnvAge >= 1 && p.EnvAge <= 3) {
		return errors.New("invalid evaluator interval, maximum stall, clock tolerance or live age")
	}
	if !(p.ClearFraction > 0 && p.ClearFraction <= 1 && p.RateFraction > 0 && p.RateFraction <= 1) || p.Recent < 3 || p.Recent > s.Rate {
		return errors.New("invalid minimum clear fraction, recent rate fraction or progress window")
	}
	duration := func(v int64) bool { return v > 0 && v <= 86400 }
	if !duration(p.Initialize) || !duration(p.ProgressiveHold) {
		return errors.New("initial_normal_s and progressive_critical_s must be 1 to 86400")
	}
	if p.Recent >= s.Rate || p.Recent > min(p.Warning.Hold, p.Critical.Hold, p.ProgressiveHold) {
		return errors.New("progress_window_s must be shorter than the SAI rate window and fit inside all progression holds")
	}
	var prev warningLevel
	for i, v := range []warningLevel{p.Watch, p.Warning, p.Critical} {
		if !(prev.Score < v.Score && v.Score <= 100 && prev.Release < v.Release && v.Release < v.Score &&
			prev.Tilt < v.Tilt && v.Tilt <= 180 && prev.ReleaseTilt < v.ReleaseTilt && v.ReleaseTilt < v.Tilt) {
			return fmt.Errorf("invalid %s activation or release threshold ordering", levels[i+2])
		}
		if !duration(v.Hold) || !duration(v.TiltHold) || !duration(v.Recovery) || v.Recovery <= max(v.Hold, v.TiltHold) {
			return fmt.Errorf("%s needs positive durations up to one day and longer recovery", levels[i+2])
		}
		prev = v
	}
	if !(0 < p.Departure && p.Departure < p.Watch.Tilt && p.Watch.Tilt < p.SevereTilt && p.SevereTilt < p.Warning.Tilt &&
		0 < p.ReleaseRate && p.ReleaseRate < p.Credible && p.Credible < p.Severe && p.Severe < p.CriticalRate && finiteScore(p.CriticalRate)) ||
		p.Critical.ReleaseTilt >= p.Warning.Tilt || p.Warning.ReleaseTilt >= p.Watch.Tilt || p.Critical.Recovery <= p.ProgressiveHold {
		return errors.New("inconsistent movement activation, rate or release thresholds")
	}
	return nil
}
