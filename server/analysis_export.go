package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slopewatch/internal/calibration"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

func (app *app) analysisHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	format := r.URL.Query().Get("format")
	types := map[string]string{"": "application/json", "analysis.json": "application/json", "observations.csv": "text/csv", "results.csv": "text/csv", "report.md": "text/markdown"}
	if err != nil || id < 1 || types[format] == "" {
		http.Error(w, "invalid experiment or format", 400)
		return
	}
	q := r.URL.Query()
	cutoff := now()
	if q.Has("cutoff") {
		t, e := time.Parse(time.RFC3339Nano, q.Get("cutoff"))
		if e != nil || t.UnixMilli() < 1 || t.UnixMilli() > cutoff {
			http.Error(w, "invalid analysis cutoff", 400)
			return
		}
		cutoff = t.UnixMilli()
	}
	zone := q.Get("timezone")
	if _, e := time.LoadLocation(zone); e != nil || zone == "Local" || len(zone) > 128 {
		http.Error(w, "invalid timezone", 400)
		return
	}
	if !app.reportMu.TryLock() {
		http.Error(w, "Another report is being prepared. Try again shortly.", 429)
		return
	}
	defer app.reportMu.Unlock()
	var export *observationsCSV
	var file *os.File
	// Spool before sending headers. A slow download cannot pin the WAL and
	// an interrupted query cannot masquerade as a successful partial export.
	if format == "observations.csv" {
		file, err = os.CreateTemp("", "slopewatch-observations-*.csv")
		if err != nil {
			http.Error(w, "temporary export storage unavailable", 503)
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
		export = &observationsCSV{w: csv.NewWriter(file)}
	}
	a, err := app.analyze(r.Context(), id, cutoff, export)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "unknown experiment", 404)
		return
	case errors.Is(err, errRunning):
		http.Error(w, err.Error(), 409)
		return
	case errors.Is(err, errAnalysisLimit):
		http.Error(w, err.Error(), 422)
		return
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, "analysis time limit reached", 503)
		return
	case err != nil:
		http.Error(w, "analysis unavailable", 503)
		return
	}
	if q.Has("dataset") && a.Dataset != q.Get("dataset") {
		http.Error(w, "The selected data has changed. Recalculate the experiment before downloading.", 409)
		return
	}
	if a.Run.Context.Zone == "" {
		if zone == "" {
			for _, site := range app.inventory.Sites {
				if site.ID == a.Run.Site {
					zone = site.Timezone
					break
				}
			}
		}
		if zone != "" {
			a.present(zone)
		}
	}
	w.Header().Set("X-Slopewatch-Dataset", a.Dataset)
	w.Header().Set("X-Slopewatch-Version", a.Version)
	w.Header().Set("X-Slopewatch-Generated", a.Generated.Format(time.RFC3339Nano))
	w.Header().Set("X-Slopewatch-Count", strconv.Itoa(a.Observations))
	if file != nil {
		if _, err = file.Seek(0, 0); err != nil {
			http.Error(w, "export unavailable", 503)
			return
		}
	}
	w.Header().Set("Content-Type", types[format]+"; charset=utf-8")
	w.Header().Set("X-Slopewatch-Cutoff", a.Cutoff.Format(time.RFC3339Nano))
	if format != "" {
		name := fmt.Sprintf("%s_%s_%d_%s", a.Run.Template, time.UnixMilli(a.Run.Started).UTC().Format("20060102_150405"), id, format)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	switch format {
	case "observations.csv":
		io.Copy(w, file)
	case "results.csv":
		a.resultsCSV(w)
	case "report.md":
		a.markdown(w)
	case "analysis.json":
		if err = a.writeJSON(w); err != nil {
			http.Error(w, "export unavailable", 503)
		}
	default:
		reply(w, a, nil)
	}
}

func iso(t int64) string { return time.UnixMilli(t).UTC().Format("2006-01-02T15:04:05.000Z") }
func textCell(s string) string {
	trimmed := strings.TrimLeft(s, " \r\n\t\ufeff")
	if strings.ContainsAny(trimmed[:min(1, len(trimmed))], "=+-@") || strings.ContainsAny(s[:min(1, len(s))], "\t\r\n") {
		return "'" + s
	}
	return s
}
func decimal(v *float64) string {
	if v == nil {
		return ""
	}
	if *v == 0 {
		return "0"
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}
func stepNumber(step int) string {
	if step == 0 {
		return ""
	}
	return strconv.Itoa(step)
}

type observationsCSV struct {
	soil                           *calibration.Profile
	w                              *csv.Writer
	a                              *analysis
	id, cut, node, kind, generated string
}

func (o *observationsCSV) start(a *analysis, generated time.Time) {
	if o.generated == "" {
		o.generated = generated.Format(time.RFC3339Nano)
	}
	o.a = a
	o.id = strconv.FormatInt(a.Run.ID, 10)
	o.cut = a.Cutoff.Format(time.RFC3339Nano)
	o.w.Write([]string{"experiment", "template", "cutoff_utc", "step", "phase", "node", "stream", "envelope_utc", "source_stamp", "basis", "measurement_utc", "received_utc", "session", "gateway", "sequence", "extended_tick", "measurement", "unit", "raw", "validity", "filtered_adc", "derived", "derived_unit", "plate", "soil_quality", "live_eligible", "confirmed_reference", "reference_unit", "impacts_delta", "vibration_starts_delta", "impact_flag", "vibration_active", "impact_counter", "vibration_counter", "version", "generated_utc", "step_label", "reference_basis", "confirmed_utc", "reference_provenance", "raw_range", "filtered_range", "clamped", "calibration_version", "provisional", "dry_adc", "wet_adc", "repeated", "suspect"})
}
func (o *observationsCSV) field(p rawRecord, at int64, name, unit string, raw *float64, reason string, filtered, derived *float64, plate, quality string) {
	x := o.a.Run
	step, phase := x.phase(at)
	ref, u := "", ""
	if step > 0 && phase != "adjustment" {
		s := x.Steps[step-1]
		ref, u = decimal(s.Value), s.Unit
	}
	if reason == "" {
		reason = "valid"
	}
	du := ""
	if derived != nil {
		du = "% relative"
		if name == "relative_inclination" {
			du = "deg"
		}
	}
	row := []string{o.id, x.Template, o.cut, stepNumber(step), phase, textCell(o.node), o.kind, iso(p.at), textCell(p.stamp), textCell(p.basis), iso(at), iso(p.seen), textCell(p.session), textCell(p.gateway), textCell(p.seq), strconv.FormatInt(p.tick, 10), name, unit, decimal(raw), reason, decimal(filtered), decimal(derived), du, plate, quality, "not recorded", ref, textCell(u)}
	if name == "peak_g" {
		row = append(row, strconv.FormatInt(p.impacts, 10), strconv.FormatInt(p.starts, 10))
		for _, k := range []string{"impact", "vibration_active", "impact_events", "vibration_events"} {
			v := ""
			if p.data[k] != nil {
				v = textCell(fmt.Sprint(p.data[k]))
			}
			row = append(row, v)
		}
	} else {
		row = append(row, "", "", "", "", "", "")
	}
	label, basis, confirmation := x.csvStep(step)
	if phase == "adjustment" {
		basis, confirmation = "", ""
	}
	source := ""
	if step > 0 && confirmation != "" {
		source = x.source(x.Steps[step-1])
	}
	row = append(row, o.a.Version, o.generated, label, basis, confirmation, source)
	extra := make([]string, 7)
	if name == "soil_raw" {
		if raw != nil {
			extra[0] = o.soil.SoilRange(*raw).Status
		}
		if filtered != nil {
			d := o.soil.SoilRange(*filtered)
			extra[1] = d.Status
			if o.soil != nil {
				extra[2] = strconv.FormatBool(d.Clamped)
			}
		}
		if c := o.soil; c != nil {
			extra[3] = strconv.Itoa(c.Version)
			extra[4] = fmt.Sprint(*c.Provisional)
			extra[5] = strconv.Itoa(*c.Dry)
			extra[6] = strconv.Itoa(*c.Wet)
		}
	}
	row = append(row, extra...)
	o.w.Write(append(row, strconv.FormatBool(p.repeat), strconv.FormatBool(p.suspect)))
}
func (x experiment) csvStep(step int) (string, string, string) {
	if step < 1 || step > len(x.Steps) {
		return "", "", ""
	}
	t := ""
	if at := x.Steps[step-1].Confirmed; at > 0 {
		t = iso(at)
	}
	return textCell(x.condition(step)), x.referenceBasis(step), t
}
func (o *observationsCSV) finish() error { o.w.Flush(); return o.w.Error() }

func (a *analysis) resultsCSV(out io.Writer) {
	w := csv.NewWriter(out)
	defer w.Flush()
	w.Write([]string{"experiment", "template", "site", "version", "cutoff_utc", "step", "node", "measurement", "unit", "basis", "reference", "reference_unit", "count", "mean", "median", "sd", "min", "max", "range", "p05", "p95", "mad", "bias", "mae", "rmse", "max_abs_error", "coverage_pct", "excluded", "value", "availability", "note", "generated_utc", "dataset_id", "step_label", "reference_basis", "confirmed_utc", "reference_provenance", "duration_ms", "expected", "longest_gap_ms", "significant_gaps", "segments", "interrupted", "warmup_periods", "warmup_samples", "calibration_version", "provisional", "dry_adc", "wet_adc", "calibrated_count", "beyond_dry", "at_dry", "within", "at_wet", "beyond_wet", "clamped_pct", "stored", "distinct_estimate", "usable", "expected_estimate", "missing_estimate", "received_after_restore", "usable_after_restore"})
	write := func(r measurementResult, value *float64, status, note string, counts ...string) {
		excluded := ""
		if len(r.Excluded) > 0 {
			excluded = encode(r.Excluded)
		}
		label, basis, confirmation := a.Run.csvStep(r.Step)
		row := []string{strconv.FormatInt(a.Run.ID, 10), a.Run.Template, textCell(a.Run.Site), a.Version, a.Cutoff.Format(time.RFC3339Nano), stepNumber(r.Step), textCell(r.Node), textCell(r.Field), textCell(r.Unit), r.Basis, decimal(r.Reference), textCell(r.ReferenceUnit), strconv.Itoa(r.Count), decimal(r.Mean), decimal(r.Median), decimal(r.SD), decimal(r.Min), decimal(r.Max), decimal(r.Range), decimal(r.P05), decimal(r.P95), decimal(r.MAD), decimal(r.Bias), decimal(r.MAE), decimal(r.RMSE), decimal(r.Worst), decimal(r.Coverage), excluded, decimal(value), status, textCell(note), a.Generated.Format(time.RFC3339Nano), a.Dataset, label, basis, confirmation, r.Provenance}
		extra := make([]string, 19+7)
		copy(extra[19:], counts)
		if o := r.Observation; o != nil {
			for i, v := range []any{o.Duration, o.Expected, o.Longest, o.Gaps, o.Segments, o.Interrupted, o.Warmups, o.WarmSamples} {
				extra[i] = fmt.Sprint(v)
			}
			if c := o.Range; c != nil {
				for i, v := range []any{c.Revision, c.Provisional, c.Dry, c.Wet, c.Eligible, c.BeyondDry, c.AtDry, c.Within, c.AtWet, c.BeyondWet, decimal(c.Clamped)} {
					extra[8+i] = fmt.Sprint(v)
				}
			}
		}
		w.Write(append(row, extra...))
	}
	write(measurementResult{Field: "Experiment " + a.Run.Status, Basis: "summary"}, nil, a.AnalysisStatus, a.Availability)
	write(measurementResult{Field: "Warning states", Basis: "context"}, nil, a.Warnings.Final, a.Warnings.summary())
	p := a.Run.Parameters
	parameter := func(name, unit, source string, v *float64) {
		write(measurementResult{Field: name, Basis: "parameter", Unit: unit, Provenance: sourceLabel(v, source)}, v, "", attributed(v, unit, source))
	}
	if a.Run.Template == "EXP-02" || a.Run.Template == "EXP-04" {
		parameter("Pivot distance", "mm", p.LengthSource, p.Length)
	}
	if a.Run.Template == "EXP-05B" {
		parameter("Initial soil mass", "g", p.MassSource, p.Mass)
		parameter("Insertion depth", "mm", p.DepthSource, p.Depth)
		if p.InitialMoisture != "" {
			write(measurementResult{Field: "Initial moisture", Basis: "parameter"}, nil, "", p.InitialMoisture)
		}
	}
	for _, e := range a.Actions {
		if e.Type == "clarification" {
			write(measurementResult{Field: "Retrospective clarification", Basis: "note"}, nil, "", iso(e.At)+" · "+e.Notes)
		} else if e.Type == "marker" {
			write(measurementResult{Field: e.Label, Step: e.Step, Node: e.Node, Unit: e.Unit, Basis: "marker", Provenance: sourceLabel(e.Value, e.Provenance)}, e.Value, "", iso(e.At)+" · "+e.Notes)
		}
	}
	for _, r := range a.Results {
		status := "available"
		if r.Count == 0 {
			status = "unavailable"
		}
		write(r, nil, status, r.Reason)
	}
	for _, m := range a.Indicators {
		status := "available"
		if m.Value == nil {
			status = "unavailable"
		}
		r := measurementResult{Node: m.Node, Step: m.Step, Field: m.Name, Unit: m.Unit, Basis: "indicator"}
		if m.Step > 0 {
			r.Provenance = a.Run.source(a.Run.Steps[m.Step-1])
		}
		write(r, m.Value, status, m.Note)
	}
	for _, s := range a.Streams {
		note := fmt.Sprintf("Nominal period %d ms. Missing estimates count gaps in distinct records.", s.Period)
		missing := ""
		if s.Missing != nil {
			missing = strconv.FormatInt(*s.Missing, 10)
		}
		if s.MaxGap != nil {
			note += fmt.Sprintf(", max gap %d ms", *s.MaxGap)
		}
		write(measurementResult{Node: s.Node, Field: s.Kind, Unit: "ms", Basis: "delivery", statistics: statistics{Count: s.DelayCount, Median: s.Median, P95: s.P95, Max: s.Max}, Coverage: s.Coverage, Excluded: s.Excluded}, nil, s.Status, note, strconv.Itoa(s.Count), strconv.Itoa(s.Distinct), strconv.Itoa(s.Valid), strconv.FormatInt(s.Expected, 10), missing)
	}
	for _, t := range a.Trials {
		for _, m := range t.Matches {
			name := fmt.Sprintf("#%d %s · %s", t.Revision, t.Label, m.Stream)
			if m.Expected != nil {
				arrived, usable := "", ""
				if m.UsableAfter != nil {
					arrived, usable = strconv.Itoa(m.Recovered), strconv.Itoa(*m.UsableAfter)
				}
				note := fmt.Sprintf("Envelope time [%s, %s). Estimates use the saved cadence. After restore uses server receipt time.", iso(t.At), iso(t.Until))
				write(measurementResult{Node: m.Node, Field: name, Basis: "outage", Unit: "records", statistics: statistics{Count: m.Count}, Excluded: m.Excluded}, nil, "", note,
					strconv.Itoa(m.Count), strconv.Itoa(m.Distinct), strconv.Itoa(m.Valid), strconv.FormatInt(*m.Expected, 10), strconv.FormatInt(*m.Missing, 10), arrived, usable)
			}
			for i, v := range []*int64{m.ResponseMS, t.TransitionMS, m.Stale, t.AssessmentMS} {
				if i >= 2 && a.Run.Template != "EXP-07" {
					continue
				}
				status := "unavailable"
				var value *float64
				if v != nil {
					value = numeric(float64(*v))
					status = "available"
				}
				write(measurementResult{Node: m.Node, Field: name + " " + []string{"response", "transition", "estimated stale", "assessment restoration"}[i], Basis: "trial", Unit: "ms", statistics: statistics{Count: m.Valid}}, value, status, strings.TrimSpace(t.Note+" "+m.Note))
			}
		}
	}
}

// Dashboard JSON follows existing epoch-ms APIs. The portable JSON file
// uses ISO times, including nested evidence clocks, never duration fields.
func (a *analysis) writeJSON(w io.Writer) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value any
	if err = d.Decode(&value); err != nil {
		return err
	}
	var walk func(any)
	walk = func(v any) {
		switch obj := v.(type) {
		case []any:
			for _, item := range obj {
				walk(item)
			}
		case map[string]any:
			for k, item := range obj {
				if n, ok := item.(json.Number); ok && (strings.HasSuffix(k, "_at") || k == "at" || k == "until" || k == "seen" || k == "observe_from" || k == "observe_until" || k == "from" || k == "to" || k == "first" || k == "last" || k == "eligible_since" || k == "first_assessment" || k == "last_assessment") {
					if t, e := n.Int64(); e == nil {
						obj[k] = iso(t)
					}
				} else {
					walk(item)
				}
			}
		}
	}
	walk(value)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func md(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", " ", "\n", " ", "\t", " ").Replace(s)
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune("\\|[]!*_`#~", c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}
func displayNumber(v *float64) string {
	if v == nil {
		return "—"
	}
	s := strconv.FormatFloat(*v, 'f', 3, 64)
	if s == "-0.000" {
		return "0.000"
	}
	return s
}
func (a *analysis) markdown(w io.Writer) {
	x, v := a.Run, a.View
	z, stamp := displayClock(v.Zone, x)
	date := func(t int64) string { return time.UnixMilli(t).In(z).Format("2006-01-02 15:04:05.000 -07:00") }
	out := func(format string, args ...any) { fmt.Fprintf(w, format, args...) }
	table := func(t reportTable) {
		if len(t.Rows) == 0 {
			return
		}
		if t.Title != "" {
			out("### %s\n\n", md(t.Title))
		}
		line := func(cells []string) {
			out("|")
			for _, cell := range cells {
				out(" %s |", md(cell))
			}
			out("\n")
		}
		line(t.Headers)
		out("|%s\n", strings.Repeat("---|", len(t.Headers)))
		for _, row := range t.Rows {
			line(row)
		}
		out("\n")
	}
	out("# %s\n\n## Objective\n\n%s\n\n", md(x.Name), v.Objective)
	out("## Experimental setup\n\n%s v%d · Run %d · %s · %s\n\n", x.Template, x.Plan.Version, x.ID, md(x.Site), x.Status)
	out("%s to %s · %s · %s s\n\n", date(x.Started), stamp(*x.Ended), z.String(), secondsText(a.Duration))
	for _, n := range x.Context.Participants {
		out("- %s", md(n.ID))
		if n.Source != "" {
			out(" · %s", md(n.Source))
		}
		if n.Installation != "" {
			out(" · installation %s", md(n.Installation))
		}
		if n.Baseline > 0 && x.Template != "EXP-05A" && x.Template != "EXP-05B" {
			out(" · baseline %d", n.Baseline)
		}
		if n.Rain != nil && x.Template != "EXP-05B" {
			out(" · plate calibration v%d", n.Rain.Version)
		}
		if n.Soil != nil && x.Template != "EXP-05A" && x.Template != "EXP-05B" {
			out(" · soil calibration v%d", n.Soil.Version)
		}
		out("\n")
	}
	if x.Parameters.Observe != nil {
		out("- Planned observation · %d s", *x.Parameters.Observe)
		if x.Parameters.Settle != nil {
			out(" after %d s settling", *x.Parameters.Settle)
		}
		out("\n")
	}
	for _, note := range v.Notes {
		out("- %s\n", md(note))
	}
	if x.Notes != "" {
		out("- Operator notes · %s\n", md(x.Notes))
	}
	out("\n## Procedure\n\n")
	procedure := reportTable{Headers: []string{"Local time", "Action"}}
	for i, e := range a.Actions {
		when := stamp(e.At)
		if e.Type == "clarification" {
			when = date(e.At)
		}
		procedure.Rows = append(procedure.Rows, []string{when, v.Actions[i]})
	}
	table(procedure)
	var refs [][]string
	for i, s := range x.Steps {
		if s.Started == 0 {
			continue
		}
		target := x.Plan.Steps[i]
		actual := attributed(s.Value, s.Unit, s.Provenance)
		if s.AppliedTarget {
			actual = quantityText(s.Value, s.Unit) + " applied as suggested"
		} else if s.Confirmed != 0 && s.Value == nil && s.Provenance == "" {
			actual = "Action only"
		}
		status := s.Status
		if s.ObserveFrom > 0 && s.Confirmed == 0 {
			actual = "Stationary observation"
		}
		interval := ""
		if s.ObserveFrom != 0 {
			interval = stamp(s.ObserveFrom) + " – " + stamp(s.ObserveUntil)
		}
		angle := ""
		if s.Angle != nil && s.Unit == "mm" {
			angle = fixedText(s.Angle, 3) + "°"
		}
		refs = append(refs, []string{v.Conditions[i], status, quantityText(target.Target, target.Unit), actual, angle, interval})
	}
	if len(refs) > 0 {
		out("## Reference conditions\n\n")
		var tables []reportTable
		addTable(&tables, "", []string{"Step", "Status", "Suggested", "Confirmed", "Derived angle", "Observation interval"}, refs)
		table(tables[0])
	}
	out("## Measurement results\n\n%s · %d stored records\n\n", a.Availability, a.Observations)
	if len(v.Primary) == 0 {
		out("Insufficient observations for the selected procedure.\n\n")
	}
	for _, t := range v.Primary {
		table(t)
	}
	if len(v.Response) > 0 {
		out("## Response and transition analysis\n\n")
		for _, t := range v.Response {
			table(t)
		}
	}
	for _, t := range v.Detail {
		switch t.Title {
		case "Site assessment":
			continue
		case "Measurement statistics":
			if x.Template != "CUSTOM" && x.Template != "EXP-01" && x.Template != "EXP-02" && x.Template != "EXP-04" && x.Template != "EXP-05B" {
				continue
			}
		}
		table(t)
	}
	out("## Site assessment\n\n")
	if x.Context.Scoring != "" {
		out("Scoring %s v%d", md(x.Context.Scoring), x.Context.ScoringVersion)
		if x.Context.Warning != "" {
			out(" · Warning %s v%d · %s", md(x.Context.Warning), x.Context.WarningVersion, md(x.Context.Mode))
		}
		out("\n\n")
	}
	out("%s\n\n", md(v.WarningSummary))
	for _, t := range v.Detail {
		if t.Title == "Site assessment" {
			t.Title = ""
			table(t)
		}
	}
	var decisions [][]string
	for _, e := range a.Warnings.Decisions {
		label := strings.TrimSpace(decisionLabel(e))
		if e.Kind == "configuration" {
			label = "Configuration changed · " + label
		}
		decisions = append(decisions, []string{stamp(e.At), label, elapsedText(e.Confirmation)})
	}
	var decisionTables []reportTable
	addTable(&decisionTables, "", []string{"Time", "Recorded decision", "Candidate to confirmation (s)"}, decisions)
	for _, t := range decisionTables {
		table(t)
	}
	out("## Delivery and data completeness\n\n")
	var delivery [][]string
	for _, s := range a.Streams {
		if s.Count == 0 && s.Status == "Unsupported at start" {
			continue
		}
		name := s.Node + " · " + s.Kind
		if s.Count == 0 {
			name += " · " + s.Status
		}
		missing := ""
		if s.Missing != nil {
			missing = strconv.FormatInt(*s.Missing, 10)
		}
		delivery = append(delivery, []string{name, strconv.Itoa(s.Count), strconv.Itoa(s.Distinct), strconv.Itoa(s.Valid), excludedText(s.Excluded), strconv.FormatInt(s.Expected, 10), missing, fixedText(s.Coverage, 3), fixedText(s.Median, 1), fixedText(s.P95, 1)})
	}
	var deliveryTables []reportTable
	addTable(&deliveryTables, "", []string{"Stream", "Stored", "Distinct ≈", "Usable", "Excluded from usable", "Expected ≈", "Missing ≈", "Usable time %", "Median delay (ms)", "P95 (ms)"}, delivery)
	for _, t := range deliveryTables {
		table(t)
	}
	out("## Limitations\n\n")
	for _, s := range a.Limitations {
		out("- %s\n", md(s))
	}
	out("\n## Calculation methods\n\n")
	for _, s := range a.Methods {
		out("- %s\n", md(s))
	}
	out("\nAnalysis %s · cutoff %s · generated %s · %s\n\nData ID %s\n", a.Version, date(a.Cutoff.UnixMilli()), date(a.Generated.UnixMilli()), z.String(), a.Dataset)
}
