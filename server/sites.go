package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
)

type settings struct {
	Baseline int64   `json:"baseline_s"`
	Coverage float64 `json:"baseline_coverage"`
	RMS      float64 `json:"max_rms_g"`
	Peak     float64 `json:"max_peak_g"`
	Spread   float64 `json:"max_spread_deg"`
	Band     float64 `json:"return_band_deg"`
	Recent   int64   `json:"recent_s"`
	Short    int64   `json:"short_s"`
	Long     int64   `json:"long_s"`
	Events   int64   `json:"events_s"`
	Minimum  float64 `json:"feature_coverage"`
}
type member struct {
	since        int64
	ID           string `json:"id"`
	Role         string `json:"role"`
	Installation string `json:"installation"`
}
type site struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Nodes []member `json:"nodes"`
}
type inventory struct {
	Settings settings `json:"settings"`
	Sites    []site   `json:"sites"`
}

func loadSites(path string) (inventory, error) {
	c := inventory{Settings: settings{Baseline: 120, Coverage: .95, RMS: .015, Peak: .05, Spread: .5, Band: .5, Recent: 10, Short: 60, Long: 600, Events: 300, Minimum: .8}}
	if path == "" {
		c.Sites = []site{}
		return c, nil
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&c); e != nil {
		return c, e
	}
	s := c.Settings
	if d.Decode(new(any)) != io.EOF || c.Sites == nil ||
		s.Baseline < 5 || s.Baseline > 3600 || s.Coverage <= 0 || s.Coverage > 1 ||
		s.Minimum <= 0 || s.Minimum > 1 || s.RMS <= 0 || s.Peak <= 0 ||
		s.Spread <= 0 || s.Spread > 180 || s.Band <= 0 || s.Band > 180 ||
		s.Recent < 2 || s.Short < s.Recent || s.Long < s.Short || s.Long > 3600 || s.Events < 2 || s.Events > 3600 {
		return c, errors.New("invalid sites or assessment settings")
	}
	ids, nodes := map[string]bool{}, map[string]bool{}
	for _, v := range c.Sites {
		if !nodeID.MatchString(v.ID) || ids[v.ID] || strings.TrimSpace(v.Name) == "" || len(v.Nodes) == 0 {
			return c, errors.New("invalid or duplicate site")
		}
		ids[v.ID] = true
		for _, n := range v.Nodes {
			if !nodeID.MatchString(n.ID) || nodes[n.ID] || n.Role != "stationary" && n.Role != "portable" || n.Installation != "" && !nodeID.MatchString(n.Installation) {
				return c, errors.New("invalid or duplicate site member")
			}
			nodes[n.ID] = true
		}
	}
	return c, nil
}
func (c inventory) find(node string) (string, member) {
	for _, v := range c.Sites {
		for _, n := range v.Nodes {
			if n.ID == node {
				return v.ID, n
			}
		}
	}
	return "", member{}
}
func (a *app) reconcile(t int64) error {
	tx, e := a.db.writer.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := query(context.Background(), tx, "SELECT node,site,role,installation FROM deployments")
	if e != nil {
		return e
	}
	for _, r := range rows {
		id, n := a.inventory.find(r["node"].(string))
		if id != r["site"] || n.Role != r["role"] || n.Installation != r["installation"] {
			if _, e = tx.Exec("UPDATE deployments SET site=?,role=?,installation=?,since=? WHERE node=?", id, n.Role, n.Installation, t, r["node"]); e != nil {
				return e
			}
			if _, e = tx.Exec("UPDATE baselines SET stop=? WHERE node=? AND stop IS NULL", t, r["node"]); e != nil {
				return e
			}
		}
	}
	for _, v := range a.inventory.Sites {
		for i := range v.Nodes {
			n := &v.Nodes[i]
			if _, e = tx.Exec("INSERT OR IGNORE INTO deployments(node,site,role,installation,since) VALUES(?,?,?,?,0)", n.ID, v.ID, n.Role, n.Installation); e != nil {
				return e
			}
			if e = tx.QueryRow("SELECT since FROM deployments WHERE node=?", n.ID).Scan(&n.since); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func portable(ctx context.Context, tx *sql.Tx, node string, from, t int64) (bool, error) {
	var yes bool
	e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readings WHERE node=? AND mode='portable' AND suspect=0 AND at BETWEEN ? AND ?)`, node, from, t).Scan(&yes)
	return yes, e
}
func (a *app) sites(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.assessMu.Lock()
	defer a.assessMu.Unlock()
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer tx.Rollback()
	t := now()
	results := map[string]object{}
	for _, v := range a.inventory.Sites {
		for _, n := range v.Nodes {
			latest := map[string]object{}
			if e = a.latestReadings(ctx, tx, object{"node": n.ID}, latest, t); e != nil {
				reply(w, nil, e)
				return
			}
			m, e := a.movement(ctx, tx, v.ID, n, t, latest)
			if e != nil {
				reply(w, nil, e)
				return
			}
			env, e := a.environment(ctx, tx, n, latest["ENV"])
			if e != nil {
				reply(w, nil, e)
				return
			}
			results[n.ID] = object{"movement": m, "environment": env}
		}
	}
	reply(w, object{"at": t, "sites": a.inventory.Sites, "settings": a.inventory.Settings, "assessments": results}, nil)
}
