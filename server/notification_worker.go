package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"slices"
	"time"
)

var retrySeconds = []int64{5, 15, 30, 60, 120, 300}

type deliveryAttempt struct {
	notification
	attempts int
	expires  int64
}

func (a *app) runNotifications(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	n := a.notify
	if n.mode != "enabled" || n.provider == nil || a.warnings == nil || a.warnings.profile.Mode != "experimental" {
		return
	}
	for ctx.Err() == nil {
		item, wait, err := a.claim(ctx, now())
		if err != nil {
			if ctx.Err() == nil {
				log.Print("notification queue unavailable")
			}
			wait = 5000
		} else if item != nil {
			// Never hold a database handle or evaluator lock across HTTP. Retry
			// only the local write if acceptance is known but SQLite is busy.
			outcome := n.provider.send(ctx, item.notification, now())
			finished := now()
			for {
				save, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				err = a.complete(save, *item, outcome, finished)
				cancel()
				if err == nil {
					break
				}
				log.Print("notification outcome could not be recorded")
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-n.wake:
		case <-time.After(time.Duration(min(wait, 60000)) * time.Millisecond):
		}
	}
}

// Only one delivery worker runs for this database. Persist the attempt
// before sending. A restart moves an interrupted attempt back to retrying.
func (a *app) claim(ctx context.Context, t int64) (*deliveryAttempt, int64, error) {
	n := a.notify
	if n.mode != "enabled" || a.warnings == nil || a.warnings.profile.Mode != "experimental" {
		return nil, 60000, nil
	}
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var item deliveryAttempt
	var raw string
	var due, episode, resume int64
	err = tx.QueryRowContext(ctx, `SELECT id,attempts,expires,due,episode,payload,
  coalesce((SELECT resume_at FROM notification_limit WHERE destination=n.destination),0)
  FROM notifications n WHERE status IN ('pending','retrying') AND destination=?
  AND NOT EXISTS(SELECT 1 FROM notifications p WHERE p.site=n.site AND p.id<n.id AND p.status IN ('pending','retrying','sending'))
  ORDER BY due,id LIMIT 1`, n.destination).Scan(&item.ID, &item.attempts, &item.expires, &due, &episode, &raw, &resume)
	if err == sql.ErrNoRows {
		return nil, 60000, nil
	}
	if err != nil {
		return nil, 0, err
	}
	terminal := func(status, reason string) (*deliveryAttempt, int64, error) {
		_, e := tx.ExecContext(ctx, "UPDATE notifications SET status=?,error=? WHERE id=?", status, reason, item.ID)
		if e != nil {
			return nil, 0, e
		}
		return nil, 0, tx.Commit()
	}
	if json.Unmarshal([]byte(raw), &item.notification) != nil {
		return terminal("failed", "Invalid notification record")
	}
	item.expires = min(item.expires, item.At+n.maxAge)
	if t >= item.expires || item.At > t {
		return terminal("expired", "Outside delivery window")
	}
	if item.attempts >= len(retrySeconds)+1 {
		return terminal("failed", "Attempt limit reached")
	}
	if item.Site != "" {
		if _, ok := a.warnings.policies[item.Site]; !ok {
			return terminal("suppressed", "Site removed")
		}
	}
	switch item.Category {
	case "escalation", "recovery":
		if item.State != "NORMAL" && slices.Index(levels, item.State) < n.minimum {
			return terminal("suppressed", "Below configured notification level")
		}
		if item.Category == "recovery" {
			// Check after any earlier in-flight request has completed, including
			// acceptance while a newer decision superseded its pending retries.
			var accepted bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notifications WHERE site=? AND episode=? AND destination=? AND category='escalation' AND status='delivered')`, item.Site, episode, n.destination).Scan(&accepted)
			if err != nil {
				return nil, 0, err
			}
			if !accepted {
				return terminal("suppressed", "No accepted escalation for this episode")
			}
		}
	case "loss", "retained", "restored":
		// The first fresh evaluation after restart may reveal maintenance
		// or restored reporting. Only gate delivery here. Measurements in
		// the message always come from the original decision.
		snap := a.warnings.published.Load()
		v := snap.sites[item.Site]
		if snap.failure != "" || v == nil || v.Summary == nil || v.At < item.At || t-v.At > a.warnings.profile.Stall {
			if due > t {
				return nil, min(due, item.expires) - t, nil
			}
			// Leave unrelated sites free to proceed during an evaluator outage.
			if _, err = tx.ExecContext(ctx, "UPDATE notifications SET due=? WHERE id=?", t+5000, item.ID); err != nil {
				return nil, 0, err
			}
			return nil, 0, tx.Commit()
		}
		if v.Summary.Maintenance > 0 || v.Summary.Eligible == 0 ||
			item.Category == "loss" && (!v.alerts.lost || v.alerts.offlineSince == 0) ||
			item.Category == "retained" && (!v.alerts.held || v.alerts.missingSince == 0) ||
			item.Category == "restored" && (v.alerts.held || v.alerts.availableSince == 0) {
			return terminal("suppressed", "Operational condition no longer observed")
		}
		if item.Category == "loss" && n.lossDelay == 0 || item.Category == "retained" && !n.retained || item.Category == "restored" && !n.restored {
			return terminal("suppressed", "Operational notification disabled")
		}
	case "test":
	default:
		return terminal("suppressed", "Unknown notification category")
	}
	if next := max(due, resume); next > t {
		return nil, min(next, item.expires) - t, nil
	}
	item.attempts++
	_, err = tx.ExecContext(ctx, "UPDATE notifications SET status='sending',attempts=?,attempted=? WHERE id=?", item.attempts, t, item.ID)
	if err != nil {
		return nil, 0, err
	}
	return &item, 0, tx.Commit()
}

func (a *app) complete(ctx context.Context, item deliveryAttempt, r sendResult, t int64) error {
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if r.pause > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO notification_limit VALUES(?,?) ON CONFLICT(destination) DO UPDATE SET resume_at=max(resume_at,excluded.resume_at)`, a.notify.destination, t+r.pause); err != nil {
			return err
		}
	}
	if r.message != "" {
		// An already-sent request can finish after a newer decision. Preserve
		// the receipt even if that decision cancelled further attempts.
		_, err = tx.ExecContext(ctx, `UPDATE notifications SET status='delivered',delivered=?,message_id=?,error=NULL WHERE id=? AND status IN ('sending','suppressed') AND attempts=?`, t, r.message, item.ID, item.attempts)
	} else {
		if r.problem == "" {
			return errors.New("missing delivery result")
		}
		status, due := "failed", t
		if !r.permanent && item.attempts <= len(retrySeconds) {
			interval := retrySeconds[item.attempts-1] * 1000
			due = t + max(r.pause, interval+rand.Int64N(interval/5+1))
			status = "retrying"
			if due >= item.expires {
				status = "expired"
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE notifications SET status=?,due=?,failed_at=?,error=?,last_failure=? WHERE id=? AND status='sending' AND attempts=?`, status, due, t, r.problem, r.problem, item.ID, item.attempts)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
