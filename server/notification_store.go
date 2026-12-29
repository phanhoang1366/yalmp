package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// NORMAL closes the checkpoint in the same transaction that queues the
// final recovery. Keep one accepted escalation per open or still-needed
// episode. Select its ID through notification_episode in the DELETE itself
// so a claim, completion or transition cannot interleave with retention.
const pruneNotifications = `WITH needed(site,episode,destination) AS (
 SELECT site,episode,destination FROM notification_sites WHERE episode>0
 UNION
 SELECT site,episode,destination FROM notifications
 WHERE status IN ('pending','retrying','sending') AND category='recovery' AND episode>0
)
DELETE FROM notifications WHERE id IN (
 SELECT id FROM notifications
 WHERE created<? AND status NOT IN ('pending','retrying','sending')
 AND id NOT IN (
  SELECT coalesce((SELECT max(n.id) FROM notifications n
   WHERE n.site=d.site AND n.episode=d.episode AND n.destination=d.destination
   AND n.category='escalation' AND n.status='delivered'),0)
  FROM needed d
 )
 LIMIT 1000
)`

// Only confirmed episode edges are durable. Time without evaluator
// observations (including a restart) never advances a debounce timer.
type noticeState struct {
	episode                                                 int64
	held, lost                                              bool
	missingSince, availableSince, offlineSince, onlineSince int64
}

func (s noticeState) changed(old noticeState) bool {
	return s.episode != old.episode || s.held != old.held || s.lost != old.lost
}
func (a *app) restoreNotifications(ctx context.Context, mode string, sites map[string]*warningView) error {
	n := a.notify
	if n.mode == "enabled" && (mode != "experimental" || n.provider == nil || n.destination == "") {
		return errors.New("invalid external notification configuration")
	}
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// An earlier configuration has no authority to replay work here.
	if _, err = tx.ExecContext(ctx, `UPDATE notifications SET status='suppressed',error='Delivery disabled or destination changed'
 WHERE status IN ('pending','retrying','sending') AND (destination<>? OR ?<>'enabled')`, n.destination, n.mode); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM notification_sites WHERE destination<>?", n.destination); err != nil {
		return err
	}
	if n.modeName() != "disabled" {
		for id, v := range sites {
			s := &v.alerts
			err = tx.QueryRowContext(ctx, "SELECT episode,held,lost FROM notification_sites WHERE site=?", id).Scan(&s.episode, &s.held, &s.lost)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
		}
	}
	if n.mode == "enabled" {
		// The service has a single worker. A sending row on startup has
		// uncertain acceptance. Preserve its identity and attempt count.
		_, err = tx.ExecContext(ctx, `UPDATE notifications SET status='retrying',error='Interrupted attempt, acceptance unknown' WHERE status='sending'`)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (n notifications) health(s noticeState, v *warningView, reset string) noticeState {
	if n.modeName() == "disabled" {
		return noticeState{}
	}
	if reset != "" {
		s.missingSince, s.availableSince, s.offlineSince, s.onlineSince = 0, 0, 0, 0
	}
	if v.Summary == nil || v.Summary.Maintenance > 0 || v.Summary.Eligible == 0 {
		return noticeState{episode: s.episode}
	}
	sustained := func(since *int64, condition bool, delay int64) bool {
		if !condition {
			*since = 0
			return false
		}
		if *since == 0 {
			*since = v.At
		}
		return v.At-*since >= delay
	}
	h := v.Summary
	if n.lossDelay > 0 {
		// Requiring a previous valid observation excludes never-commissioned sites.
		if sustained(&s.offlineSince, h.LastValid > 0 && h.Reporting == 0 && h.State == "unavailable", n.lossDelay) {
			s.lost = true
		}
		if sustained(&s.onlineSince, h.Reporting > 0 && h.State != "unavailable", 15000) {
			s.lost = false
		}
	} else {
		s.lost = false
	}
	if (!n.retained && !n.restored) || v.Confirmed != nil || slices.Index(levels, v.State) < warning || len(v.Origins) == 0 {
		s.held = false
		s.missingSince = 0
		s.availableSince = 0
		return s
	}
	// An unsupported state alone could just be recovering. Use the FSM's
	// explicit missing-original-source verdict instead of score changes.
	missing, changed := false, false
	if v.Recovery != nil {
		for _, b := range v.Recovery.Blockers {
			switch b.Code {
			case "original_source_missing":
				missing = true
			case "baseline_changed", "calibration_changed":
				changed = true
			}
		}
	}
	if sustained(&s.missingSince, !v.Supported && missing, 15000) {
		s.held = true
	}
	if sustained(&s.availableSince, !missing && !changed && v.Recovery != nil, 15000) {
		s.held = false
	}
	return s
}

func (n notifications) transition(c warningChange) string {
	if c.kind != "transition" || c.view.Confirmed == nil {
		return ""
	}
	from, to := slices.Index(levels, c.old.State), slices.Index(levels, c.view.State)
	switch {
	case to > from && to >= n.minimum:
		return "escalation"
	case to < from && (to == normal || to >= n.minimum):
		return "recovery"
	default:
		return ""
	}
}

func (n notifications) record(ctx context.Context, tx *sql.Tx, c warningChange) error {
	if c.reset != nil {
		// End the old episode without claiming a recovery. Preserve receipts
		// and let an already in-flight acceptance be recorded as usual.
		if _, err := tx.ExecContext(ctx, `UPDATE notifications SET status='suppressed',error='Administrative warning reset'
 WHERE site=? AND status IN ('pending','retrying','sending')`, c.view.Site); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM notification_sites WHERE site=?", c.view.Site)
		return err
	}
	if n.modeName() == "disabled" {
		return nil
	}
	v, old := c.view, c.before
	s := &v.alerts
	if c.kind != "transition" && !s.changed(old) {
		return nil
	}
	if n.mode == "enabled" && v.Mode != "experimental" {
		return errors.New("external notifications require experimental warning mode")
	}
	supersede := func(group string) error {
		_, err := tx.ExecContext(ctx, `UPDATE notifications SET status='suppressed',error='Superseded by newer site evidence'
   WHERE site=? AND status IN ('pending','retrying','sending') AND
   ((?='transition' AND (transition_id IS NULL OR transition_id<?)) OR
    (?='evidence' AND category IN ('retained','restored')) OR
    (?='loss' AND category='loss'))`, v.Site, group, v.Transition, group, group)
		return err
	}
	add := func(category string) error {
		_, err := n.insert(ctx, tx, n.snapshot(c, category), s.episode, "")
		return err
	}
	if c.kind == "transition" {
		if err := supersede("transition"); err != nil {
			return err
		}
		if category := n.transition(c); category != "" {
			if category == "escalation" && s.episode == 0 {
				s.episode = v.Transition
			}
			if category == "escalation" || s.episode != 0 {
				if err := add(category); err != nil {
					return err
				}
			}
		}
		if v.State == "NORMAL" {
			s.episode = 0
		}
	}
	planned := v.Summary == nil || v.Summary.Maintenance > 0 || v.Summary.Eligible == 0
	if old.held != s.held && c.kind != "transition" {
		if err := supersede("evidence"); err != nil {
			return err
		}
		if !planned && s.held && n.retained {
			if err := add("retained"); err != nil {
				return err
			}
		}
		if !planned && !s.held && n.restored && v.Recovery != nil {
			if err := add("restored"); err != nil {
				return err
			}
		}
	}
	if old.lost != s.lost {
		if err := supersede("loss"); err != nil {
			return err
		}
		if s.lost {
			if err := add("loss"); err != nil {
				return err
			}
		}
	}
	if s.changed(old) {
		_, err := tx.ExecContext(ctx, `INSERT INTO notification_sites VALUES(?,?,?,?,?) ON CONFLICT(site) DO UPDATE SET
   destination=excluded.destination,episode=excluded.episode,held=excluded.held,lost=excluded.lost`, v.Site, n.destination, s.episode, s.held, s.lost)
		return err
	}
	return nil
}

func (n notifications) insert(ctx context.Context, tx *sql.Tx, x notification, episode int64, request string) (int64, error) {
	if n.modeName() == "disabled" {
		return 0, errors.New("notifications disabled")
	}
	if x.Site != "" {
		var template string
		err := tx.QueryRowContext(ctx, `SELECT template FROM experiments WHERE site=? AND started_at<=? AND (ended_at IS NULL OR ended_at>?) ORDER BY id DESC LIMIT 1`, x.Site, x.At, x.At).Scan(&template)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		x.Experiment = template
	}
	data, err := json.Marshal(x)
	if err != nil {
		return 0, err
	}
	status := "pending"
	if n.mode == "dry-run" {
		status = "dry-run"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO notifications
 (site,destination,category,transition_id,episode,request_id,created,expires,payload,status,due)
 VALUES(?,?,?,nullif(?,0),?,nullif(?,''),?,?,?,?,?) ON CONFLICT(transition_id,destination) DO NOTHING`,
		x.Site, n.destination, x.Category, x.Transition, episode, request, x.At, x.At+n.maxAge, string(data), status, x.At)
	if err != nil {
		return 0, err
	}
	if count, e := res.RowsAffected(); count == 0 || e != nil {
		return 0, e
	}
	return res.LastInsertId()
}
