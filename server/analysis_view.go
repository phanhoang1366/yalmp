package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// These are display strings only. Both readers render the same tables.
// Numeric results, action inputs and the frozen plan remain separate.
type reportView struct {
	WarningSummary string        `json:"warning_summary"`
	Objective      string        `json:"objective"`
	Zone           string        `json:"timezone"`
	Conditions     []string      `json:"conditions,omitempty"`
	Actions        []string      `json:"actions"`
	Notes          []string      `json:"notes,omitempty"`
	Primary        []reportTable `json:"primary"`
	Response       []reportTable `json:"response,omitempty"`
	Detail         []reportTable `json:"detail,omitempty"`
}
type reportTable struct {
	Title   string     `json:"title"`
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

func addTable(list *[]reportTable, title string, headers []string, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	for i := len(headers) - 1; i > 0; i-- {
		empty := true
		for _, r := range rows {
			if r[i] != "" && r[i] != "—" {
				empty = false
				break
			}
		}
		if empty {
			headers = append(headers[:i], headers[i+1:]...)
			for j, r := range rows {
				rows[j] = append(r[:i], r[i+1:]...)
			}
		}
	}
	if len(headers) < 2 {
		return
	}
	for _, row := range rows {
		for i, v := range row {
			if v == "" {
				row[i] = "—"
			}
		}
	}
	*list = append(*list, reportTable{title, headers, rows})
}

var experimentGoals = map[string]string{
	"EXP-01":  "Characterize stationary measurement variation, motion events and warning activity.",
	"EXP-02":  "Summarize relative inclination at each position and compare it with available references.",
	"EXP-03":  "Compare recorded disturbances with impact detections, vibration starts and warning escalations.",
	"EXP-04":  "Compare the confirmed inclination staircase and measured progression over time.",
	"EXP-05A": "Evaluate the response and wetness classification of the rain plate under controlled surface wetting and drying conditions.",
	"EXP-05B": "Compare soil sensor response and filtering as cumulative water additions change.",
	"EXP-06":  "Examine recorded environmental and movement evidence alongside site assessments and warning decisions.",
	"EXP-07":  "Examine measurement continuity, assessment availability and warning retention during interruptions and recovery.",
	"CUSTOM":  "Review the operator’s recorded observations and accompanying measurements.",
}

func quantityText(v *float64, unit string) string {
	if v == nil {
		return ""
	}
	if unit == "deg" {
		return decimal(v) + "°"
	}
	if unit == "drops" && *v == 1 {
		unit = "drop"
	}
	return decimal(v) + " " + unit
}
func (x experiment) condition(step int) string {
	if step < 1 || step > len(x.Steps) {
		return ""
	}
	p, s := x.Plan.Steps[step-1], x.Steps[step-1]
	switch x.Template {
	case "EXP-05A":
		if p.Target != nil && *p.Target > 0 && s.Value == nil && s.Provenance != "" {
			return fmt.Sprintf("Step %d · droplet count %s", step, strings.ToLower(attributed(nil, "", s.Provenance)))
		}
		if p.Target != nil && s.Value != nil && *p.Target != *s.Value {
			return fmt.Sprintf("Step %d · %s", step, quantityText(s.Value, s.Unit))
		}
		return p.Label
	case "EXP-01":
		return "Stationary hold"
	case "EXP-05B":
		return fmt.Sprintf("Water addition %d", step)
	default:
		return fmt.Sprintf("Position %d", step)
	}
}
func (x experiment) referenceBasis(step int) string {
	if step < 1 || step > len(x.Steps) {
		return ""
	}
	s := x.Steps[step-1]
	switch {
	case s.Confirmed == 0:
		return ""
	case s.AppliedTarget:
		return "suggested quantity applied"
	case s.Provenance != "":
		return x.source(s)
	case s.Value == nil:
		return "action only"
	default:
		return "entered value"
	}
}
func (x experiment) actionText(e recordedAction, extension int64) string {
	label := x.condition(e.Step)
	value := quantityText(e.Value, e.Unit)
	var msg string
	switch e.Type {
	case "start":
		msg = "Experiment started"
	case "confirm":
		msg = "Confirmed step · " + label
		if e.Value == nil {
			msg += " (action only)"
			if e.Provenance != "" {
				msg += " · " + attributed(nil, "", e.Provenance)
			}
		} else if e.AppliedTarget {
			msg += " · applied " + value + " as suggested"
		} else {
			msg += " · entered " + attributed(e.Value, e.Unit, e.Provenance)
		}
	case "advance":
		msg = "Finished observation · " + label
	case "extend":
		msg = "Extended observation by 60 s · " + label
	case "skip":
		msg = "Skipped · " + label
	case "disturbance_start":
		msg = "Sustained disturbance started"
	case "disturbance_end":
		msg = "Sustained disturbance ended"
	case "finish":
		msg = "Experiment completed"
	case "abort":
		msg = "Experiment aborted"
	case "clarification":
		msg = "Retrospective clarification"
	case "retrospective":
		msg = "Retrospective note"
	case "note":
		msg = "Note"
	case "marker":
		msg = fmt.Sprintf("#%d · %s", e.Revision, e.Label)
		if value != "" || e.Provenance != "" {
			msg += " · " + attributed(e.Value, e.Unit, e.Provenance)
		}
	}
	if e.Step > 0 && (e.Type == "advance" || e.Type == "finish" || e.Type == "abort") {
		s := x.Steps[e.Step-1]
		if e.Type != "advance" {
			msg += " · " + label
		}
		if s.ObserveFrom != 0 && x.Parameters.Observe != nil && s.ObserveUntil-s.ObserveFrom < int64(*x.Parameters.Observe)*1000+extension {
			msg += " · ended early"
		}
	}
	if e.Node != "" {
		msg += " · " + e.Node
	}
	if e.Notes != "" {
		msg += " · " + e.Notes
	}
	return msg
}
func fixedText(v *float64, d int) string {
	if v == nil {
		return ""
	}
	val := strconv.FormatFloat(*v, 'f', d, 64)
	if strings.HasPrefix(val, "-") && strings.Trim(val, "-0.") == "" {
		return val[1:]
	}
	return val
}
func secondsText(ms int64) string { return fmt.Sprintf("%.3f", float64(ms)/1000) }
func elapsedText(ms *int64) string {
	if ms == nil {
		return ""
	}
	return secondsText(*ms)
}
func metricText(m indicator) string {
	if m.Name == "Half-response delay" {
		if m.Value == nil {
			return "Indeterminate"
		}
		if *m.Value == 0 {
			return "Same sampling interval"
		}
	}
	if m.Name == "Last plate state" {
		return m.Note
	}
	if m.Value == nil {
		return "—"
	}
	unit := m.Unit
	digits := 3
	switch unit {
	case "events", "samples", "trials":
		digits = 0
		if *m.Value == 1 {
			unit = strings.TrimSuffix(unit, "s")
		}
	case "%":
		digits = 1
	}
	return strings.TrimSpace(fixedText(m.Value, digits) + " " + unit)
}
func displayClock(zone string, x experiment) (*time.Location, func(int64) string) {
	z, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		z = time.UTC
	}
	from, to := time.UnixMilli(x.Started).In(z), time.UnixMilli(*x.Ended).In(z)
	layout := "15:04:05.000"
	if from.Year() != to.Year() || from.YearDay() != to.YearDay() {
		layout = "2006-01-02 " + layout
	}
	_, a := from.Zone()
	_, b := to.Zone()
	if a != b {
		layout += " -07:00"
	}
	return z, func(t int64) string { return time.UnixMilli(t).In(z).Format(layout) }
}
func (a *analysis) present(zone string) {
	x := a.Run
	z, stamp := displayClock(zone, x)
	v := reportView{WarningSummary: a.Warnings.summary(), Objective: experimentGoals[x.Template], Zone: z.String()}
	extensions := map[int]int64{}
	for _, e := range a.Actions {
		if e.Type == "extend" {
			extensions[e.Step] += 60000
		}
		v.Actions = append(v.Actions, x.actionText(e, extensions[e.Step]))
		if e.Type == "clarification" {
			when := time.UnixMilli(e.At).In(z).Format("2006-01-02 15:04:05.000 -07:00")
			v.Notes = append(v.Notes, "Retrospective note · "+when+" · "+e.Notes)
		}
	}
	for i := range x.Steps {
		v.Conditions = append(v.Conditions, x.condition(i+1))
	}
	if x.Template == "EXP-05A" || x.Template == "EXP-05B" {
		settle := 0
		if x.Parameters.Settle != nil {
			settle = *x.Parameters.Settle
		}
		note := "No settling interval was recorded."
		if settle > 0 {
			note = fmt.Sprintf("The first %d s after confirmation are excluded from measurement statistics.", settle)
		}
		v.Notes = append(v.Notes, note+" Variation can include ongoing physical changes.")
	}
	if x.Template == "EXP-05A" {
		for _, s := range x.Steps {
			if s.Confirmed != 0 && s.Value == nil {
				v.Notes = append(v.Notes, "Step names describe the procedure. Action-only confirmations supply no droplet count.")
				break
			}
		}
	}
	if x.Template == "EXP-01" {
		v.Notes = append(v.Notes, "Stationary spread describes precision. No independent accuracy reference was supplied.")
	}
	if x.Template == "EXP-04" {
		v.Notes = append(v.Notes, "Rates describe a staircase of confirmed positions. Movement between positions was unmeasured.")
	}
	if x.Template == "EXP-02" || x.Template == "EXP-04" {
		v.Notes = append(v.Notes, "Pivot distance · "+attributed(x.Parameters.Length, "mm", x.Parameters.LengthSource)+". Estimated and unspecified references give indicative deviations only.")
		if x.Parameters.Settle != nil {
			v.Notes = append(v.Notes, fmt.Sprintf("Adjustment and %d s of planned settling are excluded.", *x.Parameters.Settle))
		}
	}
	if x.Template == "EXP-05B" {
		p := x.Parameters
		v.Notes = append(v.Notes, "Initial soil mass · "+attributed(p.Mass, "g", p.MassSource)+" · Insertion depth · "+attributed(p.Depth, "mm", p.DepthSource))
		if p.InitialMoisture != "" {
			v.Notes = append(v.Notes, "Initial moisture · "+p.InitialMoisture)
		}
		v.Notes = append(v.Notes, "Observed variation includes physical change, lag, settling and disturbance. Half-response delay compares filtered and raw crossings, without measuring infiltration time or physical sensor latency.")
		if x.Parameters.Soil != "" {
			v.Notes = append(v.Notes, x.Parameters.Soil)
		}
		for _, n := range x.Context.Participants {
			if n.Soil.SoilUsable() && !n.unsupported("soil_moisture") {
				text := fmt.Sprintf("%s · soil calibration v%d", n.ID, n.Soil.Version)
				if n.Soil.Provisional != nil && *n.Soil.Provisional {
					text += " (provisional)"
				}
				v.Notes = append(v.Notes, text)
			}
		}
	}
	var ranges, continuity, primary, secondary, extra, coverage, site, metrics, comparison [][]string
	for _, r := range a.Results {
		if r.Basis == "recorded" {
			site = append(site, []string{r.Field + " (" + r.Unit + ")", strconv.Itoa(r.Count), fixedText(r.Mean, 2), fixedText(r.Max, 2)})
		} else if r.Basis == "run" || r.Basis == "repeat means" {
			field := r.Field
			if r.Basis == "repeat means" {
				field += " · repeated " + attributed(r.Reference, r.ReferenceUnit, r.Provenance)
			}
			extra = append(extra, []string{r.Node, field + " (" + r.Unit + ")", strconv.Itoa(r.Count), fixedText(r.Mean, 3), fixedText(r.SD, 3), fixedText(r.Range, 3), fixedText(r.Max, 3)})
		} else if r.Basis == "equal steps" || r.Basis == "samples" {
			comparison = append(comparison, []string{r.Node, r.Basis + " · " + r.Provenance, strconv.Itoa(r.Count), fixedText(r.Bias, 3), fixedText(r.MAE, 3), fixedText(r.RMSE, 3), fixedText(r.Worst, 3)})
		}
	}
	for _, m := range a.Indicators {
		if m.Name == "Last plate state" || m.Name == "First wet reading" || m.Name == "First dry reading" {
			continue
		}
		if x.Template == "EXP-03" && m.Unit == "trials" {
			continue
		}
		if (x.Template == "EXP-05A" || x.Template == "EXP-05B") && m.Step == 0 {
			continue
		}
		if x.Template == "EXP-01" && (m.Name == "Valid motion" || m.Name == "Impact count" || strings.HasPrefix(m.Name, "Vibration")) {
			continue
		}
		who := m.Node
		if who == "" {
			who = "Site"
		}
		if m.Step != 0 {
			who += " · " + x.condition(m.Step)
		}
		title := m.Name
		if title == "SD reduction" {
			title = "Observed SD reduction"
		}
		metrics = append(metrics, []string{who, title, metricText(m), m.Note})
	}
	for i, step := range x.Steps {
		if step.ObserveFrom == 0 {
			continue
		}
		for _, n := range x.Context.Participants {
			idx := i + 1
			field, period := "Inclination", n.MotionMS
			if x.Template == "EXP-05A" {
				field, period = "Rain", n.EnvMS
			}
			if x.Template == "EXP-05B" {
				field, period = "Soil raw", n.EnvMS
			}
			get := func(key string) measurementResult {
				for _, row := range a.Results {
					if row.Node == n.ID && row.Field == key && (row.Step == idx || x.Template == "EXP-01" && row.Basis == "run") {
						return row
					}
				}
				return measurementResult{}
			}
			r := get(field)
			if r.Field == "" {
				continue
			}
			title := x.condition(idx)
			name := title
			if len(x.Nodes) > 1 {
				name = n.ID + " · " + title
			}
			duration := step.ObserveUntil - step.ObserveFrom
			excluded := 0
			for _, num := range r.Excluded {
				excluded += num
			}
			expected := ""
			if period > 0 {
				expected = strconv.FormatInt((duration+period-1)/period, 10)
			}
			count := strconv.Itoa(r.Count)
			if r.Count == 0 {
				count = "0 · insufficient data"
			}
			coverage = append(coverage, []string{name, secondsText(duration), count, expected, strconv.Itoa(excluded), fixedText(r.Coverage, 1), r.Reason})
			switch x.Template {
			case "EXP-01":
				primary = append(primary, []string{n.ID, count, fixedText(r.Mean, 3), fixedText(r.SD, 3), fixedText(r.Range, 3), fixedText(r.Coverage, 1)})
				secondary = append(secondary, []string{n.ID, fixedText(get("RMS").Mean, 4), fixedText(get("Peak").Max, 4), a.metricValue(n.ID, 0, "Valid motion"), a.metricValue(n.ID, 0, "Impact count"), a.metricValue(n.ID, 0, "Vibration starts"), a.metricValue(n.ID, 0, "Vibration active")})
			case "EXP-02", "EXP-04":
				primary = append(primary, []string{strconv.Itoa(idx), attributed(step.Angle, "deg", r.Provenance), n.ID, count, fixedText(r.Mean, 3), fixedText(r.SD, 3), fixedText(r.Coverage, 1)})
				if x.Template == "EXP-02" {
					secondary = append(secondary, []string{strconv.Itoa(idx), n.ID, fixedText(r.Bias, 3), fixedText(r.MAE, 3), fixedText(r.RMSE, 3), fixedText(r.Worst, 3)})
				} else {
					secondary = append(secondary, []string{stamp(step.Confirmed), n.ID, fixedText(r.Max, 3), fixedText(r.Worst, 3)})
				}
			case "EXP-05A":
				final := "Unavailable"
				for _, p := range a.Plate {
					if p.Step == idx && p.Node == n.ID {
						final = p.Final
						break
					}
				}
				primary = append(primary, []string{name, count, fixedText(r.Mean, 1), fixedText(r.Median, 1), fixedText(r.SD, 1), final})
			case "EXP-05B":
				f := get("Soil filtered")
				o := r.Observation
				water := attributed(step.Value, step.Unit, r.Provenance)
				primary = append(primary, []string{n.ID, water, fixedText(f.Mean, 1), fixedText(get("Relative soil").Mean, 1), o.label()})
				continuity = append(continuity, []string{name, count, fixedText(r.Mean, 1), strconv.Itoa(f.Count), secondsText(o.Longest), strconv.Itoa(o.Gaps), strconv.Itoa(o.Segments), fmt.Sprintf("%d / %d", o.Warmups, o.WarmSamples)})
				if c := o.Range; c != nil {
					version := fmt.Sprintf("v%d · dry %d / wet %d", c.Revision, c.Dry, c.Wet)
					if c.Provisional {
						version += " · provisional"
					}
					ranges = append(ranges, []string{name, version, strconv.Itoa(c.Eligible), strconv.Itoa(c.BeyondDry), strconv.Itoa(c.AtDry), strconv.Itoa(c.Within), strconv.Itoa(c.AtWet), strconv.Itoa(c.BeyondWet), fixedText(c.Clamped, 1)})
				}
				secondary = append(secondary, []string{name, strconv.Itoa(get("Paired raw").Count), fixedText(get("Paired raw").SD, 2), fixedText(get("Paired filtered").SD, 2), a.metricValue(n.ID, idx, "SD reduction"), a.metricValue(n.ID, idx, "Half-response delay")})
			}
		}
	}
	switch x.Template {
	case "EXP-01":
		addTable(&v.Primary, "Stationary inclination", []string{"Node", "Samples", "Mean °", "SD °", "Range °", "Coverage %"}, primary)
		addTable(&v.Primary, "Motion activity", []string{"Node", "Mean RMS (g)", "Max peak (g)", "Valid", "Impacts", "Starts", "Active"}, secondary)
		v.Notes = append(v.Notes, fmt.Sprintf("Recorded warning transitions during the run · %d", a.Warnings.Transitions))
	case "EXP-02", "EXP-04":
		addTable(&v.Primary, "Inclination by position", []string{"Step", "Reference", "Node", "Samples", "Mean °", "SD °", "Coverage %"}, primary)
		if x.Template == "EXP-02" {
			addTable(&v.Primary, "Inclination error", []string{"Step", "Node", "Bias °", "MAE °", "RMSE °", "Max absolute °"}, secondary)
			addTable(&v.Response, "Aggregate error", []string{"Node", "Weighting", "Count", "Bias °", "MAE °", "RMSE °", "Max absolute °"}, comparison)
		} else {
			var rates [][]string
			for _, node := range x.Nodes {
				if measured := a.metricValue(node, 0, "Measured slope"); measured != "" {
					rates = append(rates, []string{node, measured})
				}
			}
			addTable(&v.Primary, "Progression", []string{"Node", "Measured rate"}, rates)
			addTable(&v.Response, "Plateau peaks", []string{"Confirmation", "Node", "Maximum °", "Max deviation °"}, secondary)
		}
	case "EXP-05A":
		addTable(&v.Primary, "Rain plate response", []string{"Condition", "Samples", "Mean ADC", "Median ADC", "SD", "Final state"}, primary)
		v.plateTables(a)
	case "EXP-05B":
		addTable(&v.Primary, "Soil response", []string{"Node", "Water added", "Filtered mean ADC", "Relative %", "Observation"}, primary)
		addTable(&v.Detail, "Soil continuity", []string{"Condition", "Raw n", "Mean ADC", "Filtered n", "Longest gap (s)", "Gaps", "Segments", "Warm-ups / samples"}, continuity)
		addTable(&v.Detail, "Filtered calibration range", []string{"Condition", "Profile", "Eligible", "Beyond dry", "At dry", "Within", "At wet", "Beyond wet", "Clamped %"}, ranges)
		addTable(&v.Response, "Paired variation", []string{"Condition", "Pairs", "Raw SD", "Filtered SD", "Observed SD reduction", "Half-response delay"}, secondary)
	case "EXP-03", "EXP-06", "EXP-07":
		v.trialTables(a, stamp)
	case "CUSTOM":
		var entries [][]string
		for _, e := range a.Actions {
			if e.Type == "marker" {
				entries = append(entries, []string{stamp(e.At), e.Node, e.Label, attributed(e.Value, e.Unit, e.Provenance), e.Notes})
			}
		}
		addTable(&v.Primary, "Recorded measurements and actions", []string{"Time", "Node", "Marker", "Value", "Notes"}, entries)
	}
	addTable(&v.Detail, "Observation intervals", []string{"Condition", "Duration (s)", "Included", "Expected ≈", "Excluded", "Coverage %", "Availability"}, coverage)
	list := &v.Detail
	if x.Template == "CUSTOM" || x.Template == "EXP-01" && len(v.Primary) == 0 {
		list = &v.Primary
	}
	addTable(list, "Measurement statistics", []string{"Node", "Measurement", "Samples", "Mean", "SD", "Range", "Maximum"}, extra)
	addTable(&v.Detail, "Additional measurements", []string{"Source", "Measure", "Result", "Context"}, metrics)
	addTable(&v.Detail, "Site assessment", []string{"Recorded measurement", "Samples", "Mean", "Maximum"}, site)
	a.View = v
}
func (a *analysis) metricValue(node string, step int, name string) string {
	for _, m := range a.Indicators {
		if m.Name == name && m.Node == node && m.Step == step {
			return metricText(m)
		}
	}
	return ""
}

func (v *reportView) plateTables(a *analysis) {
	var states, times, changes [][]string
	for _, p := range a.Plate {
		name := a.Run.condition(p.Step)
		if len(a.Run.Nodes) > 1 {
			name = p.Node + " · " + name
		}
		before := p.Before
		if before != "Unknown" && before == p.Initial {
			before = "Already " + strings.ToLower(before)
		}
		states = append(states, []string{name, before, p.Initial, p.Final})
		span := ""
		if p.Wet != nil && p.Dry != nil && *p.Wet < *p.Dry {
			span = secondsText(*p.Dry - *p.Wet)
		}
		times = append(times, []string{name, elapsedText(p.Wet), elapsedText(p.Dry), span})
		for _, c := range p.Changes {
			changes = append(changes, []string{name, c.From + " → " + c.To, secondsText(c.SinceAction)})
		}
	}
	addTable(&v.Response, "Plate classifications", []string{"Condition", "Before action", "First reading", "At interval end"}, states)
	addTable(&v.Response, "First observations after confirmation", []string{"Condition", "Wet (s)", "Dry (s)", "Wet to dry spacing (s)"}, times)
	addTable(&v.Response, "Observed classification changes", []string{"Condition", "Change", "Since action (s)"}, changes)
	v.Notes = append(v.Notes, "State times include settling. A first observation may continue an earlier state. The time between readings does not measure physical drying duration.")
}

func excludedText(excluded map[string]int) string {
	var parts []string
	for _, reason := range []string{"repeated", "suspect clock", "invalid", "no fresh fields", "before interruption"} {
		if n := excluded[reason]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, reason))
		}
	}
	return strings.Join(parts, " · ")
}

func (v *reportView) trialTables(a *analysis, stamp func(int64) string) {
	var rows, timing, counts, changes [][]string
	kind := a.Run.Template
	fmtAt := func(t *int64) string {
		if t == nil {
			return ""
		}
		return stamp(*t)
	}
	count := func(v *int64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatInt(*v, 10)
	}
	for _, t := range a.Trials {
		title := fmt.Sprintf("#%d · %s", t.Revision, t.Label)
		if kind == "EXP-06" {
			rows = append(rows, []string{stamp(t.At), title, fixedText(t.MaxSAI, 2), fixedText(t.Partial, 2), t.Before + " → " + t.During, elapsedText(t.TransitionMS)})
		}
		if kind == "EXP-07" {
			rows = append(rows, []string{title, t.Target, stamp(t.At), fmtAt(t.Restored), elapsedText(t.DegradedMS), elapsedText(t.AssessmentMS)})
			state := t.Before + " → " + t.During
			if t.After != "" {
				state += " → " + t.After
			}
			changes = append(changes, []string{title, state, strconv.Itoa(t.Escalations), strconv.Itoa(t.Recoveries), t.Note})
		}
		if len(t.Matches) == 0 && kind == "EXP-03" {
			rows = append(rows, []string{title, t.Target, "Unavailable", "", "", "", "", strconv.Itoa(t.Escalations)})
		}
		for _, m := range t.Matches {
			if kind == "EXP-03" {
				rows = append(rows, []string{title, m.Node, count(m.Impacts), count(m.Starts), fixedText(m.Peak, 3), fixedText(m.Inclination, 3), elapsedText(m.ResponseMS), strconv.Itoa(t.Escalations)})
			} else if kind == "EXP-06" {
				timing = append(timing, []string{title, m.Node + " · " + m.Stream, fixedText(m.Inclination, 3), fixedText(m.Rain, 1), fixedText(m.Soil, 1), elapsedText(m.ResponseMS), elapsedText(m.ReturnMS), m.Note})
			} else {
				delayed, arrived, usable := "", "", ""
				if m.Delayed != nil {
					delayed = strconv.Itoa(*m.Delayed)
				}
				if t.Restored != nil {
					arrived = strconv.Itoa(m.Recovered)
					usable = strconv.Itoa(*m.UsableAfter)
				}
				stream := m.Node + " · " + m.Stream
				counts = append(counts, []string{title, stream, count(m.Expected), strconv.Itoa(m.Count), strconv.Itoa(m.Distinct), count(m.Missing), strconv.Itoa(m.Valid), usable})
				timing = append(timing, []string{title, stream, excludedText(m.Excluded), delayed, arrived, elapsedText(m.Stale), fmtAt(m.First)})
			}
		}
	}
	switch kind {
	case "EXP-03":
		v.Notes = append(v.Notes, "Detections and site escalations are counted separately. A dash means the timing or measurement could not be established.")
		for _, m := range a.Indicators {
			if m.Unit == "trials" {
				counts = append(counts, []string{m.Name, m.Node, fixedText(m.Value, 0), m.Note})
			}
		}
		addTable(&v.Primary, "Disturbance trials", []string{"Action", "Node", "Trials", "Observed in the trial windows"}, counts)
		addTable(&v.Primary, "Individual actions", []string{"Action", "Node", "Impacts", "Starts", "Peak (g)", "Max tilt °", "First detection (s)", "Escalations"}, rows)
	case "EXP-06":
		addTable(&v.Primary, "Actions and recorded site response", []string{"Time", "Action", "Max complete SAI", "Max partial", "State at boundaries", "Next change (s)"}, rows)
		addTable(&v.Response, "Observations in action windows", []string{"Action", "Stream", "Max tilt °", "Last rain ADC", "Last soil ADC", "First observation (s)", "Return to band (s)", "Evidence"}, timing)
		v.Notes = append(v.Notes, "Highest recorded state · "+a.Warnings.Highest)
	case "EXP-07":
		addTable(&v.Primary, "Interruptions and site observations", []string{"Fault", "Target", "Start", "Restore", "First impaired assessment (s)", "First good after restore (s)"}, rows)
		addTable(&v.Primary, "During the interruption", []string{"Fault", "Stream", "Expected ≈", "Stored", "Distinct ≈", "Missing ≈", "Usable", "Usable delivered after restore"}, counts)
		addTable(&v.Detail, "Delivery during interruptions", []string{"Fault", "Stream", "Excluded from usable", "Delayed", "All arrivals after restore", "Stale estimate (s)", "First new usable after restore"}, timing)
		v.Notes = append(v.Notes, "Estimates use the saved cadence and envelope time. Missing counts gaps in distinct records. Only usable readings count toward measurement coverage.")
		addTable(&v.Response, "Warning states at fault boundaries", []string{"Fault", "Before → end → after", "Escalations", "Recoveries", "Context"}, changes)
	}
}
