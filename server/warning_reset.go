package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
)

type warningReset struct {
	Actor     string           `json:"actor"`
	Reason    string           `json:"reason"`
	Previous  int64            `json:"previous_transition_id"`
	Intervals map[string]int64 `json:"maintenance_ids"`
}

type warningResetInput struct {
	Token   string `json:"token"`
	Reason  string `json:"reason"`
	Confirm bool   `json:"confirm"`
}

var resetConflict = errors.New("warning or maintenance changed, refresh the site")

// This is an optimistic concurrency token, never an authorization credential.
// Interval IDs increase on each maintenance start. Reopening even one node
// changes the highest ID for the site. The policy binds membership as well.
func (snap *warningSnapshot) resetToken(s site, t int64) string {
	v := snap.sites[s.ID]
	if snap.failure != "" || snap.report == nil || v == nil || v.Summary == nil ||
		v.Summary.State != "paused" || v.Quality != "paused" || v.Transition == 0 ||
		slices.Index(levels, v.State) < watch || len(s.Nodes) == 0 {
		return ""
	}
	var latest int64
	for _, n := range s.Nodes {
		m, _ := snap.report.Assessments[n.ID]["maintenance"].(*maintenance)
		if m == nil || m.Started > t || m.Expires != nil && *m.Expires <= t {
			return ""
		}
		latest = max(latest, m.ID)
	}
	return fmt.Sprintf("%d.%s.%d", v.Transition, v.Policy, latest)
}

func (a *app) resetWarningHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.admin.allowsWrite(r, "warning-reset") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if a.warnings == nil {
		http.Error(w, "warning evaluator unavailable", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("site")
	i := slices.IndexFunc(a.inventory.Sites, func(s site) bool { return s.ID == id })
	if i < 0 {
		http.Error(w, "unknown site", http.StatusNotFound)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var in warningResetInput
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || !in.Confirm || in.Token == "" ||
		strings.TrimSpace(in.Reason) == "" || !validReason(in.Reason) {
		http.Error(w, "confirm the reset with the current token and a single-line reason of 1 to 160 characters", http.StatusBadRequest)
		return
	}
	v, err := a.resetWarning(r.Context(), a.inventory.Sites[i], r.Header.Get("X-Slopewatch-User"), in, now)
	if err == resetConflict {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	reply(w, object{"site": id, "state": v.State, "at": v.At, "id": v.Transition}, nil)
}

func (a *app) resetWarning(ctx context.Context, s site, actor string, in warningResetInput, clock func() int64) (*warningView, error) {
	w := a.warnings
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	snap := w.published.Load()
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t := clock()
	if in.Token == "" || snap.resetToken(s, t) != in.Token || t < snap.at || t-snap.at > w.profile.Stall {
		return nil, resetConflict
	}
	old := snap.sites[s.ID]
	audit := &warningReset{Actor: actor, Reason: strings.TrimSpace(in.Reason), Previous: old.Transition, Intervals: map[string]int64{}}
	// CLI and browser writes can race with the most recent evaluator poll.
	// Verify every configured node in the same transaction as the reset.
	for _, n := range s.Nodes {
		m, _, err := maintenanceAt(ctx, tx, n.ID, t)
		if err != nil {
			return nil, err
		}
		if m == nil || m.Started > t || m.ID != snap.report.Assessments[n.ID]["maintenance"].(*maintenance).ID {
			return nil, resetConflict
		}
		audit.Intervals[n.ID] = m.ID
	}

	// Retain the paused measurements and their original evaluation time.
	// Rebuild the decision without any previous timers, proof or episode.
	v := *old
	v.warningDecision = w.profile.decide(warningDecision{}, old.warningFrame, old.Policy, "")
	v.At, v.Entered, v.Trigger = t, t, "administrative_reset"
	v.Reasons = append(v.Reasons, v.Trigger)
	v.alerts = noticeState{}
	c := warningChange{old: old.confirmedWarning, view: &v, policy: w.policies[s.ID], kind: "transition", reset: audit}
	if err = c.save(ctx, tx); err != nil {
		return nil, err
	}
	if err = a.notify.record(ctx, tx, c); err != nil {
		return nil, err
	}
	if end := clock(); end < t || end-snap.at > w.profile.Stall || snap.resetToken(s, end) != in.Token {
		return nil, resetConflict
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	next := *snap
	next.sites = maps.Clone(snap.sites)
	next.sites[s.ID] = &v
	w.checkpoint[s.ID] = t
	w.lastCommit.Store(t)
	w.published.Store(&next)
	return &v, nil
}
