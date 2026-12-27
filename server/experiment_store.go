package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slopewatch/internal/calibration"
	"strings"
)

type experimentContext struct {
	Retained       *bool         `json:"retained_at_start,omitempty"`
	SiteName       string        `json:"site_name"`
	Zone           string        `json:"timezone,omitempty"`
	Scoring        string        `json:"scoring"`
	ScoringVersion int           `json:"scoring_version"`
	Warning        string        `json:"warning"`
	WarningVersion int           `json:"warning_version"`
	Mode           string        `json:"mode"`
	Policy         string        `json:"policy_digest"`
	State          string        `json:"warning_state"`
	Evaluated      int64         `json:"evaluated_at,omitempty"`
	Participants   []participant `json:"participants"`
}

type participant struct {
	member
	Source          string               `json:"source,omitempty"`
	Capabilities    map[string]bool      `json:"capabilities,omitempty"`
	Cadence         cadence              `json:"intervals"`
	MotionMS        int64                `json:"nominal_motion_ms"`
	EnvMS           int64                `json:"expected_env_ms"`
	Baseline        int                  `json:"baseline_revision,omitempty"`
	Maintenance     int64                `json:"maintenance_id,omitempty"`
	Soil            *calibration.Profile `json:"soil,omitempty"`
	Rain            *calibration.Profile `json:"rain,omitempty"`
	NextCalibration int64                `json:"next_calibration_at,omitempty"`
}

func (a *app) experimentPolicy(site string) string {
	if a.warnings != nil {
		return a.warnings.policies[site].digest
	}
	return ""
}

// Only the revisions, identities and physical settings needed for later
// interpretation. Never copy readings, private headers or entire node metadata.
func (a *app) captureExperiment(ctx context.Context, tx *sql.Tx, x *experiment) error {
	c := &x.Context
	t := x.Started
	c.Scoring, c.ScoringVersion = a.scoring.ID, a.scoring.Version
	c.Policy = a.experimentPolicy(x.Site)
	if w := a.warnings; w != nil {
		c.Warning, c.WarningVersion, c.Mode = w.profile.ID, w.profile.Version, w.profile.Mode
		snap := w.published.Load()
		if v := snap.sites[x.Site]; v != nil && v.At <= t {
			c.State, c.Evaluated = v.State, v.At
			if snap.failure == "" && v.At > 0 && t-v.At <= w.profile.Stall && v.Recovery != nil {
				held := !v.Supported
				c.Retained = &held
			}
		}
	}
	for _, id := range x.Nodes {
		_, m := a.inventory.find(id)
		interval := a.intervals[id]
		n := participant{member: m, Cadence: interval, MotionMS: 1000, EnvMS: interval.soilFilter(true, 0).step,
			Soil: a.profiles.At(id, "soil", t), Rain: a.profiles.At(id, "rain", t)}
		// An already configured profile can become effective without a
		// restart or policy digest change.
		for _, series := range a.profiles[id] {
			for _, profile := range series {
				at := profile.Effective.UnixMilli()
				if at > t && (n.NextCalibration == 0 || at < n.NextCalibration) {
					n.NextCalibration = at
				}
			}
		}
		var caps []byte
		err := tx.QueryRowContext(ctx, "SELECT source,meta->'capabilities' FROM nodes WHERE node=? AND source_inferred=0", id).Scan(&n.Source, &caps)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		// Keep only declared sensor flags. Older runs have no capability snapshot.
		var flags map[string]bool
		if json.Unmarshal(caps, &flags) == nil {
			n.Capabilities = map[string]bool{}
			for _, key := range []string{"accelerometer", "soil_moisture", "surface_wetness", "temperature", "humidity", "pressure", "ambient_light"} {
				if v, ok := flags[key]; ok {
					n.Capabilities[key] = v
				}
			}
		}
		ref, err := referenceAt(tx, x.Site, m, t)
		if err != nil {
			return err
		}
		if ref != nil {
			n.Baseline = ref.Revision
		}
		active, _, err := maintenanceThrough(ctx, tx, id, t, t)
		if err != nil {
			return err
		}
		if active != nil {
			n.Maintenance = active.ID
		}
		c.Participants = append(c.Participants, n)
	}
	return nil
}

type experimentRequest struct {
	Request  string            `json:"request_id"`
	Revision int               `json:"revision"`
	Start    *experimentStart  `json:"start,omitempty"`
	Event    *experimentAction `json:"event,omitempty"`
}
type experimentReceipt struct {
	ID       int64 `json:"id"`
	Revision int   `json:"revision"`
	At       int64 `json:"at"`
}

const runColumns = "id,site,name,template,status,started_at,ended_at,revision"

func (s *experimentSummary) fields() []any {
	return []any{&s.ID, &s.Site, &s.Name, &s.Template, &s.Status, &s.Started, &s.Ended, &s.Revision}
}
func getExperiment(ctx context.Context, tx *sql.Tx, id int64) (experiment, error) {
	var x experiment
	var data string
	err := tx.QueryRowContext(ctx, "SELECT "+runColumns+",data FROM experiments WHERE id=?", id).Scan(append(x.fields(), &data)...)
	if err == nil {
		err = json.Unmarshal([]byte(data), &x.experimentData)
	}
	return x, err
}

var runningExperiment = errors.New("a run is already active for this site")

// db.writer owns one connection. Check idempotency inside the transaction
// before the revision, so a lost response can safely be retried after finish.
func (a *app) recordExperiment(ctx context.Context, id int64, in experimentRequest, t int64) (out experimentReceipt, err error) {
	if !nodeID.MatchString(in.Request) || len(in.Request) < 12 || (id == 0) != (in.Start != nil) || (id == 0) == (in.Event != nil) || id == 0 && in.Revision != 0 {
		return out, badExperiment
	}
	hash := sha256.Sum256([]byte(encode(struct {
		ID    int64
		Input experimentRequest
	}{id, in})))
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var previous []byte
	err = tx.QueryRowContext(ctx, "SELECT experiment,revision,at,fingerprint FROM experiment_events WHERE request_id=?", in.Request).Scan(&out.ID, &out.Revision, &out.At, &previous)
	if err == nil {
		if !bytes.Equal(previous, hash[:]) {
			return out, wrongStep
		}
		return out, nil
	}
	if err != sql.ErrNoRows {
		return out, err
	}
	event := experimentAction{Type: "start"}
	if id == 0 {
		x, e := a.newExperiment(*in.Start, t)
		if e != nil {
			return out, e
		}
		if e = a.captureExperiment(ctx, tx, &x); e != nil {
			return out, e
		}
		x.Last = t
		err = tx.QueryRowContext(ctx, `INSERT INTO experiments(site,name,template,status,started_at,revision,data)
   VALUES(?,?,?,'running',?,1,?) ON CONFLICT DO NOTHING RETURNING id`, x.Site, x.Name, x.Template, t, encode(x.experimentData)).Scan(&id)
		if err == sql.ErrNoRows {
			return out, runningExperiment
		}
		if err != nil {
			return out, err
		}
	} else {
		x, e := getExperiment(ctx, tx, id)
		if e != nil {
			return out, e
		}
		if x.Revision != in.Revision {
			return out, wrongStep
		}
		event = *in.Event
		if x.Ended != nil {
			// Append a dated clarification without rewriting the original snapshot.
			if event.Type != "retrospective" || t < *x.Ended || x.Revision >= maxActions {
				return out, wrongStep
			}
			if event.Step != 0 || event.Node != "" || event.AppliedTarget || event.Provenance != "" || event.Value != nil || event.Unit != "" || event.Label != "" || !experimentText(event.Notes, 1000) || strings.TrimSpace(event.Notes) == "" {
				return out, badExperiment
			}
			event.Type = "clarification"
			res, err := tx.ExecContext(ctx, `UPDATE experiments SET revision=revision+1 WHERE id=? AND revision=? AND ended_at IS NOT NULL
 AND (SELECT at FROM experiment_events WHERE experiment=? ORDER BY revision DESC LIMIT 1)<=?`, id, in.Revision, id, t)
			if err != nil {
				return out, err
			}
			if rows, _ := res.RowsAffected(); rows != 1 {
				return out, wrongStep
			}
		} else {
			if e = x.apply(&event, t); e != nil {
				return out, e
			}
			x.Last = t
			if x.Ended != nil {
				x.EndPolicy = a.experimentPolicy(x.Site)
			}
			res, e := tx.ExecContext(ctx, `UPDATE experiments SET data=?,status=?,ended_at=?,revision=revision+1
   WHERE id=? AND revision=? AND status='running'`, encode(x.experimentData), x.Status, x.Ended, id, in.Revision)
			if e != nil {
				return out, e
			}
			if rows, _ := res.RowsAffected(); rows != 1 {
				return out, wrongStep
			}
		}
	}
	out = experimentReceipt{id, in.Revision + 1, t}
	_, err = tx.ExecContext(ctx, "INSERT INTO experiment_events(experiment,revision,at,request_id,fingerprint,detail) VALUES(?,?,?,?,?,?)", id, out.Revision, t, in.Request, hash[:], encode(event))
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// Probe indexed interval endpoints. An interior gap is always possible.
// Configuration, maintenance and reference history have separate lifetimes.
func (a *app) experimentHistory(ctx context.Context, tx *sql.Tx, x experiment, t int64) (object, error) {
	from, to := x.Started, t
	policy := a.experimentPolicy(x.Site)
	if x.Ended != nil {
		to = *x.Ended
		policy = x.EndPolicy
	}
	changed := policy != x.Context.Policy
	var changedDuring bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM warning_events WHERE site=? AND kind IN ('configuration','transition')
 AND at BETWEEN ? AND ? AND policy<>?)`, x.Site, from, to, x.Context.Policy).Scan(&changedDuring)
	if err != nil {
		return nil, err
	}
	var first, last *int64
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT at FROM warning_samples WHERE site=?1 AND bucket BETWEEN ?2 AND ?3 AND at BETWEEN ?4 AND ?5 ORDER BY bucket LIMIT 1),
 (SELECT at FROM warning_samples WHERE site=?1 AND bucket BETWEEN ?2 AND ?3 AND at BETWEEN ?4 AND ?5 ORDER BY bucket DESC LIMIT 1)`,
		x.Site, from/sampleInterval, to/sampleInterval, from, to).Scan(&first, &last)
	if err != nil {
		return nil, err
	}
	nodes := []object{}
	for _, n := range x.Context.Participants {
		row := object{"node": n.ID}
		for _, kind := range []string{"MOT", "ENV"} {
			var lo, hi *int64
			err = tx.QueryRowContext(ctx, `SELECT
    (SELECT at FROM readings WHERE node=?1 AND kind=?2 AND at BETWEEN ?3 AND ?4 AND seen<=?5 ORDER BY at LIMIT 1),
    (SELECT at FROM readings WHERE node=?1 AND kind=?2 AND at BETWEEN ?3 AND ?4 AND seen<=?5 ORDER BY at DESC LIMIT 1)`, n.ID, kind, from, to, t).Scan(&lo, &hi)
			if err != nil {
				return nil, err
			}
			if lo != nil {
				row[kind] = object{"first": lo, "last": hi}
			}
		}
		var baseline, maintenance bool
		err = tx.QueryRowContext(ctx, `SELECT
    EXISTS(SELECT 1 FROM baselines WHERE node=?1 AND start<=?3 AND (start>?2 OR stop BETWEEN ?2 AND ?3)),
    EXISTS(SELECT 1 FROM maintenance WHERE node=?1 AND started_at<=?3 AND (started_at>?2 OR ended_at BETWEEN ?2 AND ?3 OR (ended_at IS NULL AND expires_at BETWEEN ?2 AND ?3)))`, n.ID, from, to).Scan(&baseline, &maintenance)
		if err != nil {
			return nil, err
		}
		row["baseline_changed"], row["maintenance_changed"] = baseline, maintenance
		row["calibration_due"] = n.NextCalibration > 0 && n.NextCalibration <= to
		nodes = append(nodes, row)
	}
	return object{"nodes": nodes, "first_assessment": first, "last_assessment": last, "policy_changed": changed || changedDuring,
		"assessment_edge_gap": first != nil && (*first-from > 2*sampleInterval || to-*last > 2*sampleInterval),
		"retention_days":      a.db.days, "outside_retention": from < t-int64(a.db.days)*day}, nil
}
