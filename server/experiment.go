package main

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type experimentTemplate struct {
	ID          string             `json:"id"`
	Version     int                `json:"version"`
	Title       string             `json:"title"`
	Instruction string             `json:"instruction"`
	Actions     []string           `json:"actions,omitempty"`
	Steps       []experimentTarget `json:"steps,omitempty"`
}

type experimentTarget struct {
	Label  string   `json:"label"`
	Target *float64 `json:"target,omitempty"`
	Unit   string   `json:"unit,omitempty"`
	Offset int      `json:"suggested_s,omitempty"`
}

func templates() []experimentTemplate {
	var fixed, stair, rain, soil []experimentTarget
	for _, deg := range []float64{0, 1, 2, 3, 5, 2, 0} {
		fixed = append(fixed, experimentTarget{"Position the board and confirm the measured angle.", &deg, "deg", 0})
	}
	for i := 0; i <= 6; i++ {
		deg := float64(i) / 2
		stair = append(stair, experimentTarget{"Confirm the actual position. Leave it before moving the board.", &deg, "deg", i * 60})
	}
	for i, label := range []string{"Dry plate", "One droplet", "Three droplets", "Five droplets", "Mostly wet plate", "Drying or reset"} {
		x := experimentTarget{Label: label}
		if i < 4 {
			v := []float64{0, 1, 3, 5}[i]
			x.Target = &v
			x.Unit = "drops"
		}
		rain = append(rain, x)
	}
	for i := 0; i <= 5; i++ {
		ml := float64(i * 10)
		soil = append(soil, experimentTarget{"Record the cumulative water added to the soil.", &ml, "mL", 0})
	}
	return []experimentTemplate{
		{"EXP-01", 1, "Stationary stability", "Check baselines. Keep the board and environmental sensors undisturbed. Mark any interruptions.", []string{"Unexpected disturbance"}, []experimentTarget{{Label: "Keep the platform stationary."}}},
		{"EXP-02", 1, "Static inclination", "Use an independent reference. Finish each position before moving the board.", nil, fixed},
		{"EXP-03", 1, "Transient disturbance rejection", "Mark each disturbance as it happens. Use start and end for sustained vibration.", []string{"Gentle table tap", "Firm table tap", "Brief vibration", "Accidental handling", "Return to stable conditions"}, nil},
		{"EXP-04", 1, "Progressive inclination", "Aim for one step per minute. Confirm actual positions and hold the final one for two minutes.", nil, stair},
		{"EXP-05A", 2, "Rain plate response", "Confirm each action on the plate. Count droplets where practical. Counts do not measure rainfall intensity.", nil, rain},
		{"EXP-05B", 2, "Soil moisture response", "Keep the insertion depth steady. Record cumulative water added.", nil, soil},
		{"EXP-06", 1, "Combined response", "Record each physical change independently. Continue even if the warning behaves unexpectedly.", []string{"Stable starting conditions", "Transient impact", "Wet rain plate", "Increase soil moisture", "Raise to about 1.5°", "Raise to about 3.5°", "Raise to about 5.5°", "Hold displaced position", "Return to baseline", "Observe recovery"}, nil},
		{"EXP-07", 1, "Fault tolerance", "Perform changes manually. These buttons only record markers. After downtime add a retrospective note.", []string{"Stop mobile publisher", "Disconnect STM32 telemetry", "Disconnect environmental sensor", "Disable gateway connectivity", "Restore gateway connectivity", "Stop collector", "Restart collector", "Enter maintenance", "Exit maintenance", "Restore normal operation"}, nil},
		{"CUSTOM", 1, "Free-form experiment", "Record actions, independent measurements and notes.", nil, nil},
	}
}

type experimentParameters struct {
	LengthSource    string   `json:"length_source,omitempty"`
	MassSource      string   `json:"soil_mass_source,omitempty"`
	DepthSource     string   `json:"depth_source,omitempty"`
	InitialMoisture string   `json:"initial_moisture,omitempty"`
	Length          *float64 `json:"length_mm,omitempty"`
	Uncertainty     *float64 `json:"height_uncertainty_mm,omitempty"`
	Settle          *int     `json:"settle_s,omitempty"`
	Observe         *int     `json:"observe_s,omitempty"`
	Mass            *float64 `json:"soil_mass_g,omitempty"`
	Depth           *float64 `json:"depth_mm,omitempty"`
	Soil            string   `json:"soil,omitempty"`
}

type experimentStart struct {
	Site       string               `json:"site"`
	Template   string               `json:"template"`
	Name       string               `json:"name"`
	Nodes      []string             `json:"nodes"`
	Notes      string               `json:"notes,omitempty"`
	Parameters experimentParameters `json:"parameters"`
}

type experimentAction struct {
	Provenance    string   `json:"provenance,omitempty"`
	AppliedTarget bool     `json:"applied_target,omitempty"`
	Type          string   `json:"type"`
	Step          int      `json:"step,omitempty"`
	Label         string   `json:"label,omitempty"`
	Node          string   `json:"node,omitempty"`
	Value         *float64 `json:"value,omitempty"`
	Unit          string   `json:"unit,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

type experimentStep struct {
	Provenance    string   `json:"provenance,omitempty"`
	AppliedTarget bool     `json:"applied_target,omitempty"`
	Started       int64    `json:"started_at,omitempty"`
	Confirmed     int64    `json:"confirmed_at,omitempty"`
	Value         *float64 `json:"value,omitempty"`
	Unit          string   `json:"unit,omitempty"`
	Angle         *float64 `json:"angle_deg,omitempty"`
	ObserveFrom   int64    `json:"observe_from,omitempty"`
	ObserveUntil  int64    `json:"observe_until,omitempty"`
	End           int64    `json:"ended_at,omitempty"`
	Status        string   `json:"status,omitempty"`
}

type experimentData struct {
	Plan        experimentTemplate   `json:"plan"`
	Parameters  experimentParameters `json:"parameters"`
	Nodes       []string             `json:"nodes"`
	Notes       string               `json:"notes,omitempty"`
	Context     experimentContext    `json:"context"`
	Current     int                  `json:"current"`
	Steps       []experimentStep     `json:"steps,omitempty"`
	Disturbance *experimentAction    `json:"disturbance,omitempty"`
	Last        int64                `json:"last_at"`
	EndPolicy   string               `json:"end_policy,omitempty"`
}

type experimentSummary struct {
	ID       int64  `json:"id"`
	Site     string `json:"site"`
	Name     string `json:"name"`
	Template string `json:"template"`
	Status   string `json:"status"`
	Started  int64  `json:"started_at"`
	Ended    *int64 `json:"ended_at"`
	Revision int    `json:"revision"`
}
type experiment struct {
	experimentSummary
	experimentData
}

var badExperiment = errors.New("invalid experiment parameters or reference")
var wrongStep = errors.New("experiment changed or action out of order")

func experimentText(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) < 0
}
func (a *app) newExperiment(in experimentStart, t int64) (experiment, error) {
	var x experiment
	for _, p := range templates() {
		if p.ID == in.Template {
			x.Plan = p
			break
		}
	}
	if x.Plan.ID == "" || !nodeID.MatchString(in.Site) || !experimentText(in.Name, 100) || !experimentText(in.Notes, 1000) {
		return x, badExperiment
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if in.Template == "CUSTOM" {
			return x, badExperiment
		}
		name = x.Plan.Title
	}
	x.experimentSummary = experimentSummary{Site: in.Site, Name: name, Template: in.Template, Status: "running", Started: t}
	x.Notes = in.Notes
	var members []string
	for _, v := range a.inventory.Sites {
		if v.ID == x.Site {
			x.Context.SiteName = v.Name
			x.Context.Zone = v.Timezone
			for _, n := range v.Nodes {
				members = append(members, n.ID)
			}
		}
	}
	if len(members) == 0 {
		return x, badExperiment
	}
	if in.Nodes == nil {
		in.Nodes = members
	}
	if len(in.Nodes) == 0 || len(in.Nodes) > 64 {
		return x, badExperiment
	}
	for _, id := range in.Nodes {
		if !slices.Contains(members, id) || slices.Contains(x.Nodes, id) {
			return x, badExperiment
		}
		x.Nodes = append(x.Nodes, id)
	}
	p := in.Parameters
	if x.Template == "EXP-02" || x.Template == "EXP-04" {
		if !validSource(p.LengthSource, p.Length) {
			return x, badExperiment
		}
		if p.Length == nil && p.LengthSource == "" {
			p.LengthSource = "suggested"
			v := 300.
			p.Length = &v
		}
		if p.Length != nil && !(*p.Length > 0 && *p.Length <= 100000) || p.Uncertainty != nil && (p.Length == nil || !(*p.Uncertainty > 0 && *p.Uncertainty <= *p.Length)) {
			return x, badExperiment
		}
	} else if p.Length != nil || p.Uncertainty != nil || p.LengthSource != "" {
		return x, badExperiment
	}
	environment := x.Template == "EXP-05A" || x.Template == "EXP-05B"
	if x.Template == "EXP-02" || environment {
		if p.Settle == nil {
			v := map[string]int{"EXP-02": 10, "EXP-05A": 15, "EXP-05B": 60}[x.Template]
			p.Settle = &v
		}
		if *p.Settle < 0 || *p.Settle > 3600 {
			return x, badExperiment
		}
	} else if p.Settle != nil {
		return x, badExperiment
	}
	if x.Template == "EXP-01" || x.Template == "EXP-02" || environment {
		if p.Observe == nil {
			v := map[string]int{"EXP-01": 1800, "EXP-02": 50, "EXP-05A": 60, "EXP-05B": 120}[x.Template]
			p.Observe = &v
		}
		if *p.Observe < 1 || *p.Observe > 7*86400 {
			return x, badExperiment
		}
	} else if p.Observe != nil {
		return x, badExperiment
	}
	if (p.Mass != nil || p.Depth != nil || p.Soil != "" || p.MassSource != "" || p.DepthSource != "" || p.InitialMoisture != "") && x.Template != "EXP-05B" || !experimentText(p.Soil, 240) ||
		!experimentText(p.InitialMoisture, 100) || !validSource(p.MassSource, p.Mass) || !validSource(p.DepthSource, p.Depth) ||
		p.Mass != nil && !(*p.Mass > 0 && *p.Mass <= 1e7) || p.Depth != nil && !(*p.Depth >= 0 && *p.Depth <= 100000) {
		return x, badExperiment
	}
	x.Parameters = p
	if len(x.Plan.Steps) > 0 {
		x.Current = 1
		x.Steps = make([]experimentStep, len(x.Plan.Steps))
		x.Steps[0].Started = t
		if x.Template == "EXP-01" {
			x.Steps[0].ObserveFrom = t
			x.Steps[0].ObserveUntil = t + 1000*int64(*p.Observe)
		}
	}
	return x, nil
}

// Each step includes adjustment time. Only [observe_from, observe_until)
// is a plateau. An open-ended plateau closes when the operator leaves it.
func (s *experimentStep) close(t int64, status string) {
	s.End, s.Status = t, status
	if s.ObserveFrom != 0 {
		s.ObserveFrom = min(s.ObserveFrom, t)
		if s.ObserveUntil == 0 || s.ObserveUntil > t {
			s.ObserveUntil = t
		}
	}
}

func (x *experiment) confirm(s *experimentStep, e experimentAction, t int64) error {
	if s.Confirmed != 0 || x.Template == "EXP-01" {
		return wrongStep
	}
	if e.Value == nil && x.Template != "EXP-05A" && e.Provenance == "" {
		return badExperiment
	}
	settle, observe := 0, 0
	switch x.Template {
	case "EXP-02", "EXP-04":
		if e.Value != nil {
			angle := *e.Value
			if e.Unit == "mm" {
				if x.Parameters.Length == nil || angle < 0 || angle > *x.Parameters.Length {
					return badExperiment
				}
				angle = math.Asin(angle / *x.Parameters.Length) / rad
			} else if e.Unit != "deg" || angle < 0 || angle > 90 {
				return badExperiment
			}
			s.Angle = &angle
		}
		if x.Template == "EXP-02" {
			settle, observe = *x.Parameters.Settle, *x.Parameters.Observe
		} else if x.Current == len(x.Steps) {
			observe = 120
		}
	case "EXP-05A":
		if e.Value != nil && (e.Unit != "drops" || *e.Value < 0 || *e.Value > 100000 || math.Trunc(*e.Value) != *e.Value) {
			return badExperiment
		}
	case "EXP-05B":
		if e.Value == nil {
			break
		}
		if e.Unit != "mL" || *e.Value < 0 || *e.Value > 1e6 {
			return badExperiment
		}
		for _, prior := range x.Steps {
			if prior.Value != nil && *prior.Value > *e.Value {
				return badExperiment
			}
		}
	default:
		return wrongStep
	}
	// Existing v1 environmental runs have no saved timer.
	if (x.Template == "EXP-05A" || x.Template == "EXP-05B") && x.Parameters.Observe != nil && x.Parameters.Settle != nil {
		settle, observe = *x.Parameters.Settle, *x.Parameters.Observe
	}
	s.Provenance = e.Provenance
	s.Confirmed, s.Value, s.Unit, s.AppliedTarget = t, e.Value, e.Unit, e.AppliedTarget
	s.ObserveFrom = t + int64(settle)*1000
	if observe > 0 {
		s.ObserveUntil = s.ObserveFrom + int64(observe)*1000
	}
	return nil
}

func (x *experiment) apply(e *experimentAction, t int64) error {
	if x.Status != "running" || t < x.Last {
		return wrongStep
	}
	if !validSource(e.Provenance, e.Value) || e.Provenance != "" && (e.AppliedTarget || e.Type != "confirm" && e.Type != "marker") ||
		!experimentText(e.Label, 100) || !experimentText(e.Notes, 1000) || !experimentText(e.Unit, 24) ||
		e.Node != "" && !slices.Contains(x.Nodes, e.Node) || (e.Value == nil) != (e.Unit == "") ||
		e.Value != nil && (!finiteScore(*e.Value) || math.Abs(*e.Value) > 1e9 || strings.TrimSpace(e.Unit) == "") {
		return badExperiment
	}
	if e.Type != "marker" && e.Type != "confirm" && e.Value != nil || e.Type != "marker" && e.Label != "" ||
		e.Node != "" && !slices.Contains([]string{"marker", "note", "retrospective", "disturbance_start"}, e.Type) {
		return badExperiment
	}
	var s *experimentStep
	if x.Current > 0 {
		s = &x.Steps[x.Current-1]
	}
	if e.AppliedTarget {
		if e.Type != "confirm" || x.Template != "EXP-05A" || s == nil || e.Value == nil {
			return badExperiment
		}
		p := x.Plan.Steps[x.Current-1]
		if p.Target == nil || *p.Target != *e.Value || p.Unit != e.Unit {
			return badExperiment
		}
	}
	switch e.Type {
	case "extend":
		if s == nil || e.Step != x.Current || x.Template != "EXP-05A" && x.Template != "EXP-05B" || s.ObserveUntil <= t || s.ObserveUntil-s.ObserveFrom+60000 > 7*day {
			return wrongStep
		}
		s.ObserveUntil += 60000
		return nil
	case "confirm", "advance", "skip":
		if s == nil || e.Step != x.Current {
			return wrongStep
		}
		if e.Type == "confirm" {
			return x.confirm(s, *e, t)
		}
		status := "completed"
		if e.Type == "skip" {
			if s.Confirmed != 0 || s.ObserveFrom != 0 {
				return wrongStep
			}
			status = "skipped"
		} else if s.ObserveFrom == 0 {
			return wrongStep
		}
		s.close(t, status)
		if x.Current < len(x.Steps) {
			x.Current++
			x.Steps[x.Current-1].Started = t
		} else {
			x.Current = 0
		}
		return nil
	case "marker":
		if strings.TrimSpace(e.Label) == "" {
			return badExperiment
		}
	case "note", "retrospective":
		if strings.TrimSpace(e.Notes) == "" {
			return badExperiment
		}
	case "disturbance_start":
		if x.Disturbance != nil {
			return wrongStep
		}
		x.Disturbance = e
	case "disturbance_end":
		if x.Disturbance == nil {
			return wrongStep
		}
		e.Node = x.Disturbance.Node
		x.Disturbance = nil
	case "finish", "abort":
		if e.Type == "finish" && x.Disturbance != nil {
			return wrongStep
		}
		x.Status = "completed"
		if e.Type == "abort" {
			x.Status = "aborted"
		}
		x.Ended = &t
		if s != nil {
			state := "unfinished"
			if s.ObserveFrom != 0 && e.Type == "finish" {
				state = "completed"
			}
			s.close(t, state)
		}
	default:
		return badExperiment
	}
	if e.Step != 0 && e.Step != x.Current {
		return wrongStep
	}
	e.Step = x.Current
	return nil
}
