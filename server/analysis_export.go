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
	a, err := app.analyze(r.Context(), id, now(), export)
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
	w                   *csv.Writer
	a                   *analysis
	id, cut, node, kind string
}

func (o *observationsCSV) start(a *analysis) {
	o.a = a
	o.id = strconv.FormatInt(a.Run.ID, 10)
	o.cut = a.Cutoff.Format(time.RFC3339Nano)
	o.w.Write([]string{"experiment", "template", "cutoff_utc", "step", "phase", "node", "stream", "envelope_utc", "source_stamp", "basis", "measurement_utc", "received_utc", "session", "gateway", "sequence", "extended_tick", "measurement", "unit", "raw", "validity", "filtered_adc", "derived", "derived_unit", "plate", "soil_quality", "live_eligible", "confirmed_reference", "reference_unit", "impacts_delta", "vibration_starts_delta", "impact_flag", "vibration_active", "impact_counter", "vibration_counter"})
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
	o.w.Write(row)
}
func (o *observationsCSV) finish() error { o.w.Flush(); return o.w.Error() }

func (a *analysis) resultsCSV(out io.Writer) {
	w := csv.NewWriter(out)
	defer w.Flush()
	w.Write([]string{"experiment", "template", "site", "version", "cutoff_utc", "step", "node", "measurement", "unit", "basis", "reference", "reference_unit", "count", "mean", "median", "sd", "min", "max", "range", "p05", "p95", "mad", "bias", "mae", "rmse", "max_abs_error", "coverage_pct", "excluded", "value", "availability", "note"})
	write := func(r measurementResult, value *float64, status, note string) {
		excluded := ""
		if len(r.Excluded) > 0 {
			excluded = encode(r.Excluded)
		}
		w.Write([]string{strconv.FormatInt(a.Run.ID, 10), a.Run.Template, textCell(a.Run.Site), a.Version, a.Cutoff.Format(time.RFC3339Nano), stepNumber(r.Step), textCell(r.Node), textCell(r.Field), textCell(r.Unit), r.Basis, decimal(r.Reference), textCell(r.ReferenceUnit), strconv.Itoa(r.Count), decimal(r.Mean), decimal(r.Median), decimal(r.SD), decimal(r.Min), decimal(r.Max), decimal(r.Range), decimal(r.P05), decimal(r.P95), decimal(r.MAD), decimal(r.Bias), decimal(r.MAE), decimal(r.RMSE), decimal(r.Worst), decimal(r.Coverage), excluded, decimal(value), status, textCell(note)})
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
		write(measurementResult{Node: m.Node, Step: m.Step, Field: m.Name, Unit: m.Unit, Basis: "indicator"}, m.Value, status, m.Note)
	}
	for _, s := range a.Streams {
		note := fmt.Sprintf("%d received, %d valid, %d expected", s.Count, s.Valid, s.Expected)
		if s.MaxGap != nil {
			note += fmt.Sprintf(", max gap %d ms", *s.MaxGap)
		}
		write(measurementResult{Node: s.Node, Field: s.Kind, Unit: "ms", Basis: "delivery", statistics: statistics{Count: s.DelayCount, Median: s.Median, P95: s.P95, Max: s.Max}, Coverage: s.Coverage, Excluded: s.Excluded}, nil, s.Status, note)
	}
	for _, t := range a.Trials {
		for _, m := range t.Matches {
			name := fmt.Sprintf("#%d %s · %s", t.Revision, t.Label, m.Stream)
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
	x := a.Run
	z, err := time.LoadLocation(x.Context.Zone)
	if err != nil || x.Context.Zone == "" {
		z = time.UTC
	}
	stamp := func(t int64) string { return time.UnixMilli(t).In(z).Format("2006-01-02 15:04:05.000 -07:00") }
	out := func(s string, args ...any) { fmt.Fprintf(w, s, args...) }
	out("# %s\n\n## Objective\n\n%s · %s (v%d)\n\n%s\n\n", md(x.Name), x.Template, md(x.Plan.Title), x.Plan.Version, md(x.Plan.Instruction))
	out("## Experimental configuration\n\nRun %d · %s · %s · %s\n\n%s to %s (%s) · %.3f s\n\n", x.ID, md(x.Site), md(x.Status), md(strings.Join(x.Nodes, ", ")), stamp(x.Started), stamp(*x.Ended), z, float64(a.Duration)/1000)
	out("Scoring %s v%d", md(x.Context.Scoring), x.Context.ScoringVersion)
	if x.Context.Warning != "" {
		out(" · Warning %s v%d · %s", md(x.Context.Warning), x.Context.WarningVersion, md(x.Context.Mode))
	}
	out("\n\n")
	for _, n := range x.Context.Participants {
		out("- %s · installation %s", md(n.ID), md(n.Installation))
		if n.Baseline > 0 {
			out(" · baseline %d", n.Baseline)
		}
		if n.Soil != nil {
			out(" · soil v%d", n.Soil.Version)
		}
		if n.Rain != nil {
			out(" · plate v%d", n.Rain.Version)
		}
		out("\n")
	}
	if p := x.Parameters; p.Length != nil {
		out("\nPivot distance %s mm\n", decimal(p.Length))
	} else if p.Mass != nil {
		out("\nInitial soil mass %s g\n", decimal(p.Mass))
	}
	out("\n## Procedure\n\n%d completed steps · %d skipped steps\n\n%s\n\n", a.Completed, a.Skipped, md(x.Notes))
	for _, e := range a.Actions {
		label := strings.TrimSpace(strings.Join([]string{e.Type, md(e.Node), md(e.Label), decimal(e.Value), md(e.Unit), md(e.Notes)}, " "))
		out("- %s · %s\n", stamp(e.At), label)
	}
	if len(x.Steps) > 0 {
		out("\n## Reference measurements\n\n|Step|Status|Target|Confirmed|Angle (°)|Observation (s)|\n|---|---|---|---|---|---|\n")
		for i, s := range x.Steps {
			p := x.Plan.Steps[i]
			duration := "—"
			if s.ObserveFrom != 0 {
				duration = fmt.Sprintf("%.3f", float64(s.ObserveUntil-s.ObserveFrom)/1000)
			}
			status := s.Status
			if status == "" {
				status = "Not started"
			}
			out("|%d|%s|%s %s|%s %s|%s|%s|\n", i+1, status, decimal(p.Target), p.Unit, decimal(s.Value), md(s.Unit), displayNumber(s.Angle), duration)
		}
	}
	out("\n## Results\n\n%s · %d observations\n\n", a.Availability, a.Observations)
	if len(a.Results) > 0 {
		out("|Node|Step|Measure|Unit|Basis|n|Mean|Median|SD|Bias|MAE|RMSE|Coverage (%%)|\n|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
		for _, v := range a.Results {
			out("|%s|%s|%s|%s|%s|%d|%s|%s|%s|%s|%s|%s|%s|\n", md(v.Node), stepNumber(v.Step), v.Field, v.Unit, v.Basis, v.Count, displayNumber(v.Mean), displayNumber(v.Median), displayNumber(v.SD), displayNumber(v.Bias), displayNumber(v.MAE), displayNumber(v.RMSE), displayNumber(v.Coverage))
		}
	}
	out("\n")
	for _, m := range a.Indicators {
		out("- %s %s %s · %s %s · %s\n", md(m.Node), stepNumber(m.Step), md(m.Name), displayNumber(m.Value), md(m.Unit), md(m.Note))
	}
	for _, t := range a.Trials {
		out("\n%s · %s · %d assessment samples · %d escalations · %d recoveries", stamp(t.At), md(t.Label), t.Samples, t.Escalations, t.Recoveries)
		if t.Note != "" {
			out(" · %s", md(t.Note))
		}
		if t.TransitionMS != nil {
			out(" · first transition after %d ms", *t.TransitionMS)
		}
		if t.Restored != nil {
			out(" · interruption %d ms", *t.Restored-t.At)
		}
		if t.AssessmentMS != nil {
			out(" · good assessment after restoration %d ms", *t.AssessmentMS)
		}
		out("\n\n")
		for _, m := range t.Matches {
			out("- %s %s · %d valid", md(m.Node), m.Stream, m.Valid)
			if m.Valid > 0 && m.Stream == "MOT" {
				out(" · %d impacts · %d vibration starts", *m.Impacts, *m.Starts)
			}
			if m.ResponseMS != nil {
				out(" · response %d ms", *m.ResponseMS)
			}
			if m.Stale != nil {
				out(" · estimated stale after %d ms", *m.Stale)
			}
			if m.Note != "" {
				out(" · %s", md(m.Note))
			}
			out("\n")
		}
	}
	out("\n## Warning transitions\n\n%d confirmed · highest recorded state %s\n\n", a.Warnings.Transitions, a.Warnings.Highest)
	for _, e := range a.Warnings.Decisions {
		out("- %s · %s · %s", stamp(e.At), e.Kind, md(strings.TrimSpace(decisionLabel(e))))
		if e.Confirmation != nil {
			out(" · confirmation %d ms", *e.Confirmation)
		}
		out("\n")
	}
	out("\n## Data quality and limitations\n\n|Node|Stream|Received|Valid|Expected estimate|Coverage (%%)|Median delay (ms)|P95 (ms)|\n|---|---|---|---|---|---|---|---|\n")
	for _, s := range a.Streams {
		out("|%s|%s|%d|%d|%d|%s|%s|%s|\n", md(s.Node), s.Kind, s.Count, s.Valid, s.Expected, displayNumber(s.Coverage), displayNumber(s.Median), displayNumber(s.P95))
	}
	out("\n%s\n\n", a.Outcome)
	for _, s := range a.Limitations {
		out("- %s\n", md(s))
	}
	out("\n## Calculation methods\n\nVersion %s · generated %s · cutoff %s · %s\n\n", a.Version, stamp(a.Generated.UnixMilli()), stamp(a.Cutoff.UnixMilli()), z)
	for _, s := range a.Methods {
		out("- %s\n", md(s))
	}
}
