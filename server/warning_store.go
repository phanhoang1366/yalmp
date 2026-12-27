package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"slopewatch/internal/calibration"
)

type warningPolicy struct{ digest, definition string }

func (a *app) policyFor(p warningProfile, v site) (warningPolicy, error) {
	v.Timezone = "" // Display preferences must not reset warning candidates.
	intervals := map[string]cadence{}
	profiles := calibration.Catalog{}
	for _, n := range v.Nodes {
		intervals[n.ID] = a.intervals[n.ID]
		profiles[n.ID] = a.profiles[n.ID]
	}
	data, err := json.Marshal(object{"site": v, "settings": a.inventory.Settings, "intervals": intervals, "calibrations": profiles, "scoring": a.scoring, "warning": p})
	if err != nil {
		return warningPolicy{}, err
	}
	return warningPolicy{fmt.Sprintf("%x", sha256.Sum256(data)), string(data)}, nil
}

func (db *store) loadConfirmed(ctx context.Context, site string) (confirmedWarning, error) {
	var data string
	err := db.reader.QueryRowContext(ctx, "SELECT snapshot FROM warning_states WHERE site=?", site).Scan(&data)
	if err == sql.ErrNoRows {
		return confirmedWarning{State: levels[unassessed]}, nil
	}
	if err != nil {
		return confirmedWarning{}, err
	}
	var v confirmedWarning
	if err = json.Unmarshal([]byte(data), &v); err != nil {
		return v, err
	}
	if !slices.Contains(levels, v.State) || v.Policy == "" {
		return v, errors.New("invalid saved warning state")
	}
	return v, nil
}

type warningChange struct {
	old    confirmedWarning
	view   *warningView
	policy warningPolicy
	kind   string
	before noticeState
	reset  *warningReset
}

func (c warningChange) save(ctx context.Context, tx *sql.Tx) error {
	v := c.view
	if c.old.Policy != v.Policy {
		_, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO warning_policies(digest,definition) VALUES(?,?)", v.Policy, c.policy.definition)
		if e != nil {
			return e
		}
	}
	summary := object{"observed_contribution": v.Result.Observed, "available_weight": v.Result.Weight,
		"lower_bound": v.Result.Lower, "upper_bound": v.Result.Upper, "nodes": v.Result.Contributors}
	if c.kind != "" {
		detail := object{"mode": v.Mode, "profile": v.Profile, "version": v.Version, "scoring_profile": v.Result.Profile,
			"scoring_version": v.Result.Version, "previous_state": c.old.State, "state": v.State, "previous_quality": c.old.Quality,
			"quality": v.Quality, "assessment_quality": v.Result.Quality, "previous_assessment_quality": c.old.AssessmentQuality, "previous_policy": c.old.Policy,
			"reasons": v.Reasons, "blocked": v.Blocked, "summary": summary, "last_evidence_at": v.LastEvidence}
		if c.reset != nil {
			detail["reset"] = c.reset
			detail["previous_required_sources"] = c.old.Origins
		} else if v.Confirmed != nil {
			detail["candidate"] = v.Confirmed
			detail["assessment"] = v.Result
			detail["movement"] = v.Motion
			detail["required_sources"] = v.Origins
		}
		data, e := json.Marshal(detail)
		if e != nil {
			return e
		}
		res, e := tx.ExecContext(ctx, "INSERT INTO warning_events(site,at,kind,policy,detail) VALUES(?,?,?,?,?)", v.Site, v.At, c.kind, v.Policy, string(data))
		if e != nil {
			return e
		}
		if c.kind == "transition" {
			v.Transition, e = res.LastInsertId()
			if e != nil {
				return e
			}
		}
	}
	data, e := json.Marshal(struct {
		confirmedWarning
		Summary object `json:"last_observation"`
		Mode    string `json:"mode"`
	}{v.confirmedWarning, summary, v.Mode})
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO warning_states(site,checkpoint_at,snapshot) VALUES(?,?,?)
 ON CONFLICT(site) DO UPDATE SET checkpoint_at=excluded.checkpoint_at,snapshot=excluded.snapshot`, v.Site, v.At, string(data))
	return e
}

// The single writer is held only on a change or a periodic checkpoint.
// IDs assigned inside this transaction stay private until Commit succeeds.
func (a *app) saveWarnings(ctx context.Context, changes []warningChange) error {
	if len(changes) == 0 {
		return nil
	}
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range changes {
		if err = c.save(ctx, tx); err != nil {
			return err
		}
		if err = a.notify.record(ctx, tx, c); err != nil {
			return err
		}
	}
	return tx.Commit()
}
