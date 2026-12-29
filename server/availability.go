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

func (s siteSummary) qualityReasons() []string {
	var reasons []string
	if s.MissingMovement {
		reasons = append(reasons, "site:missing_movement")
	}
	if s.MissingEnvironment {
		reasons = append(reasons, "site:missing_environment")
	}
	if s.partial {
		reasons = append(reasons, "site:partial_measurements")
	}
	if s.Reporting < s.Eligible {
		reasons = append(reasons, "site:incomplete_reporting")
	}
	if s.Disconnected > 0 {
		reasons = append(reasons, "site:disconnected")
	}
	if s.Maintenance > 0 {
		reasons = append(reasons, "site:maintenance")
	}
	return reasons
}

// Read administrative, connectivity and feature state from one snapshot.
// Counts use diagnostic reporting. Current measurements have their own clocks.
func (a *app) assessMember(ctx context.Context, tx *sql.Tx, id string, n member, t int64, s *siteSummary, score *saiNode) (report object, err error) {
	rows, e := query(ctx, tx, `SELECT node,site,CASE WHEN meta_seen>?1 THEN NULL ELSE meta END AS meta,
		CASE WHEN status_seen>?1 THEN NULL ELSE status END AS status,
		CASE WHEN last_seen<=?1 THEN last_seen END AS last_seen,
		CASE WHEN meta_seen<=?1 THEN meta_seen END AS meta_seen,
		CASE WHEN status_seen<=?1 THEN status_seen END AS status_seen FROM nodes WHERE node=?2`, t, n.ID)
	if e != nil {
		return nil, e
	}
	station := object{"node": n.ID}
	if len(rows) > 0 {
		station = rows[0]
	}
	var meta publisherInfo
	if raw, ok := station["meta"].(json.RawMessage); ok {
		json.Unmarshal(raw, &meta)
	}
	latest := map[string]object{}
	if e = a.readingsAt(ctx, tx, station, latest, t, t); e != nil {
		return nil, e
	}
	if station["state"] == "Unknown" && len(latest) > 0 {
		station["state"] = "Unverified"
	}
	// A quiet sensor remains expected while other channels keep publishing.
	valid, e := query(ctx, tx, `SELECT field,at FROM last_valid WHERE node=? AND at<=? AND field IN
		('roll_deg','pitch_deg','peak_g','rms_g','rain_raw','soil_raw')`, n.ID, t)
	if e != nil {
		return nil, e
	}
	observed := map[string]int64{}
	for _, v := range valid {
		observed[str(v["field"])] = v["at"].(int64)
	}
	// Preserve undiscovered stationary members in the reporting denominator.
	// Once data arrives, missing capabilities need evidence from that channel.
	pending := len(meta.Capabilities) == 0 && len(latest) == 0
	fields, _ := latest["ENV"]["fields"].(fieldSet)
	supported := func(cap, field string) bool {
		if enabled, known := meta.Capabilities[cap]; known {
			return enabled
		}
		if field == "MOT" {
			return pending || latest["MOT"] != nil
		}
		_, present := fields[field]
		return pending || present || observed[field] != 0
	}
	motionCap := n.Role == "stationary" && supported("accelerometer", "MOT")
	sensors := map[string]string{"soil": "soil_moisture", "rain": "surface_wetness"}
	expected := map[string]bool{}
	for key, cap := range sensors {
		if supported(cap, key+"_raw") && a.profiles.At(n.ID, key, t) != nil {
			expected[key] = true
		}
	}
	s.expectsMotion = s.expectsMotion || motionCap
	s.expectsEnv = s.expectsEnv || len(expected) > 0
	active, cut, e := maintenanceThrough(ctx, tx, n.ID, t, t)
	if e != nil {
		return nil, e
	}
	conn := str(station["state"])
	// Calibration also establishes an expected environmental channel
	// before the first observation, unless the publisher disables it.
	configured := func(sensor string) bool {
		enabled, known := meta.Capabilities[sensors[sensor]]
		return (!known || enabled) && a.profiles.At(n.ID, sensor, t) != nil
	}
	defer func() {
		score.since = n.since
		score.expectsMotion = motionCap
		score.expectsSoil = configured("soil")
		score.expectsRain = configured("rain")
		if err == nil {
			// Use the same snapshot and the completed per-member features,
			// including for early returns during maintenance or disconnection.
			report["connectivity"] = conn
			report["preflight"] = a.memberCheck(id, t, len(rows) > 0, station, meta, latest, report, *score)
		}
	}()
	*score = a.scoring.node(n, conn, "unsupported")
	if active != nil {
		*score = a.scoring.node(n, conn, "maintenance")
		s.Maintenance++
		delete(a.envCache, n.ID)
		m := object{"state": "maintenance"}
		if motionCap {
			ref, err := referenceAt(tx, id, n, t)
			if err != nil {
				return nil, err
			}
			m["reference"] = ref
		}
		return object{"eligible": false, "contributing": false, "maintenance": active, "movement": m}, nil
	}
	n.since = max(n.since, cut)
	m := object{"state": "unsupported"}
	if motionCap {
		m, e = a.movement(ctx, tx, id, n, t, latest, score)
		if e != nil {
			return nil, e
		}
		if latest["MOT"] == nil {
			m["state"] = "no_readings"
			if meta.Capabilities["accelerometer"] {
				// Explicit capability may arrive before the first sample.
				m["reference"], e = referenceAt(tx, id, n, t)
				if e != nil {
					return nil, e
				}
			}
		}
	} else if n.Role == "portable" {
		m["state"] = "portable"
	}
	var env object
	if len(expected) > 0 {
		env, e = a.environment(ctx, tx, n, latest["ENV"], t)
		if e != nil {
			return nil, e
		}
		for key := range sensors {
			if !expected[key] {
				delete(env, key)
			}
		}
		if expected["soil"] && env["soil"] == nil {
			if env == nil {
				env = object{}
			}
			state := "insufficient"
			if observed["soil_raw"] != 0 {
				state = "stale"
			}
			env["soil"] = object{"state": state, "profile": a.profiles.At(n.ID, "soil", t)}
		}
	}
	stationary := motionCap && m["state"] != "portable"
	if conn == "Disconnected" {
		*score = a.scoring.node(n, conn, "disconnected")
	} else {
		switch state := str(m["state"]); state {
		case "unsupported", "portable", "no_readings", "stale", "awaiting_measurement":
			for _, key := range []string{"T", "D", "V"} {
				score.Features[key] = a.scoring.missing(key, state)
			}
		}
		if e = a.scoreEnvironment(ctx, tx, score, n, t, latest["ENV"], supported("soil_moisture", "soil_raw"), supported("surface_wetness", "rain_raw")); e != nil {
			return nil, e
		}
	}
	eligible := stationary || len(expected) > 0
	result := object{"movement": m, "environment": env, "eligible": eligible, "connectivity": station["state"], "contributing": false}
	if !eligible {
		return result, nil
	}
	s.Eligible++
	for key, at := range observed {
		eligibleField := stationary && channels[key] == "MOT" ||
			key == "rain_raw" && expected["rain"] || key == "soil_raw" && expected["soil"]
		if eligibleField && at >= n.since && at <= t {
			s.LastValid = max(s.LastValid, at)
		}
	}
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
	if available < len(expected) {
		s.partial = true
	}
	return result, nil
}
