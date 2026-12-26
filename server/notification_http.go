package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
)

const testInterval = 30000

var testKey = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (a *app) testNotification(w http.ResponseWriter, r *http.Request) {
	if !a.admin.allowsWrite(r, "notification-test") {
		http.Error(w, "forbidden", 403)
		return
	}
	n := a.notify
	if n.modeName() == "disabled" || n.mode == "enabled" && (a.warnings == nil || a.warnings.profile.Mode != "experimental" || n.provider == nil) {
		http.Error(w, "Notifications are disabled.", 409)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "expected JSON", 415)
		return
	}
	var in struct {
		Request string `json:"request_id"`
		Mode    string `json:"mode"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || !testKey.MatchString(in.Request) {
		http.Error(w, "invalid test request", 400)
		return
	}
	// A page opened in dry-run must never submit a real test after a restart.
	if in.Mode != n.mode {
		http.Error(w, "Notification mode changed. Refresh before testing.", 409)
		return
	}
	ctx := r.Context()
	tx, err := a.db.writer.BeginTx(ctx, nil)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer tx.Rollback()
	var id int64
	var status string
	err = tx.QueryRowContext(ctx, "SELECT id,status FROM notifications WHERE request_id=?", in.Request).Scan(&id, &status)
	if err == nil {
		reply(w, object{"id": id, "status": status}, nil)
		return
	}
	if err != sql.ErrNoRows {
		reply(w, nil, err)
		return
	}
	t := now()
	var recent bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM notifications WHERE request_id IS NOT NULL AND created>?)", t-testInterval).Scan(&recent); err != nil {
		reply(w, nil, err)
		return
	}
	if recent {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "Wait 30 seconds between tests.", 429)
		return
	}
	x := notification{At: t, Category: "test", Reason: "Discord webhook connectivity test. No warning state has changed."}
	id, err = n.insert(ctx, tx, x, 0, in.Request)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	n.signal()
	status = "pending"
	if n.mode == "dry-run" {
		status = "dry-run"
	}
	reply(w, object{"id": id, "status": status}, nil)
}

// Read separately from the fast system poll. Never select destination,
// request IDs, raw provider responses or webhook settings here.
func (a *app) notificationHistory(w http.ResponseWriter, r *http.Request) {
	n := a.notify
	ctx := r.Context()
	tx, err := a.db.reader.BeginTx(ctx, nil)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer tx.Rollback()
	stats, err := query(ctx, tx, "SELECT status AS state,count(*) AS total FROM notifications GROUP BY status")
	if err != nil {
		reply(w, nil, err)
		return
	}
	counts := object{}
	for _, v := range stats {
		counts[str(v["state"])] = v["total"]
	}
	var accepted, failed, lastTest int64
	var problem string
	err = tx.QueryRowContext(ctx, `SELECT
 coalesce((SELECT max(delivered) FROM notifications WHERE delivered IS NOT NULL),0),
 coalesce((SELECT max(failed_at) FROM notifications WHERE failed_at IS NOT NULL),0),
 coalesce((SELECT last_failure FROM notifications WHERE failed_at IS NOT NULL ORDER BY failed_at DESC LIMIT 1),''),
 coalesce((SELECT max(created) FROM notifications WHERE request_id IS NOT NULL),0)`).Scan(&accepted, &failed, &problem, &lastTest)
	if err != nil {
		reply(w, nil, err)
		return
	}
	recent, err := query(ctx, tx, `SELECT id,site,transition_id,created,status AS state,attempts,attempted,delivered,error,message_id,
  CASE WHEN status='retrying' THEN due END AS next_attempt,payload FROM notifications ORDER BY id DESC LIMIT 25`)
	if err != nil {
		reply(w, nil, err)
		return
	}
	for _, row := range recent {
		var x notification
		if err = json.Unmarshal([]byte(str(row["payload"])), &x); err != nil {
			reply(w, nil, err)
			return
		}
		delete(row, "payload")
		row["status"] = row["state"]
		delete(row, "state")
		row["title"], row["preview"] = x.title(), x.summary()
	}
	reply(w, object{"provider": "Discord", "mode": n.modeName(), "external": n.mode == "enabled", "configured": n.configured,
		"counts": counts, "last_accepted": accepted, "last_failed": failed, "last_error": problem, "recent": recent,
		"can_test": a.admin.authorized(r), "test_wait_ms": max(0, lastTest+testInterval-now()), "days": a.db.days}, nil)
}
