package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

type siteSummary struct {
	State              string `json:"state"`
	Eligible           int    `json:"eligible"`
	Reporting          int    `json:"reporting"`
	Maintenance        int    `json:"maintenance"`
	Disconnected       int    `json:"disconnected"`
	LastValid          int64  `json:"last_valid_at,omitempty"`
	MissingMovement    bool   `json:"missing_movement"`
	MissingEnvironment bool   `json:"missing_environment"`

	expectsMotion, expectsEnv, hasMotion, hasEnv, partial bool
}

func (s *siteSummary) finish(total int) {
	s.MissingMovement = s.expectsMotion && !s.hasMotion
	s.MissingEnvironment = s.expectsEnv && !s.hasEnv
	switch {
	case s.Maintenance == total:
		s.State = "paused"
	case !s.hasMotion && !s.hasEnv:
		s.State = "unavailable"
	case s.MissingEnvironment || s.MissingMovement || s.partial || s.Reporting < s.Eligible:
		s.State = "degraded"
	default:
		s.State = "available"
	}
}

// Read administrative, connectivity and feature state from one snapshot.
// Counts use diagnostic reporting. Current measurements have their own clocks.
func (a *app) assessMember(ctx context.Context, tx *sql.Tx, id string, n member, t int64, s *siteSummary) (object, error) {
	rows, e := query(ctx, tx, "SELECT node,source,meta,status,last_seen FROM nodes WHERE node=?", n.ID)
	if e != nil {
		return nil, e
	}
	station := object{"node": n.ID}
	if len(rows) > 0 {
		station = rows[0]
	}
	var meta struct{ Capabilities map[string]bool }
	if raw, ok := station["meta"].(json.RawMessage); ok {
		json.Unmarshal(raw, &meta)
	}
	supported := func(k string) bool { ok, known := meta.Capabilities[k]; return !known || ok }
	motionCap := n.Role == "stationary" && supported("accelerometer")
	channels := map[string]string{"soil": "soil_moisture", "rain": "surface_wetness"}
	expected := 0
	for key, cap := range channels {
		if station["source"] != "ios" && supported(cap) && a.profiles.At(n.ID, key, t) != nil {
			expected++
		}
	}
	s.expectsMotion = s.expectsMotion || motionCap
	s.expectsEnv = s.expectsEnv || expected > 0
	active, cut, e := maintenanceAt(ctx, tx, n.ID, t)
	if e != nil {
		return nil, e
	}
	if active != nil {
		s.Maintenance++
		delete(a.envCache, n.ID)
		m := object{"state": "maintenance"}
		if motionCap {
			ref, err := currentReference(tx, id, n)
			if err != nil {
				return nil, err
			}
			m["reference"] = ref
		}
		return object{"eligible": false, "contributing": false, "maintenance": active, "movement": m}, nil
	}
	n.since = max(n.since, cut)
	latest := map[string]object{}
	if e = a.latestReadings(ctx, tx, station, latest, t); e != nil {
		return nil, e
	}
	m := object{"state": "unsupported"}
	if motionCap {
		m, e = a.movement(ctx, tx, id, n, t, latest)
		if e != nil {
			return nil, e
		}
		if latest["MOT"] == nil {
			m["state"] = "no_readings"
		}
	} else if n.Role == "portable" {
		m["state"] = "portable"
	}
	var env object
	if expected > 0 {
		env, e = a.environment(ctx, tx, n, latest["ENV"])
		if e != nil {
			return nil, e
		}
		for key, cap := range channels {
			if !supported(cap) {
				delete(env, key)
			}
		}
	}
	stationary := motionCap && m["state"] != "portable"
	eligible := stationary || expected > 0
	result := object{"movement": m, "environment": env, "eligible": eligible, "connectivity": station["state"], "contributing": false}
	if !eligible {
		return result, nil
	}
	s.Eligible++
	var last int64
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(max(at),0) FROM last_valid WHERE node=? AND at BETWEEN ? AND ? AND
 ((? AND field IN ('roll_deg','pitch_deg','peak_g','rms_g')) OR (? AND field IN ('rain_raw','soil_raw')))`, n.ID, n.since, t, stationary, expected > 0).Scan(&last); e != nil {
		return nil, e
	}
	s.LastValid = max(s.LastValid, last)
	if station["state"] == "Disconnected" {
		s.Disconnected++
		return result, nil
	}
	if station["state"] == "Reporting" {
		s.Reporting++
	}
	hasMotion := false
	if stationary {
		short, _ := m["short"].(object)
		hasMotion = m["inclination_deg"] != nil || short["peak_g"] != nil || m["active"] == true
		s.hasMotion = s.hasMotion || hasMotion
		if m["inclination_deg"] == nil || short["trend_deg_min"] == nil {
			s.partial = true
		}
	}
	available := 0
	for _, sensor := range env {
		if v, ok := sensor.(object); ok && v["state"] == "available" {
			available++
		}
	}
	s.hasEnv = s.hasEnv || available > 0
	result["contributing"] = hasMotion || available > 0
	if available < expected {
		s.partial = true
	}
	return result, nil
}
