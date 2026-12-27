package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/system", a.system)
	mux.HandleFunc("GET /api/v1/notifications", a.notificationHistory)
	mux.HandleFunc("POST /api/v1/notifications/test", a.testNotification)
	mux.HandleFunc("GET /api/v1/nodes", a.nodes)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/nodes/{node}/maintenance", a.maintenanceHTTP)
	}
	mux.HandleFunc("GET /api/v1/sites", a.sites)
	mux.HandleFunc("GET /api/v1/experiments/templates", a.experimentTemplates)
	mux.HandleFunc("GET /api/v1/experiments", a.listExperiments)
	mux.HandleFunc("GET /api/v1/experiments/{id}", a.readExperiment)
	mux.HandleFunc("GET /api/v1/experiments/{id}/analysis", a.analysisHTTP)
	mux.HandleFunc("POST /api/v1/experiments", a.writeExperiment)
	mux.HandleFunc("POST /api/v1/experiments/{id}/events", a.writeExperiment)
	mux.HandleFunc("GET /api/v1/warnings", a.currentWarnings)
	mux.HandleFunc("POST /api/v1/warnings/{site}/reset", a.resetWarningHTTP)
	mux.HandleFunc("GET /api/v1/warnings/history", a.warningHistory)
	mux.HandleFunc("GET /api/v1/warnings/timeline", a.warningTimeline)
	mux.HandleFunc("GET /api/v1/events", a.events)
	mux.HandleFunc("GET /api/v1/history", a.history)
	mux.HandleFunc("GET /api/v1/track", a.track)
	mux.HandleFunc("GET /api/v1/export.csv", a.history)
	mux.Handle("GET /", assets())
	slots := make(chan struct{}, 12)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}
func reply(w http.ResponseWriter, v any, e error) {
	if e != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func (a *app) system(w http.ResponseWriter, r *http.Request) {
	var size int64
	for _, ext := range []string{"", "-wal"} {
		if f, e := os.Stat(a.db.path + ext); e == nil {
			size += f.Size()
		}
	}
	uptime := time.Since(a.start).Seconds()
	t := now()
	reply(w, object{
		"notification_mode":      a.notify.modeName(),
		"delivery":               a.deliveryReport(t),
		"sites_configured":       len(a.inventory.Sites) > 0,
		"can_manage_maintenance": a.admin.authorized(r),
		"now":                    t, "mqtt": a.online.Load(), "connection_errors": a.connectErrors.Load(),
		"mqtt_session_present": a.resumed.Load(), "mqtt_backpressure": a.backpressure.Load(), "write_retrying": a.retrying.Load(),
		"received": a.received.Load(), "messages_per_second": float64(a.received.Load()) / max(1, uptime),
		"stored": a.stored.Load(), "duplicates": a.duplicates.Load(), "expired": a.expired.Load(),
		"conflicts": a.conflicts.Load(), "malformed": a.malformed.Load(), "unsupported": a.unsupported.Load(),
		"missing_source": a.missingSources.Load(), "invalid_source": a.invalidSources.Load(),
		"topic_errors": a.mismatch.Load(), "queue": len(a.queue), "capacity": cap(a.queue),
		"rejected": a.rejected.Load(), "database_bytes": size, "write_failures": a.failures.Load(),
		"uptime_s": int64(uptime),
		"maps":     a.locations,
	}, nil)
}
func query(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]object, error) {
	rows, e := tx.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []object{}
	for rows.Next() {
		values := make([]any, len(cols))
		for i := range values {
			values[i] = new(any)
		}
		if e = rows.Scan(values...); e != nil {
			return nil, e
		}
		m := object{}
		for i, k := range cols {
			v := *values[i].(*any)
			if v != nil && (k == "meta" || k == "status" || k == "data") {
				v = json.RawMessage(str(v))
			}
			m[k] = v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (a *app) nodes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer tx.Rollback()
	list, e := query(ctx, tx, "SELECT * FROM nodes WHERE node>? ORDER BY node LIMIT 100", r.URL.Query().Get("after"))
	if e != nil {
		reply(w, nil, e)
		return
	}
	t := now()
	for _, n := range list {
		if n["source_inferred"] == int64(1) {
			n["legacy_source"] = n["source"]
			n["source"] = ""
		}
		delete(n, "source_inferred")
		m, cut, err := maintenanceAt(ctx, tx, str(n["node"]), t)
		if err != nil {
			reply(w, nil, err)
			return
		}
		n["maintenance"] = m
		latest := map[string]object{}
		n["latest"] = latest
		valid, e := query(ctx, tx, "SELECT field,at FROM last_valid WHERE node=?", n["node"])
		if e != nil {
			reply(w, nil, e)
			return
		}
		last := object{}
		for _, v := range valid {
			last[str(v["field"])] = v["at"]
		}
		n["last_valid"] = last
		if e = a.latestReadings(ctx, tx, n, latest, t); e != nil {
			reply(w, nil, e)
			return
		}
		if latest["ENV"] != nil {
			_, member := a.inventory.find(str(n["node"]))
			if e = a.calibrateLatest(ctx, tx, str(n["node"]), latest["ENV"], max(cut, member.since), last); e != nil {
				reply(w, nil, e)
				return
			}
		}
		if point, ok := a.locations.fixed[str(n["node"])]; ok {
			n["installation"] = point
		}
	}
	reply(w, list, nil)
}
func (a *app) events(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer tx.Rollback()
	rows, e := query(ctx, tx, "SELECT node,at,seen,impacts,vibrations,peak_g FROM readings WHERE impacts>0 OR vibrations>0 ORDER BY at DESC LIMIT 50")
	reply(w, rows, e)
}

var channels = map[string]string{"peak_g": "MOT", "rms_g": "MOT", "roll_deg": "MOT", "pitch_deg": "MOT", "pressure_hpa": "ENV", "light_lux": "ENV", "temperature_c": "ENV", "humidity_percent": "ENV", "rain_raw": "ENV", "soil_raw": "ENV", "latitude_deg": "POS", "longitude_deg": "POS", "altitude_m": "POS", "horizontal_accuracy_m": "POS", "satellites": "POS", "hdop": "POS", "fix_quality": "POS", "battery_pct": "HEALTH"}

type bucket struct {
	Soil        *soilReferences `json:"soil_references,omitempty"`
	LowRange    string          `json:"low_range,omitempty"`
	HighRange   string          `json:"high_range,omitempty"`
	Pairs       []soilPair      `json:"pairs,omitempty"`
	Break       bool            `json:"break,omitempty"`
	Steps       []step          `json:"steps,omitempty"`
	Version     int             `json:"profile_version,omitempty"`
	Outside     bool            `json:"out_of_range,omitempty"`
	LowAt       *int64          `json:"low_at,omitempty"`
	HighAt      *int64          `json:"high_at,omitempty"`
	ImpactAt    *int64          `json:"impact_at,omitempty"`
	VibrationAt *int64          `json:"vibration_at,omitempty"`
	At          int64           `json:"at"`
	End         int64           `json:"end"`
	Low         *float64        `json:"low"`
	High        *float64        `json:"high"`
	Impacts     int64           `json:"impacts"`
	Vibrations  int64           `json:"vibrations"`
	Missing     int             `json:"missing"`
	Suspect     int             `json:"suspect"`
}

func (a *app) history(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	node, field := q.Get("node"), q.Get("field")
	from, e1 := strconv.ParseInt(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseInt(q.Get("to"), 10, 64)
	sensor := derivedFields[field]
	inclination := field == "inclination_deg" && !strings.HasSuffix(r.URL.Path, ".csv")
	if !nodeID.MatchString(node) || (channels[field] == "" && sensor == "" && !inclination) || e1 != nil || e2 != nil || from < 0 || to <= from || to-from > 7*day {
		http.Error(w, "invalid node, field or range", 400)
		return
	}
	if strings.HasSuffix(r.URL.Path, ".csv") {
		if sensor != "" {
			a.export(w, r, node, sensor+"_raw", from, to)
			return
		}
		a.export(w, r, node, field, from, to)
		return
	}
	width := (to - from + 499) / 500
	if q.Has("width") {
		v, e := strconv.ParseInt(q.Get("width"), 10, 64)
		if e != nil || v < width || v > 7*day {
			http.Error(w, "invalid width", 400)
			return
		}
		width = v
	}
	if inclination {
		data, err := a.inclinationHistory(r.Context(), node, from, to, width)
		reply(w, data, err)
		return
	}
	if sensor == "soil" || field == "soil_raw" && q.Get("pairs") == "1" {
		data, err := a.soilHistory(r.Context(), node, field, from, to, width, q.Get("pairs") == "1")
		reply(w, data, err)
		return
	}
	if sensor != "" {
		data, err := a.plateHistory(r.Context(), node, from, to, width)
		reply(w, data, err)
		return
	}
	// A bounded series of index range seeks avoids sorting a week of data
	// and transferring every observation through database/sql.
	tx, e := a.db.reader.BeginTx(r.Context(), nil)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer tx.Rollback()
	column := channelColumn(field)
	where := " FROM readings WHERE node=? AND kind=? AND at>=? AND at<?" + fieldFilter(field)
	if channels[field] == "POS" {
		where += " AND suspect=0 AND repeated=0"
	}
	stmt, e := tx.PrepareContext(r.Context(), "SELECT max(at),min("+column+"),max("+column+"),sum(impacts),sum(vibrations),count(*)-count("+column+"),sum(suspect)"+where+" HAVING count(*)>0")
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer stmt.Close()
	var times *sql.Stmt
	if q.Get("times") == "1" {
		// Match the extrema in the same read snapshot. Bucket end may be
		// an invalid sample, or minutes after the actual maximum.
		times, e = tx.PrepareContext(r.Context(), "SELECT min(at) FILTER(WHERE "+column+"=?),min(at) FILTER(WHERE "+column+"=?),min(at) FILTER(WHERE impacts>0),min(at) FILTER(WHERE vibrations>0)"+where)
		if e != nil {
			reply(w, nil, e)
			return
		}
		defer times.Close()
	}
	data := []bucket{}
	for start := from / width * width; start < to; {
		end := to
		if to-start > width {
			end = start + width
		}
		b := bucket{At: start}
		e = stmt.QueryRowContext(r.Context(), node, channels[field], max(from, start), end).Scan(&b.End, &b.Low, &b.High, &b.Impacts, &b.Vibrations, &b.Missing, &b.Suspect)
		if e == nil {
			if times != nil {
				e = times.QueryRowContext(r.Context(), b.Low, b.High, node, channels[field], max(from, start), end).Scan(&b.LowAt, &b.HighAt, &b.ImpactAt, &b.VibrationAt)
				if e != nil {
					reply(w, nil, e)
					return
				}
			}
			data = append(data, b)
		} else if e != sql.ErrNoRows {
			reply(w, nil, e)
			return
		}
		start = end
	}
	reply(w, data, nil)
}
func (a *app) export(w http.ResponseWriter, r *http.Request, node, field string, from, to int64) {
	tx, e := a.db.reader.BeginTx(r.Context(), nil)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer tx.Rollback()
	filter := " FROM readings WHERE node=? AND kind=? AND at>=? AND at<?" + fieldFilter(field) + " ORDER BY at"
	argsQuery := []any{node, channels[field], from, to}
	var oversized bool
	e = tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1"+filter+" LIMIT 1 OFFSET 650000)", argsQuery...).Scan(&oversized)
	if e != nil {
		reply(w, nil, e)
		return
	}
	if oversized {
		http.Error(w, "select a shorter range", 413)
		return
	}
	header := []string{"at_ms", "source_utc", "basis", "seen_ms", "session", "gateway", "sequence", "record", "uptime_ms", "suspect", field, "impacts", "vibrations"}
	var d *evaluator
	sensor := strings.TrimSuffix(field, "_raw")
	order := ""
	if derivedNames[sensor] != "" && len(a.profiles[node][sensor]) > 0 {
		if r.URL.Query().Get("field") == derivedNames[sensor] {
			header[10] = sensor + "_raw_adc_counts"
		}
		d, e = a.prepareCalibration(r.Context(), tx, node, sensor, from)
		if e != nil {
			reply(w, nil, e)
			return
		}
		header = append(header, derivedNames[sensor], "profile_version", "provisional", "out_of_range", "repeated")
		order = ",extended,id"
	}
	extraColumns := ""
	count := 13
	var soilWindowFilter soilFilter
	var obs soilReading
	if field == "soil_raw" {
		soilWindowFilter = a.intervals[node].soilFilter(false, 0)
		if e = a.soilRows(r.Context(), tx, node, &soilWindowFilter, from, from, nil); e != nil {
			reply(w, nil, e)
			return
		}
		if d == nil {
			header = append(header, "repeated")
		}
		header = append(header, "soil_filtered")
		extraColumns = ",coalesce(extended,tick,at),coalesce(CAST((data->>'soil_raw_age_s')*1000 AS INTEGER),0),coalesce(mode,'')"
		order = ",extended,id"
	}
	if channels[field] == "POS" {
		count += 3
		header = append(header, "fix_at", "fix_time_source", "fix_age_s", "repeated")
		extraColumns = ",data->>'fix_at',data->>'fix_time_source',data->>'fix_age_s'"
		order = ",id"
	}
	rows, e := tx.QueryContext(r.Context(), "SELECT at,stamp,basis,seen,session,gateway,seq,record,tick,suspect,"+channelColumn(field)+",impacts,vibrations"+extraColumns+",repeated"+filter+order, argsQuery...)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=history.csv")
	out := csv.NewWriter(w)
	out.Write(header)
	vals := make([]any, count)
	args := make([]any, count)
	for i := range vals {
		args[i] = &vals[i]
	}
	var repeat bool
	if field == "soil_raw" {
		args = append(args, &obs.tick, &obs.age, &obs.mode)
	}
	args = append(args, &repeat)
	row := make([]string, count, len(header))
	for rows.Next() {
		if rows.Scan(args...) != nil {
			panic(http.ErrAbortHandler)
		}
		clear(row)
		for i, v := range vals {
			if v != nil {
				row[i] = fmt.Sprint(v)
				if _, ok := v.(string); ok && strings.ContainsAny(row[i][:min(1, len(row[i]))], "=+-@\t\r\n") {
					row[i] = "'" + row[i]
				}
			}
		}
		record := row
		if channels[field] == "POS" {
			record = append(record, strconv.FormatBool(repeat))
		}
		eligible := !repeat && row[9] == "0"
		var input *int
		if eligible && (d != nil || field == "soil_raw") {
			if x, ok := vals[10].(int64); ok {
				v := int(x)
				input = &v
			}
			if field == "soil_raw" {
				obs.at, obs.seen, obs.session, obs.gateway, obs.raw = vals[0].(int64), vals[3].(int64), str(vals[4]), str(vals[5]), input
				input = soilWindowFilter.observe(obs, a.profiles.At(node, "soil", obs.at)).Filtered
			}
		}
		if d != nil {
			extra := []string{"", "", "", "", strconv.FormatBool(repeat)}
			if eligible {
				v := d.observe(vals[0].(int64), input)
				if v.Profile != nil {
					extra[1] = strconv.Itoa(v.Profile.Version)
					extra[2] = strconv.FormatBool(*v.Profile.Provisional)
					if input != nil {
						extra[3] = strconv.FormatBool(v.Outside)
					}
					if v.Value != nil {
						extra[0] = fmt.Sprint(v.Value)
					}
				}
			}
			record = append(record, extra...)
		}
		if field == "soil_raw" {
			if d == nil {
				record = append(record, strconv.FormatBool(repeat))
			}
			filtered := ""
			if input != nil {
				filtered = strconv.Itoa(*input)
			}
			record = append(record, filtered)
		}
		if out.Write(record) != nil {
			return
		}
	}
	if rows.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	out.Flush()
}

func (a *app) latestReadings(ctx context.Context, tx *sql.Tx, n object, latest map[string]object, t int64) error {
	return a.readingsAt(ctx, tx, n, latest, t, allCommitted)
}

func (a *app) readingsAt(ctx context.Context, tx *sql.Tx, n object, latest map[string]object, t, cutoff int64) error {
	for _, k := range []string{"HB", "HEALTH", "MOT", "ENV", "POS"} {
		rows, e := query(ctx, tx, `SELECT at,seen,stamp,basis,session,gateway,mode,seq,record,tick,data,impacts,vibrations FROM readings
 WHERE node=? AND kind=? AND suspect=0 AND repeated=0 AND at<=? AND seen<=? ORDER BY at DESC, extended DESC, id DESC LIMIT 1`, n["node"], k, cutoff, cutoff)
		if e != nil {
			return e
		}
		if len(rows) > 0 {
			latest[k] = rows[0]
		}
	}
	node := str(n["node"])
	c := a.intervals[node]
	if r := latest["ENV"]; r != nil {
		if e := environmentFields(ctx, tx, node, r, t-c.limit("ENV"), cutoff); e != nil {
			return e
		}
	}
	applyFreshness(n, latest, t, c)
	if p := latest["POS"]; p != nil && p["stale"] == false {
		var lost bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readings
			WHERE node=? AND at BETWEEN ? AND ? AND seen<=? AND session=? AND `+positionLoss+`)`,
			node, p["at"], t, cutoff, p["session"]).Scan(&lost)
		if err != nil {
			return err
		}
		p["stale"] = lost
	}
	return nil
}

// Only allowlisted channels reach the query builders. Read the optional
// GPS fields from stored JSON so existing databases need no migration.
func channelColumn(field string) string {
	switch field {
	case "hdop", "satellites", "fix_quality":
		return "json_extract(data,'$." + field + "')"
	}
	return field
}

// An omitted environmental field is unrelated to this series.
// An explicit null is a missing measurement.
func fieldFilter(field string) string {
	if channels[field] == "ENV" {
		return " AND json_type(data,'$." + field + "') IS NOT NULL"
	}
	return ""
}
