package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
)

type vector [3]float64

const rad = math.Pi / 180

func up(roll, pitch float64) vector {
	r, p := roll*rad, pitch*rad
	return vector{-math.Sin(p), math.Sin(r) * math.Cos(p), math.Cos(r) * math.Cos(p)}
}
func (v vector) angle(w vector) float64 {
	dot := v[0]*w[0] + v[1]*w[1] + v[2]*w[2]
	return math.Acos(max(-1, min(1, dot))) / rad
}

type reference struct {
	Revision int      `json:"revision"`
	Start    int64    `json:"established_at"`
	Roll     float64  `json:"roll_deg"`
	Pitch    float64  `json:"pitch_deg"`
	Session  string   `json:"session"`
	Gateway  string   `json:"gateway_session,omitempty"`
	First    int64    `json:"first_at"`
	Last     int64    `json:"last_at"`
	Samples  int      `json:"samples"`
	Coverage float64  `json:"coverage"`
	Spread   float64  `json:"spread_deg"`
	Peak     float64  `json:"max_peak_g"`
	RMS      float64  `json:"max_rms_g"`
	Limits   settings `json:"limits"`
}

func currentReference(tx *sql.Tx, id string, n member) (*reference, error) {
	return referenceAt(tx, id, n, allCommitted)
}
func referenceAt(tx *sql.Tx, id string, n member, t int64) (*reference, error) {
	var b reference
	var data string
	var rev int
	e := tx.QueryRow("SELECT revision,reference FROM baselines WHERE node=? AND site=? AND installation=? AND start<=? AND (stop IS NULL OR stop>?) ORDER BY start DESC,revision DESC LIMIT 1", n.ID, id, n.Installation, t, t).Scan(&rev, &data)
	if e == sql.ErrNoRows {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	e = json.Unmarshal([]byte(data), &b)
	b.Revision = rev
	return &b, e
}
func acquire(points []motionPoint, t int64, s settings) (*reference, error) {
	from := t - s.Baseline*1000
	b := &reference{Start: t, Limits: s}
	var sum vector
	var covered int64
	for _, p := range points {
		if p.at <= from {
			continue
		}
		if p.quality(s) != "available" || abs(p.at-p.seen) > 5000 || p.impacts+p.starts > 0 {
			return nil, errors.New("invalid, delayed, portable or disturbed motion")
		}
		if b.Samples == 0 {
			b.First = p.at
			b.Session = p.session
			b.Gateway = p.gateway
		} else if b.Session != p.session || b.Gateway != p.gateway {
			return nil, errors.New("session change")
		}
		covered += min(1000, p.at-max(from, b.Last))
		b.Last = p.at
		b.Samples++
		b.Peak = max(b.Peak, p.peak)
		b.RMS = max(b.RMS, p.rms)
		for i, x := range p.vector() {
			sum[i] += x
		}
	}
	b.Coverage = float64(covered) / float64(t-from)
	if b.Samples < 2 || t-b.Last > 5000 || b.Coverage < s.Coverage {
		return nil, errors.New("insufficient fresh baseline coverage")
	}
	b.Roll = math.Atan2(sum[1], sum[2]) / rad
	b.Pitch = math.Atan2(-sum[0], math.Hypot(sum[1], sum[2])) / rad
	v := up(b.Roll, b.Pitch)
	for _, p := range points {
		if p.at > from {
			b.Spread = max(b.Spread, v.angle(p.vector()))
		}
	}
	if b.Spread > s.Spread {
		return nil, errors.New("unstable orientation")
	}
	return b, nil
}
func (a *app) baselineCommand(args []string, t int64) (any, error) {
	if len(args) != 3 || args[0] != "baseline" || !nodeID.MatchString(args[2]) {
		return nil, errors.New("usage: slopewatch baseline set|show|reset NODE")
	}
	node := args[2]
	id, n := a.inventory.find(node)
	if id == "" {
		return nil, errors.New("unknown node in SW_SITES")
	}
	ctx := context.Background()
	tx, e := a.db.writer.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	switch args[1] {
	case "show":
		return currentReference(tx, id, n)
	case "reset", "set":
	default:
		return nil, errors.New("expected set, show or reset")
	}
	// Take the writer lock before reading the acquisition snapshot. Any failure rolls back the close.
	if _, e = tx.Exec("INSERT OR IGNORE INTO deployments(node,site,role,installation,since) VALUES(?,?,?,?,0)", node, id, n.Role, n.Installation); e != nil {
		return nil, e
	}
	var cutoff int64
	e = tx.QueryRow("SELECT max(since,reset_at) FROM deployments WHERE node=? AND site=? AND installation=? AND role=?", node, id, n.Installation, n.Role).Scan(&cutoff)
	if e == sql.ErrNoRows {
		return nil, errors.New("restart the service with the matching site configuration first")
	}
	if e != nil {
		return nil, e
	}
	if _, e = tx.Exec("UPDATE baselines SET stop=? WHERE node=? AND stop IS NULL", t, node); e != nil {
		return nil, e
	}
	if args[1] == "reset" {
		if _, e = tx.Exec("UPDATE deployments SET reset_at=? WHERE node=?", t, node); e != nil {
			return nil, e
		}
		return object{"reset": node}, tx.Commit()
	}
	s := a.inventory.Settings
	from := t - s.Baseline*1000
	if from < cutoff {
		return nil, errors.New("wait for a full acquisition period after reset or deployment change")
	}
	moved, e := portable(ctx, tx, node, from, t)
	if e != nil {
		return nil, e
	}
	if n.Role != "stationary" || moved {
		return nil, errors.New("stationary installation required")
	}
	latest := map[string]object{}
	if e = a.latestReadings(ctx, tx, object{"node": node}, latest, t); e != nil {
		return nil, e
	}
	if latest["MOT"]["stale"] != false {
		return nil, errors.New("missing or stale motion")
	}
	var points []motionPoint
	e = eachMotion(ctx, tx, node, from, t+1, func(p motionPoint) { points = append(points, p) })
	if e != nil {
		return nil, e
	}
	b, e := acquire(points, t, s)
	if e != nil {
		return nil, e
	}
	data, e := json.Marshal(b)
	if e != nil {
		return nil, e
	}
	res, e := tx.Exec("INSERT INTO baselines(node,site,installation,start,reference) VALUES(?,?,?,?,?)", node, id, n.Installation, t, string(data))
	if e != nil {
		return nil, e
	}
	rev, e := res.LastInsertId()
	if e != nil {
		return nil, e
	}
	b.Revision = int(rev)
	return b, tx.Commit()
}
