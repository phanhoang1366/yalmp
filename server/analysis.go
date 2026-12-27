package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

const analysisVersion = "1.2"
const (
	maxAnalysisRows = 360000
	maxStreamRows   = 150000
	maxActions      = 4096
	maxDecisions    = 4096
	maxSamples      = 40000
)

var errAnalysisLimit = errors.New("run exceeds the analysis limits")
var errRunning = errors.New("finish or abort the experiment before analysis")

type measurementResult struct {
	Provenance    string             `json:"reference_provenance,omitempty"`
	Observation   *observationWindow `json:"observation,omitempty"`
	Node          string             `json:"node"`
	Step          int                `json:"step,omitempty"`
	Field         string             `json:"field"`
	Unit          string             `json:"unit"`
	Basis         string             `json:"basis"`
	Reference     *float64           `json:"reference"`
	ReferenceUnit string             `json:"reference_unit,omitempty"`
	Coverage      *float64           `json:"coverage_pct"`
	Excluded      map[string]int     `json:"excluded,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	statistics
	accuracy
}

type indicator struct {
	Node  string   `json:"node"`
	Step  int      `json:"step,omitempty"`
	Name  string   `json:"name"`
	Unit  string   `json:"unit"`
	Value *float64 `json:"value"`
	Note  string   `json:"note,omitempty"`
}
type intervalRecord struct {
	Node   string `json:"node"`
	Kind   string `json:"kind"`
	From   int64  `json:"from"`
	To     int64  `json:"to"`
	Detail string `json:"detail"`
}
type analysis struct {
	Plate                []plateResponse `json:"plate_responses,omitempty"`
	View                 reportView      `json:"presentation"`
	Dataset              string          `json:"dataset_id"`
	inputs               hash.Hash
	Schema               int                   `json:"schema_version"`
	Version              string                `json:"analysis_version"`
	Generated            time.Time             `json:"generated_at"`
	Cutoff               time.Time             `json:"data_cutoff"`
	Run                  experiment            `json:"experiment"`
	Duration             int64                 `json:"duration_ms"`
	Completed            int                   `json:"completed_steps"`
	Skipped              int                   `json:"skipped_steps"`
	Actions              []recordedAction      `json:"events"`
	History              object                `json:"history"`
	Availability         string                `json:"availability"`
	Observations         int                   `json:"observation_count"`
	Streams              []streamReport        `json:"streams"`
	Results              []measurementResult   `json:"results"`
	Indicators           []indicator           `json:"indicators"`
	Traces               []trace               `json:"charts"`
	Intervals            []intervalRecord      `json:"intervals"`
	Baselines            map[string]*reference `json:"baselines,omitempty"`
	Warnings             warningReport         `json:"warnings"`
	Trials               []trial               `json:"trials"`
	Limitations          []string              `json:"limitations"`
	Methods              []string              `json:"methods"`
	Outcome              string                `json:"outcome"`
	from, to, configStop int64
	scanned              int
}

func (a *analysis) note(s string) {
	if !slices.Contains(a.Limitations, s) {
		a.Limitations = append(a.Limitations, s)
	}
}
func (a *analysis) metric(node string, step int, name, unit string, v *float64, note string) {
	if v == nil && note == "" {
		note = "Insufficient observations"
	}
	a.Indicators = append(a.Indicators, indicator{node, step, name, unit, v, note})
}
func (a *analysis) chart(node, field, unit string, p []seriesPoint, period int64) {
	if len(p) > 0 {
		a.Traces = append(a.Traces, trace{node, field, unit, reduceSeries(p, a.Run.Started, *a.Run.Ended, period)})
	}
}
func (a *analysis) interval(node, kind string, from, to int64, detail string) {
	a.Intervals = append(a.Intervals, intervalRecord{node, kind, from, to, detail})
}

func (x experiment) phase(at int64) (int, string) {
	for i, s := range x.Steps {
		if s.Started == 0 || at < s.Started || at >= s.End {
			continue
		}
		switch {
		case s.ObserveFrom != 0 && at >= s.ObserveFrom && at < s.ObserveUntil:
			return i + 1, "observation"
		case s.Confirmed == 0 || at < s.Confirmed:
			return i + 1, "adjustment"
		case at < s.ObserveFrom:
			return i + 1, "settling"
		default:
			return i + 1, "after observation"
		}
	}
	return 0, "run"
}

func (app *app) analyze(ctx context.Context, id int64, cut int64, export *observationsCSV) (*analysis, error) {
	tx, err := app.db.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	x, err := getExperiment(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if x.Ended == nil {
		return nil, errRunning
	}
	generated := time.Now().UTC()
	a := &analysis{inputs: sha256.New(), Schema: 1, Version: analysisVersion, Cutoff: time.UnixMilli(cut).UTC(), Run: x, Duration: *x.Ended - x.Started, from: x.Started, to: *x.Ended, configStop: *x.Ended,
		Outcome: "Not evaluated. The recorded template specifies no acceptance rule.",
		Methods: []string{
			"Statistics use original eligible observations. Sample SD requires two values. Percentiles interpolate at (n − 1)p. MAD is the median absolute deviation from the median.",
			"Coverage is the union of nominal periods starting at valid samples, clipped to the interval. Counts and unsampled time cannot establish packet loss.",
			"Signed delay is server receipt minus envelope time. Delivery P95 uses nearest rank with at least 20 observations. Device clocks and manual timing add uncertainty.",
			"Recorded warnings retain their original policy. Assessment quality durations cover at most five seconds after each snapshot. Gaps remain unknown.",
		}}
	if x.Revision > maxActions {
		return nil, errAnalysisLimit
	}
	for _, s := range x.Steps {
		switch s.Status {
		case "completed":
			a.Completed++
		case "skipped":
			a.Skipped++
		}
	}
	if x.Status == "aborted" || a.Completed < len(x.Steps) {
		a.note("Incomplete procedure. Only recorded intervals contribute.")
	}
	if len(x.Steps) > 1 {
		a.Methods = append(a.Methods, "Expected counts use the observation duration. Exclusions include adjustment, settling, readings after the deadline and invalid samples within the interval.")
	}
	if x.Template == "EXP-01" {
		a.to = x.Steps[0].ObserveUntil
		a.Methods = append(a.Methods, "Stationary statistics stop at the observation deadline or earlier departure. Variation describes precision only. Warning decisions cover the full run.")
	}
	if x.Template == "EXP-02" || x.Template == "EXP-04" {
		a.note("Relative inclination is unsigned. Compare only with an independent rise from horizontal.")
		uncertainty := x.Parameters.Uncertainty
		if uncertainty == nil || x.Parameters.Length == nil {
			a.note("Reference uncertainty was not recorded.")
		} else {
			length := *x.Parameters.Length
			for i, s := range x.Steps {
				if s.Unit != "mm" || s.Angle == nil || s.Value == nil {
					continue
				}
				lo := math.Asin(max(0, *s.Value-*uncertainty)/length) / rad
				hi := math.Asin(min(length, *s.Value+*uncertainty)/length) / rad
				a.metric("", i+1, "Height uncertainty", "mm", uncertainty, fmt.Sprintf("± height only · %.3f° to %.3f° with fixed pivot distance", lo, hi))
			}
		}
	}
	a.History, err = app.experimentHistory(ctx, tx, x, cut)
	if err != nil {
		return nil, err
	}
	if a.History["outside_retention"] == true {
		a.note("The run starts outside current retention. Measurements may have expired.")
	}
	rows, err := tx.QueryContext(ctx, "SELECT revision,at,detail FROM experiment_events WHERE experiment=? ORDER BY revision", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e recordedAction
		var data string
		if err = rows.Scan(&e.Revision, &e.At, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &e.experimentAction); err != nil {
			return nil, err
		}
		a.Actions = append(a.Actions, e)
		if x.Template == "EXP-01" && e.Type == "marker" && e.At < a.to {
			a.note("Stationary interval includes marked disturbances. Inspect markers before interpreting variation.")
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = a.loadWarnings(ctx, tx); err != nil {
		return nil, err
	}
	if err = a.buildTrials(); err != nil {
		return nil, err
	}
	if export != nil {
		export.start(a, generated)
	}
	anyValid := false
	for _, n := range x.Context.Participants {
		meta, err := a.nodeHistory(ctx, tx, n)
		if err != nil {
			return nil, err
		}
		if meta.ref != nil {
			if a.Baselines == nil {
				a.Baselines = map[string]*reference{}
			}
			a.Baselines[n.ID] = meta.ref
		}
		for _, kind := range []string{"MOT", "ENV"} {
			s := newRunStream(a, n, meta, kind)
			if err = s.scan(ctx, tx, export); err != nil {
				return nil, err
			}
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			s.summarize()
			anyValid = anyValid || s.report.Valid > 0
		}
	}
	if export != nil {
		if err = export.finish(); err != nil {
			return nil, err
		}
	}
	if err = tx.Rollback(); err != nil {
		return nil, err
	}
	a.Availability = "Measurements available"
	if !anyValid {
		a.Availability = "No valid measurements"
	} else {
		for _, s := range a.Streams {
			if s.Count > 0 && (s.Valid < s.Count || s.MaxGap != nil && *s.MaxGap > 2*s.Period) {
				a.Availability = "Partial measurements"
				break
			}
		}
	}
	if a.Observations == 0 {
		a.Availability = "No retained measurements"
	}
	a.finishTrials()
	sort.SliceStable(a.Intervals, func(i, j int) bool { return a.Intervals[i].From < a.Intervals[j].From })
	a.note("Live eligibility per reading, receipt-to-commit delay and uninterrupted candidate histories were not archived.")
	// Cover both the input stream (including filter history) and archived
	// decisions, references and derived results. Rendering time and locale
	// are deliberately outside the identity.
	if err := json.NewEncoder(a.inputs).Encode(a); err != nil {
		return nil, err
	}
	a.Dataset = fmt.Sprintf("%x", a.inputs.Sum(nil))
	a.inputs = nil
	a.Generated = generated
	a.present(a.Run.Context.Zone)

	return a, nil
}

type assessmentSample struct {
	At         int64    `json:"at"`
	SAI        *float64 `json:"sai"`
	Observed   float64  `json:"observed"`
	Coverage   float64  `json:"weight"`
	Quality    string   `json:"quality"`
	Assessment string   `json:"assessment_quality"`
	Policy     string   `json:"policy"`
}
type archivedDecision struct {
	ID           int64              `json:"id"`
	At           int64              `json:"at"`
	Kind         string             `json:"kind"`
	Policy       string             `json:"policy"`
	Previous     string             `json:"previous_state"`
	State        string             `json:"state"`
	Reasons      []string           `json:"reasons"`
	Candidate    *candidate         `json:"candidate,omitempty"`
	Confirmation *int64             `json:"confirmation_ms"`
	Components   map[string]float64 `json:"contributions,omitempty"`
}
type warningReport struct {
	Origin      string             `json:"initial_source"`
	Final       string             `json:"final"`
	HighestNew  string             `json:"highest_new,omitempty"`
	Retained    *bool              `json:"retained_at_start,omitempty"`
	Samples     []assessmentSample `json:"samples"`
	Decisions   []archivedDecision `json:"decisions"`
	Initial     string             `json:"initial"`
	Highest     string             `json:"highest"`
	StateMS     map[string]int64   `json:"state_ms"`
	QualityMS   map[string]int64   `json:"quality_ms"`
	Transitions int                `json:"transitions"`
}

func (w *warningReport) stateAt(t int64) string {
	state := w.Initial
	for _, e := range w.Decisions {
		if e.At > t {
			break
		}
		if e.Kind == "transition" || e.Kind == "reset" {
			state = e.State
		}
	}
	return state
}

func (a *analysis) loadWarnings(ctx context.Context, tx *sql.Tx) error {
	w := &a.Warnings
	w.Initial = a.Run.Context.State
	w.Origin = "start snapshot"
	var state string
	err := tx.QueryRowContext(ctx, `SELECT detail->>'state' FROM warning_events WHERE site=? AND kind='transition' AND at<? ORDER BY at DESC,id DESC LIMIT 1`, a.Run.Site, a.from).Scan(&state)
	if err == nil {
		w.Initial = state
		w.Origin = "earlier decision"
	} else if err != sql.ErrNoRows {
		return err
	}
	if w.Initial == "" || w.Origin == "start snapshot" && a.Run.Context.Evaluated > a.from {
		w.Initial, w.Origin = "Unknown", "unavailable"
	} else if w.Initial == a.Run.Context.State {
		w.Retained = a.Run.Context.Retained
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,at,CASE WHEN detail->'reset' IS NOT NULL THEN 'reset' ELSE kind END,
 policy,detail->>'previous_state',detail->>'state',detail->'reasons',detail->'candidate',detail->'$.assessment.features'
 FROM warning_events WHERE site=? AND kind IN ('transition','configuration') AND at>=? AND at<? ORDER BY at,id LIMIT ?`, a.Run.Site, a.from, *a.Run.Ended, maxDecisions+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	w.StateMS = map[string]int64{}
	w.QualityMS = map[string]int64{}
	state = w.Initial
	w.Highest = state
	prev := a.from
	var elevated int64
	for rows.Next() {
		if len(w.Decisions) >= maxDecisions {
			return errAnalysisLimit
		}
		var e archivedDecision
		var reasons, proof, features []byte
		if err = rows.Scan(&e.ID, &e.At, &e.Kind, &e.Policy, &e.Previous, &e.State, &reasons, &proof, &features); err != nil {
			return err
		}
		if len(reasons) > 0 {
			if err = json.Unmarshal(reasons, &e.Reasons); err != nil {
				return err
			}
		}
		if len(proof) > 0 {
			if err = json.Unmarshal(proof, &e.Candidate); err != nil {
				return err
			}
		}
		if c := e.Candidate; c != nil && c.Start > 0 && e.At >= c.Start {
			dt := e.At - c.Start
			e.Confirmation = &dt
		}
		if len(features) > 0 {
			var f map[string]saiFeature
			if err = json.Unmarshal(features, &f); err != nil {
				return err
			}
			e.Components = map[string]float64{}
			for k, v := range f {
				if v.Contribution != nil {
					e.Components[k] = *v.Contribution
				}
			}
		}
		w.Decisions = append(w.Decisions, e)
		if e.Policy != a.Run.Context.Policy {
			a.configStop = min(a.configStop, e.At)
		}
		if e.Kind != "transition" && e.Kind != "reset" {
			continue
		}
		if slices.Index(levels, e.State) >= watch && e.Previous == "NORMAL" {
			elevated = e.At
		}
		if e.State == "UNASSESSED" {
			elevated = 0
		}
		if e.State == "NORMAL" && elevated != 0 {
			a.metric("", 0, "Return to NORMAL", "s", numeric(float64(e.At-elevated)/1000), fmt.Sprintf("Recorded state duration ending at transition #%d", e.ID))
			elevated = 0
		}
		w.StateMS[state] += e.At - prev
		state = e.State
		prev = e.At
		if e.Kind == "transition" {
			w.Transitions++
			if slices.Index(levels, state) > slices.Index(levels, w.HighestNew) {
				w.HighestNew = state
			}
		}
		if slices.Index(levels, state) > slices.Index(levels, w.Highest) {
			w.Highest = state
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	w.Final = state
	w.StateMS[state] += *a.Run.Ended - prev
	rows, err = tx.QueryContext(ctx, `SELECT at,sai,observed,coverage,quality,assessment_quality,policy FROM warning_samples
 WHERE site=? AND bucket BETWEEN ? AND ? AND at>=? AND at<? ORDER BY bucket LIMIT ?`, a.Run.Site, a.from/sampleInterval, a.to/sampleInterval, a.from, a.to, maxSamples+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(w.Samples) >= maxSamples {
			return errAnalysisLimit
		}
		var p assessmentSample
		if err = rows.Scan(&p.At, &p.SAI, &p.Observed, &p.Coverage, &p.Quality, &p.Assessment, &p.Policy); err != nil {
			return err
		}
		if p.Policy != a.Run.Context.Policy {
			a.configStop = min(a.configStop, p.At)
		}
		w.Samples = append(w.Samples, p)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if a.History["policy_changed"] == true || a.configStop < a.to {
		if a.configStop == a.to {
			a.configStop = a.from
		}
		a.note("Policy change. Derived sensor comparisons stop at the first recorded change, or are withheld if its time is unknown.")
		a.interval("", "Policy change", a.configStop, a.to, "Derived comparisons withheld")
	}
	prev = a.from
	var complete, partial, weight []float64
	var fullChart, partialChart []seriesPoint
	for i, p := range w.Samples {
		end := min(a.to, p.At+sampleInterval)
		if i+1 < len(w.Samples) {
			end = min(end, w.Samples[i+1].At)
		}
		if p.At-prev > sampleInterval/2 {
			a.interval("", "Assessment gap", prev, p.At, "No recorded sample")
		}
		w.QualityMS["unknown"] += p.At - prev
		w.QualityMS[p.Quality] += end - p.At
		prev = end
		weight = append(weight, p.Coverage*100)
		if p.SAI != nil {
			complete = append(complete, *p.SAI)
			fullChart = append(fullChart, seriesPoint{p.At, *p.SAI, i > 0 && w.Samples[i-1].SAI == nil})
		} else if p.Coverage > 0 {
			partial = append(partial, p.Observed)
			partialChart = append(partialChart, seriesPoint{p.At, p.Observed, i > 0 && w.Samples[i-1].SAI != nil})
		}
	}
	w.QualityMS["unknown"] += a.to - prev
	if a.to-prev > sampleInterval/2 {
		a.interval("", "Assessment gap", prev, a.to, "No recorded sample")
	}
	if len(w.Samples) == 0 {
		a.note("No assessment samples available. The transition log is retained separately.")
	} else {
		for i, vs := range [][]float64{complete, partial, weight} {
			if len(vs) == 0 {
				continue
			}
			a.Results = append(a.Results, measurementResult{Field: []string{"Complete SAI", "Partial contribution", "Evidence weight"}[i], Unit: []string{"points", "points", "%"}[i], Basis: "recorded", statistics: describe(vs)})
		}
		a.chart("", "Complete SAI", "points", fullChart, sampleInterval)
		a.chart("", "Partial contribution", "points", partialChart, sampleInterval)
	}
	if a.Run.Template == "EXP-04" || a.Run.Template == "EXP-05A" || a.Run.Template == "EXP-06" {
		for _, key := range []string{"D", "R"} {
			if key == "D" && a.Run.Template == "EXP-05A" || key == "R" && a.Run.Template == "EXP-04" {
				continue
			}
			var vals []float64
			for _, e := range w.Decisions {
				if v, ok := e.Components[key]; ok {
					vals = append(vals, v)
				}
			}
			if len(vals) > 0 {
				a.metric("", 0, "Peak "+key+" at transitions", "points", describe(vals).Max, "Only recorded transition snapshots")
			}
		}
		if a.Run.Template != "EXP-05A" {
			a.note("Feature contributions are available only at confirmed decisions. Continuous contribution peaks and exact trend settling times are unknown.")
		}
	}
	return nil
}

func decisionLabel(e archivedDecision) string {
	if e.Kind == "reset" {
		return e.Previous + " → " + e.State + " (administrative reset)"
	}
	s := strings.Join(e.Reasons, ", ")
	if e.Candidate != nil {
		s = strings.TrimSpace(e.Candidate.Rule + " " + s)
	}
	return fmt.Sprintf("%s → %s %s", e.Previous, e.State, s)
}

func (w warningReport) summary() string {
	initial := w.Initial
	if initial != "Unknown" {
		initial += " (" + w.Origin
		if slices.Index(levels, w.Initial) >= watch {
			initial += ", already active"
		}
		if w.Retained != nil && *w.Retained {
			initial += ", retained without current support"
		}
		initial += ")"
	}
	highest := w.HighestNew
	if highest == "" {
		highest = "None"
	}
	return fmt.Sprintf("Initial state · %s. New transitions · %d. Highest recorded · %s. Highest newly entered · %s. Final state · %s.", initial, w.Transitions, w.Highest, highest, w.Final)
}
