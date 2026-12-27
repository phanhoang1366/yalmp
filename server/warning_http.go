package main

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
)

func (a *app) currentWarnings(w http.ResponseWriter, r *http.Request) {
	svc := a.warnings
	if svc == nil {
		http.Error(w, "warning evaluator unavailable", 503)
		return
	}
	snap, t := svc.published.Load(), now()
	response := a.warningResponse(snap, t)
	if a.admin.authorized(r) && response["error"] == "" {
		tokens := map[string]string{}
		for _, s := range a.inventory.Sites {
			if token := snap.resetToken(s, t); token != "" {
				tokens[s.ID] = token
			}
		}
		response["reset_tokens"] = tokens
	}
	reply(w, response, nil)
}

func (a *app) warningResponse(snap *warningSnapshot, t int64) object {
	svc := a.warnings
	failure := snap.failure
	if failure == "" {
		switch {
		case snap.at == 0 && len(snap.sites) > 0:
			failure = "starting"
		case snap.at > 0 && (t < snap.at || t-snap.at > svc.profile.Stall):
			failure = "evaluator_stale"
		}
	}
	sites := map[string]warningView{}
	for id, stored := range snap.sites {
		v := *stored
		if v.Entered != 0 {
			v.Since = max(0, t-v.Entered)
		}
		if failure != "" {
			v.Supported = false
			v.SupportRule = ""
			v.Recovery = nil
			v.Quality = "unavailable"
			v.Candidates = nil
			v.Confirmed = nil
			v.Overrides = nil
			v.Reasons = []string{failure, "last_committed_snapshot"}
		}
		sites[id] = v
	}
	return object{"mode": svc.profile.Mode, "notification_mode": a.notify.modeName(), "profile": svc.profile, "now": t, "evaluated_at": snap.at, "error": failure, "sites": sites,
		"last_commit_at": svc.lastCommit.Load(), "last_sample_at": svc.lastSample.Load(), "sample_errors": svc.sampleErrors.Load(), "sample_interval_ms": sampleInterval, "retention_days": a.db.days}
}

func (a *app) warningHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	site, kind := q.Get("site"), q.Get("kind")
	if kind == "" {
		kind = "transition"
	}
	limit, before := int64(20), int64(math.MaxInt64)
	var err error
	if q.Has("limit") {
		limit, err = strconv.ParseInt(q.Get("limit"), 10, 64)
	}
	if err == nil && q.Has("before") {
		before, err = strconv.ParseInt(q.Get("before"), 10, 64)
	}
	if err != nil || !nodeID.MatchString(site) || limit < 1 || limit > 100 || before < 1 ||
		(kind != "all" && kind != "transition" && kind != "quality" && kind != "configuration") {
		http.Error(w, "invalid site, kind, limit or before", 400)
		return
	}
	// Keep operator identities and free text out of the reader-facing log.
	sqlText := `SELECT e.id,e.at,e.kind,e.policy,
		CASE WHEN ? OR e.detail->'reset' IS NULL THEN e.detail
		 ELSE json_remove(e.detail,'$.reset.actor','$.reset.reason') END,
		(SELECT json_object('id',n.id,'status',n.status,'attempts',n.attempts,'delivered',n.delivered,'error',n.error)
		FROM notifications n WHERE n.transition_id=e.id LIMIT 1)
		FROM warning_events e WHERE e.site=? AND e.id<?`
	args := []any{a.admin.authorized(r), site, before}
	if kind != "all" {
		sqlText += " AND kind=?"
		args = append(args, kind)
	}
	rows, err := a.db.reader.QueryContext(r.Context(), sqlText+" ORDER BY id DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer rows.Close()
	events := []object{}
	policies := map[string]json.RawMessage{}
	var cursor *int64
	for rows.Next() {
		var id, at int64
		var k, digest, detail string
		var delivery *string
		if err = rows.Scan(&id, &at, &k, &digest, &detail, &delivery); err != nil {
			reply(w, nil, err)
			return
		}
		if int64(len(events)) == limit {
			n := events[len(events)-1]["id"].(int64)
			cursor = &n
			break
		}
		policies[digest] = nil
		item := object{"id": id, "site": site, "at": at, "kind": k, "policy_digest": digest, "detail": json.RawMessage(detail)}
		if delivery != nil {
			item["notification"] = json.RawMessage(*delivery)
		}
		events = append(events, item)
	}
	if err = rows.Err(); err != nil {
		reply(w, nil, err)
		return
	}
	rows.Close()
	for digest := range policies {
		var definition string
		if err = a.db.reader.QueryRowContext(r.Context(), "SELECT definition FROM warning_policies WHERE digest=?", digest).Scan(&definition); err != nil {
			reply(w, nil, err)
			return
		}
		policies[digest] = json.RawMessage(definition)
	}
	mode := "shadow"
	if a.warnings != nil {
		mode = a.warnings.profile.Mode
	}
	reply(w, object{"site": site, "mode": mode, "events": events, "policies": policies, "next_before": cursor}, nil)
}
