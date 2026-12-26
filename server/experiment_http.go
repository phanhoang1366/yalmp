package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
)

func (a *app) experimentTemplates(w http.ResponseWriter, r *http.Request) {
	reply(w, object{"templates": templates(), "can_record": a.admin.authorized(r)}, nil)
}

func (a *app) writeExperiment(w http.ResponseWriter, r *http.Request) {
	t := now()
	if !a.admin.allowsWrite(r, "experiment") {
		http.Error(w, "forbidden", 403)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "expected JSON", 415)
		return
	}
	var id int64
	if param := r.PathValue("id"); param != "" {
		var err error
		id, err = strconv.ParseInt(param, 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "invalid experiment", 400)
			return
		}
	}
	var in experimentRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid experiment request", 400)
		return
	}
	receipt, err := a.recordExperiment(r.Context(), id, in, t)
	switch err {
	case sql.ErrNoRows:
		http.Error(w, "unknown experiment", 404)
	case wrongStep, runningExperiment:
		http.Error(w, err.Error(), 409)
	case badExperiment:
		http.Error(w, err.Error(), 400)
	default:
		reply(w, receipt, err)
	}
}

func experimentPage(r *http.Request) (before int64, limit int, ok bool) {
	q := r.URL.Query()
	before, limit = math.MaxInt64, 30
	var err error
	if q.Has("before") {
		before, err = strconv.ParseInt(q.Get("before"), 10, 64)
	}
	if err == nil && q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	return before, limit, err == nil && before > 0 && limit >= 1 && limit <= 100
}

func (a *app) listExperiments(w http.ResponseWriter, r *http.Request) {
	before, limit, ok := experimentPage(r)
	site := r.URL.Query().Get("site")
	if !ok || site != "" && !nodeID.MatchString(site) {
		http.Error(w, "invalid site or page", 400)
		return
	}
	query := "SELECT " + runColumns + " FROM experiments WHERE id<?"
	args := []any{before}
	if site != "" {
		query += " AND site=?"
		args = append(args, site)
	}
	rows, err := a.db.reader.QueryContext(r.Context(), query+" ORDER BY id DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer rows.Close()
	list := []experimentSummary{}
	var cursor *int64
	for rows.Next() {
		if len(list) == limit {
			cursor = &list[limit-1].ID
			break
		}
		var x experimentSummary
		if err = rows.Scan(x.fields()...); err != nil {
			reply(w, nil, err)
			return
		}
		list = append(list, x)
	}
	err = rows.Err()
	rows.Close()
	var running *int64
	if err == nil && site != "" {
		err = a.db.reader.QueryRowContext(r.Context(), "SELECT id FROM experiments WHERE site=? AND status='running'", site).Scan(&running)
		if err == sql.ErrNoRows {
			err = nil
		}
	}
	reply(w, object{"experiments": list, "next_before": cursor, "running_id": running}, err)
}

type recordedAction struct {
	Revision int   `json:"revision"`
	At       int64 `json:"at"`
	experimentAction
}

func (a *app) readExperiment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	before, limit, ok := experimentPage(r)
	if !ok || err != nil || id < 1 {
		http.Error(w, "invalid experiment or page", 400)
		return
	}
	ctx := r.Context()
	tx, err := a.db.reader.BeginTx(ctx, nil)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer tx.Rollback()
	x, err := getExperiment(ctx, tx, id)
	if err == sql.ErrNoRows {
		http.Error(w, "unknown experiment", 404)
		return
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	rows, err := tx.QueryContext(ctx, `SELECT revision,at,detail FROM experiment_events WHERE experiment=? AND revision<? ORDER BY revision DESC LIMIT ?`, id, before, limit+1)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer rows.Close()
	events := []recordedAction{}
	var cursor *int
	for rows.Next() {
		if len(events) == limit {
			cursor = &events[limit-1].Revision
			break
		}
		var e recordedAction
		var data string
		if err = rows.Scan(&e.Revision, &e.At, &data); err == nil {
			err = json.Unmarshal([]byte(data), &e.experimentAction)
		}
		if err != nil {
			reply(w, nil, err)
			return
		}
		events = append(events, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		reply(w, nil, err)
		return
	}
	t := now()
	history, err := a.experimentHistory(ctx, tx, x, t)
	tx.Rollback()
	reply(w, object{"experiment": x, "events": events, "next_before": cursor, "history": history, "now": t, "can_record": a.admin.authorized(r)}, err)
}
