package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const mockToken = "synthetic_test_credential_not_a_real_token"
const mockWebhook = "https://discord.com/api/webhooks/12345678901234567/" + mockToken

func TestNotificationConfiguration(t *testing.T) {
	for _, name := range []string{"NOTIFICATION_MODE", "DASHBOARD_URL", "DISCORD_WEBHOOK_URL", "NOTIFICATION_PROVIDER", "NOTIFICATION_MIN_LEVEL", "NOTIFICATION_MAX_AGE_S", "NOTIFICATION_LOSS_S", "NOTIFICATION_RETAINED", "NOTIFICATION_RESTORED"} {
		t.Setenv("SW_"+name, "")
	}
	check := func(mode string, want bool) notifications {
		t.Helper()
		n, err := readNotifications(mode)
		if (err == nil) != want || strings.Contains(fmt.Sprint(err), mockToken) {
			t.Fatal(err)
		}
		return n
	}
	if n := check("shadow", true); n.modeName() != "disabled" || n.provider != nil || n.minimum != warning {
		t.Fatal("unsafe default")
	}
	t.Setenv("SW_NOTIFICATION_MODE", "enabled")
	check("shadow", false)
	check("experimental", false)
	t.Setenv("SW_DASHBOARD_URL", "https://monitor.example.test/")
	check("experimental", false)
	for _, bad := range []string{"http" + mockWebhook[5:], mockWebhook + "?x=1", mockWebhook + "#x", mockWebhook + "/../abc", strings.Replace(mockWebhook, "discord.com", "discord.com.example.test", 1), strings.Replace(mockWebhook, "discord.com", "user@discord.com", 1), strings.Replace(mockWebhook, "webhooks", "other", 1), "https://discord.com/api/webhooks/1/x"} {
		t.Setenv("SW_DISCORD_WEBHOOK_URL", bad)
		check("experimental", false)
	}
	t.Setenv("SW_DISCORD_WEBHOOK_URL", mockWebhook)
	check("shadow", false)
	n := check("experimental", true)
	if n.provider == nil || strings.Contains(n.destination, mockToken) {
		t.Fatal("destination")
	}
	t.Setenv("SW_DASHBOARD_URL", "")
	if n = check("experimental", true); n.provider == nil || n.dashboard != "" {
		t.Fatal("webhook without a dashboard link")
	}
	t.Setenv("SW_NOTIFICATION_MODE", "dry-run")
	if n = check("shadow", true); n.provider != nil || n.destination != "local" {
		t.Fatal("dry run")
	}
	for key, value := range map[string]string{"SW_DASHBOARD_URL": "https://example.test/?secret=" + mockToken, "SW_NOTIFICATION_MODE": "online", "SW_NOTIFICATION_PROVIDER": "other", "SW_NOTIFICATION_MIN_LEVEL": "normal", "SW_NOTIFICATION_LOSS_S": "-1", "SW_NOTIFICATION_MAX_AGE_S": "0", "SW_NOTIFICATION_RESTORED": "yes"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, e := readNotifications("experimental"); e == nil || strings.Contains(e.Error(), mockToken) {
				t.Fatal("invalid setting")
			}
		})
	}
}

type mockDelivery func(context.Context, notification, int64) sendResult

func (f mockDelivery) send(ctx context.Context, x notification, t int64) sendResult {
	return f(ctx, x, t)
}

func notificationRig(t *testing.T, mode string) *warningRig {
	t.Helper()
	r := buildRig(t, "ios_motion", saiTime)
	n := notifications{mode: mode, destination: "local", maxAge: 900000, minimum: warning, dashboard: "https://monitor.example.test", wake: make(chan struct{}, 1)}
	p := r.a.warnings.profile
	if mode == "enabled" {
		n.destination = "mock"
		n.provider = mockDelivery(func(context.Context, notification, int64) sendResult { return sendResult{message: "12345"} })
		p.Mode = "experimental"
	}
	r.a.notify = n
	if e := r.a.initWarnings(t.Context(), p); e != nil {
		t.Fatal(e)
	}
	return r
}
func notifyCount(t *testing.T, a *app, status string, want int) {
	t.Helper()
	var count int
	if e := a.db.reader.QueryRow("SELECT count(*) FROM notifications WHERE status=? OR ?='all'", status, status).Scan(&count); e != nil || count != want {
		t.Fatalf("wanted %d %s notices, got %d (%v)", want, status, count, e)
	}
}
func claimOne(t *testing.T, a *app, at int64) *deliveryAttempt {
	t.Helper()
	item, delay, err := a.claim(t.Context(), at)
	if err != nil || item == nil || item.ID == 0 {
		t.Fatal("claim", item, delay, err)
	}
	return item
}
func noClaim(t *testing.T, a *app, at int64) {
	t.Helper()
	item, _, err := a.claim(t.Context(), at)
	if err != nil || item != nil {
		t.Fatal(item, err)
	}
}
func triggerWarning(t *testing.T, r *warningRig) {
	t.Helper()
	r.series(-63, 0, 5.5)
	r.at(0)
	for i := 1; i < 10; i++ {
		r.tick(i, 5.5)
	}
	notifyCount(t, r.a, "all", 0)
	if v := r.tick(10, 5.5); v.State != "CRITICAL" || v.Confirmed == nil {
		t.Fatal(v.State)
	}
}
func TestNotificationLiveAndBackfill(t *testing.T) {
	r := notificationRig(t, "dry-run")
	for i := -35; i <= 0; i++ {
		m := r.sample(i, 7)
		m.seen = r.end + 60000
		put(t, r.a.db, m)
	}
	r.at(60000)
	notifyCount(t, r.a, "all", 0)
	r = notificationRig(t, "dry-run")
	startAnalysis(t, r.a, "CUSTOM")
	triggerWarning(t, r)
	r.at(10000)
	if c := put(t, r.a.db, r.sample(10, 5.5)); c.duplicates != 1 {
		t.Fatal(c)
	}
	r.tick(11, 5.5)
	r.reopen(r.a.warnings.profile)
	r.at(11000)
	notifyCount(t, r.a, "dry-run", 1)
	noClaim(t, r.a, saiTime+12000)
	body := request(t, r.a, "notifications", 200)
	for _, s := range []string{"CRITICAL escalation", "Inclination 5.50°", "CUSTOM", "Observed contribution", "dry-run"} {
		if !strings.Contains(body, s) {
			t.Fatal(body)
		}
	}
	if strings.Contains(body, "Synthetic test fixture only") || strings.Contains(body, "session") {
		t.Fatal("private context leaked")
	}
	body = request(t, r.a, "warnings/history?site=lab-01", 200)
	if !strings.Contains(body, `"notification":`) || !strings.Contains(body, `"status":"dry-run"`) {
		t.Fatal("missing receipt", body)
	}
	r.a.notify = notificationRig(t, "enabled").a.notify
	p := r.a.warnings.profile
	p.Mode = "experimental"
	r.reopen(p)
	noClaim(t, r.a, saiTime+12000)
	notifyCount(t, r.a, "dry-run", 1)
}

func TestNotificationAtomicFailure(t *testing.T) {
	r := notificationRig(t, "enabled")
	r.series(-63, 0, 5.2)
	r.at(0)
	for i := 1; i < 10; i++ {
		r.tick(i, 5.2)
	}
	if _, e := r.a.db.writer.Exec(`CREATE TRIGGER fail_notification BEFORE INSERT ON notifications BEGIN SELECT RAISE(ABORT,'failure'); END`); e != nil {
		t.Fatal(e)
	}
	put(t, r.a.db, r.sample(10, 5.2))
	if e := r.a.warnings.evaluate(t.Context(), r.a, time.UnixMilli(saiTime+10000)); e == nil || r.count() != 0 {
		t.Fatal("partial transition", e)
	}
	notifyCount(t, r.a, "all", 0)
	if _, e := r.a.db.writer.Exec("DROP TRIGGER fail_notification"); e != nil {
		t.Fatal(e)
	}
	r.at(10000)
	for i := 11; i <= 20; i++ {
		r.tick(i, 5.2)
	}
	notifyCount(t, r.a, "pending", 1)
	item := claimOne(t, r.a, saiTime+20000)
	tx, err := r.a.db.writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if id, e := r.a.notify.insert(t.Context(), tx, item.notification, 1, ""); e != nil || id != 0 {
		t.Fatal("duplicate", id, e)
	}
	if e := tx.Commit(); e != nil {
		t.Fatal(e)
	}
	notifyCount(t, r.a, "all", 1)
	if _, e := r.a.db.writer.Exec(`CREATE TRIGGER fail_outcome BEFORE UPDATE ON notifications BEGIN SELECT RAISE(ABORT,'failure'); END`); e != nil {
		t.Fatal(e)
	}
	result := sendResult{message: "777"}
	if e := r.a.complete(t.Context(), *item, result, saiTime+21000); e == nil {
		t.Fatal("failed update")
	}
	notifyCount(t, r.a, "sending", 1)
	if _, e := r.a.db.writer.Exec("DROP TRIGGER fail_outcome"); e != nil {
		t.Fatal(e)
	}
	if e := r.a.complete(t.Context(), *item, result, saiTime+21000); e != nil {
		t.Fatal(e)
	}
	notifyCount(t, r.a, "delivered", 1)
	if r.count() != 1 {
		t.Fatal("lost decision")
	}
}

func TestNotificationRestart(t *testing.T) {
	r := notificationRig(t, "enabled")
	triggerWarning(t, r)
	a := r.a
	p := a.warnings.profile
	r.reopen(p)
	first := claimOne(t, a, saiTime+11000)
	// Interrupted before HTTP, then interrupted after acceptance.
	r.reopen(p)
	second := claimOne(t, a, saiTime+12000)
	result := a.notify.provider.send(t.Context(), second.notification, saiTime+12000)
	r.reopen(p)
	third := claimOne(t, a, saiTime+13000)
	if first.ID != second.ID || third.ID != first.ID || third.attempts != 3 || result.message == "" {
		t.Fatal(first, second, third)
	}
	if err := a.complete(t.Context(), *third, result, saiTime+14000); err != nil {
		t.Fatal(err)
	}
	r.reopen(p)
	noClaim(t, a, saiTime+15000)
	notifyCount(t, a, "delivered", 1)
	if !strings.Contains(request(t, a, "notifications", 200), `"message_id":"12345"`) {
		t.Fatal("missing acceptance ID")
	}
}

func TestNotificationModeChanges(t *testing.T) {
	for _, mode := range []string{"disabled", "dry-run", "rotated"} {
		t.Run(mode, func(t *testing.T) {
			r := notificationRig(t, "enabled")
			triggerWarning(t, r)
			p, orig := r.a.warnings.profile, r.a.notify
			if mode == "rotated" {
				r.a.notify.destination = "other"
			} else {
				r.a.notify.mode = mode
				r.a.notify.destination = "local"
			}
			r.reopen(p)
			notifyCount(t, r.a, "suppressed", 1)
			r.a.notify = orig
			r.reopen(p)
			noClaim(t, r.a, saiTime+15000)
		})
	}
	r := notificationRig(t, "disabled")
	triggerWarning(t, r)
	r.a.notify = notificationRig(t, "enabled").a.notify
	p := r.a.warnings.profile
	p.Mode = "experimental"
	r.reopen(p)
	r.at(11000)
	notifyCount(t, r.a, "all", 0)
}

func TestNotificationAdmin(t *testing.T) {
	a := notificationRig(t, "dry-run").a
	const origin = "https://monitor.example.test"
	mode := "dry-run"
	a.admin = adminAccess{origin: origin, secret: strings.Repeat("ab", 32), users: map[string]bool{"operator": true}}
	call := func(key, value, id string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", origin+"/api/v1/notifications/test", strings.NewReader(`{"mode":"`+mode+`","request_id":"`+id+`"}`))
		req.RemoteAddr = "127.0.0.1:5000"
		for k, v := range map[string]string{"Origin": origin, "X-Slopewatch-Proxy": a.admin.secret, "X-Slopewatch-User": "operator", "X-Slopewatch-Action": "notification-test", "Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"} {
			req.Header.Set(k, v)
		}
		if key != "" {
			req.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String(), want)
		}
		return w.Body.String()
	}
	id := "00000000-0000-0000-0000-000000000001"
	for k, v := range map[string]string{"Origin": "https://other.test", "Sec-Fetch-Site": "cross-site", "X-Slopewatch-User": "viewer", "X-Slopewatch-Proxy": "", "X-Slopewatch-Action": "experiment"} {
		call(k, v, id, 403)
	}
	call("Content-Type", "text/plain", id, 415)
	call("", "", "bad", 400)
	first := call("", "", id, 200)
	var receipt struct {
		Status string
		ID     int64
	}
	if json.Unmarshal([]byte(first), &receipt) != nil || receipt.Status != "dry-run" || receipt.ID == 0 || first != call("", "", id, 200) {
		t.Fatal(first)
	}
	call("", "", "00000000-0000-0000-0000-000000000002", 429)
	a.notify.mode = "disabled"
	call("", "", id, 409)
	notifyCount(t, a, "dry-run", 1)
	// Stale dry-run page after enabling external delivery must fail closed.
	enabled := notificationRig(t, "enabled").a
	enabled.admin = a.admin
	a = enabled
	call("", "", id, 409)
	mode = "enabled"
	call("", "", id, 200)
	notice := claimOne(t, a, now())
	if notice.Category != "test" || notice.Site != "" || notice.Transition != 0 {
		t.Fatal(notice)
	}
	if err := a.complete(t.Context(), *notice, a.notify.provider.send(t.Context(), notice.notification, now()), now()); err != nil {
		t.Fatal(err)
	}
	notifyCount(t, a, "delivered", 1)
	var count int
	if err := a.db.reader.QueryRow("SELECT (SELECT count(*) FROM warning_events)+(SELECT count(*) FROM warning_states)").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

// Exercise the storage boundary independently of the real evaluator tests.
func commitNotice(t *testing.T, a *app, previous *warningView, state string, at int64) *warningView {
	t.Helper()
	return commitSiteNotice(t, a, "lab-01", previous, state, at)
}
func commitSiteNotice(t *testing.T, a *app, site string, previous *warningView, state string, at int64) *warningView {
	t.Helper()
	v := &warningView{Site: site, Name: "Lab", Mode: a.warnings.profile.Mode, Summary: &siteSummary{Eligible: 1, Reporting: 1}, alerts: previous.alerts}
	v.State = state
	v.At = at
	v.Policy = "test-policy"
	v.Trigger = "score_warning"
	v.Confirmed = &candidate{Rule: v.Trigger, Target: state}
	c := warningChange{old: previous.confirmedWarning, view: v, kind: "transition", policy: warningPolicy{"test-policy", "{}"}, before: previous.alerts}
	if err := a.saveWarnings(t.Context(), []warningChange{c}); err != nil {
		t.Fatal(err)
	}
	return v
}
func TestNotificationPolicy(t *testing.T) {
	n := notifications{minimum: warning}
	for _, tc := range []struct{ from, to, want string }{
		{"UNASSESSED", "NORMAL", ""}, {"UNASSESSED", "WARNING", "escalation"}, {"UNASSESSED", "CRITICAL", "escalation"},
		{"NORMAL", "WATCH", ""}, {"WATCH", "WARNING", "escalation"}, {"WARNING", "CRITICAL", "escalation"},
		{"CRITICAL", "WARNING", "recovery"}, {"WARNING", "WATCH", ""}, {"WATCH", "NORMAL", "recovery"},
	} {
		c := warningChange{kind: "transition", view: &warningView{}}
		c.old.State = tc.from
		c.view.State = tc.to
		if n.transition(c) != "" {
			t.Fatal("unconfirmed")
		}
		c.view.Confirmed = &candidate{}
		if n.transition(c) != tc.want {
			t.Fatal(tc)
		}
		c.kind = "quality"
		if n.transition(c) != "" {
			t.Fatal("quality update")
		}
	}
	r := notificationRig(t, "dry-run")
	v := commitNotice(t, r.a, &warningView{}, "NORMAL", saiTime)
	v = commitNotice(t, r.a, v, "WATCH", saiTime+1000)
	v = commitNotice(t, r.a, v, "NORMAL", saiTime+2000)
	notifyCount(t, r.a, "all", 0)
	r.a.notify.minimum = watch
	v = commitNotice(t, r.a, v, "WATCH", saiTime+3000)
	commitNotice(t, r.a, v, "NORMAL", saiTime+4000)
	notifyCount(t, r.a, "dry-run", 2)
}
func TestNotificationSupersession(t *testing.T) {
	for _, accepted := range []bool{true, false} {
		a := notificationRig(t, "enabled").a
		v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
		first := claimOne(t, a, saiTime)
		if e := a.complete(t.Context(), *first, sendResult{problem: "Timeout"}, saiTime); e != nil {
			t.Fatal(e)
		}
		v = commitNotice(t, a, v, "CRITICAL", saiTime+1000)
		notifyCount(t, a, "suppressed", 1)
		item := claimOne(t, a, saiTime+2000)
		if item.State != "CRITICAL" {
			t.Fatal(item)
		}
		// The request was already in flight when the lower state committed.
		v = commitNotice(t, a, v, "WARNING", saiTime+3000)
		out := sendResult{problem: "Offline"}
		if accepted {
			out = sendResult{message: "234"}
		}
		if err := a.complete(t.Context(), *item, out, saiTime+3100); err != nil {
			t.Fatal(err)
		}
		if accepted {
			rec := claimOne(t, a, saiTime+3200)
			if rec.Category != "recovery" || rec.Previous != "CRITICAL" || rec.title() != "Recovery to WARNING" {
				t.Fatal(rec)
			}
			if err := a.complete(t.Context(), *rec, out, saiTime+3400); err != nil {
				t.Fatal(err)
			}
		} else {
			noClaim(t, a, saiTime+3200)
		}
		v = commitNotice(t, a, v, "WATCH", saiTime+5000)
		v = commitNotice(t, a, v, "NORMAL", saiTime+6000)
		if accepted {
			normal := claimOne(t, a, saiTime+7500)
			if normal.State != "NORMAL" {
				t.Fatal(normal)
			}
			if err := a.complete(t.Context(), *normal, out, saiTime+7600); err != nil {
				t.Fatal(err)
			}
			notifyCount(t, a, "delivered", 3)
		} else {
			noClaim(t, a, saiTime+7500)
			notifyCount(t, a, "suppressed", 4)
		}
		v = commitNotice(t, a, v, "WATCH", saiTime+9000)
		commitNotice(t, a, v, "NORMAL", saiTime+10000)
		noClaim(t, a, saiTime+30000)
	}
}
func TestNotificationRetriesAndExpiry(t *testing.T) {
	a := notificationRig(t, "enabled").a
	v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	item := claimOne(t, a, saiTime)
	if err := a.complete(t.Context(), *item, sendResult{problem: "Rate limit", pause: 45000}, saiTime); err != nil {
		t.Fatal(err)
	}
	v = commitNotice(t, a, v, "CRITICAL", saiTime+1000)
	noClaim(t, a, saiTime+40000)
	at := saiTime + 45000
	for i := 0; i <= len(retrySeconds); i++ {
		item = claimOne(t, a, at)
		if item.State != "CRITICAL" || !strings.Contains(string(discordBody(item.notification, at)), "Delayed") {
			t.Fatal(item)
		}
		if err := a.complete(t.Context(), *item, sendResult{problem: "Timeout"}, at); err != nil {
			t.Fatal(err)
		}
		if i < len(retrySeconds) {
			at += retrySeconds[i] * 1200
		}
	}
	notifyCount(t, a, "failed", 1)
	noClaim(t, a, at+60000)
	v = commitNotice(t, a, v, "NORMAL", at+61000)
	v = commitNotice(t, a, v, "WARNING", at+70000)
	noClaim(t, a, at+70000+a.notify.maxAge)
	notifyCount(t, a, "expired", 1)
	if e := a.db.prune(at + 50*day); e != nil {
		t.Fatal(e)
	}
	notifyCount(t, a, "all", 0)
}
func TestNotificationHealth(t *testing.T) {
	r := notificationRig(t, "dry-run")
	a := r.a
	a.notify.retained = true
	a.notify.restored = true
	a.notify.lossDelay = 20000
	v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	v.Confirmed = nil
	v.Origins = map[string]int{"station/T": 1}
	v.Recovery = &recoveryInfo{Blockers: []releaseBlock{{Code: "original_source_missing", Node: "station", Channel: "T"}}}
	v.Summary = &siteSummary{Eligible: 1, State: "unavailable", LastValid: saiTime, Maintenance: 1}
	update := func(i int64) {
		t.Helper()
		old := v.alerts
		v.At = saiTime + i*1000
		v.alerts = a.notify.health(old, v, "")
		if v.alerts.changed(old) {
			c := warningChange{old: v.confirmedWarning, view: v, before: old}
			if err := a.saveWarnings(t.Context(), []warningChange{c}); err != nil {
				t.Fatal(err)
			}
		}
	}
	update(1)
	update(25)
	v.Summary.Maintenance = 0
	update(26)
	update(34)
	notifyCount(t, a, "all", 1)
	update(42)
	update(47)
	update(55)
	notifyCount(t, a, "all", 3)
	r.reopen(a.warnings.profile)
	if s := a.warnings.published.Load().sites["lab-01"].alerts; !s.held || !s.lost {
		t.Fatal("episode lost on restart")
	}
	v.Summary.Reporting = 1
	v.Summary.State = "available"
	v.Recovery = &recoveryInfo{}
	update(56)
	update(72)
	update(80)
	notifyCount(t, a, "all", 4)
	body := request(t, a, "notifications", 200)
	for _, s := range []string{"Evidence restored", "WARNING retained", "Site telemetry unavailable", "station/T"} {
		if !strings.Contains(body, s) {
			t.Fatal(body)
		}
	}
}

func TestNotificationDoesNotBlockMonitoring(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	r.end = now() - 11000
	triggerWarning(t, r)
	started := make(chan struct{})
	a.notify.provider = mockDelivery(func(ctx context.Context, x notification, at int64) sendResult {
		close(started)
		<-ctx.Done()
		return sendResult{problem: "Interrupted"}
	})
	done := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go a.runNotifications(ctx, done)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker blocked")
	}
	r.tick(11, 5.5)
	if err := a.db.sampleWarnings(ctx, a.warnings.published.Load()); err != nil {
		t.Fatal(err)
	}
	request(t, a, "notifications", 200)
	request(t, a, "warnings", 200)
	if ctx.Err() != nil {
		t.Fatal("delivery stalled monitoring")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown stalled")
	}
	notifyCount(t, a, "retrying", 1)
}

func TestNotificationUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prior.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	for i := 1; i <= 7; i++ {
		script, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = old.Exec(string(script)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = old.Exec(`INSERT INTO warning_policies VALUES('old','{}');
 INSERT INTO warning_events(site,at,kind,policy,detail) VALUES('lab-01',123,'transition','old','{"previous_state":"NORMAL","state":"CRITICAL"}');
 INSERT INTO warning_states VALUES('lab-01',123,'{"state":"CRITICAL","last_transition_id":1,"policy_digest":"old"}');`); err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	r := notificationRig(t, "enabled")
	db, err := openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer db.close()
	r.a.db = db
	if err = r.a.initWarnings(t.Context(), r.a.warnings.profile); err != nil {
		t.Fatal(err)
	}
	var version int
	if err = db.reader.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 8 || r.count() != 1 {
		t.Fatal(version, err)
	}
	if v := r.a.warnings.published.Load().sites["lab-01"]; v.State != "CRITICAL" || v.Transition != 1 {
		t.Fatal("changed historical state")
	}
	r.at(0)
	notifyCount(t, r.a, "all", 0)
}

func TestNotificationLoopback(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	r.end = now() - 11000
	triggerWarning(t, r)
	p := a.warnings.profile
	r.reopen(p)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(req.Body)
		if strings.Contains(string(b), "Decision #") || !strings.Contains(string(b), "Experimental monitoring · lab-01 · #1") ||
			!strings.Contains(string(b), "5.50°") || !strings.Contains(string(b), "5.00°") || req.URL.Query().Get("wait") != "true" {
			t.Error("decision snapshot missing")
		}
		io.WriteString(w, `{"id":"10000000000000001"}`)
	}))
	defer server.Close()
	d := newDiscord(server.URL + "/webhook")
	d.client.Transport = server.Client().Transport
	a.notify.provider = d
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	go a.runNotifications(ctx, done)
	defer func() { cancel(); <-done }()
	for {
		var status string
		if err := a.db.reader.QueryRow("SELECT status FROM notifications").Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "delivered" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("no provider receipt", status)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate delivery")
	}
	if !strings.Contains(request(t, a, "warnings/history?site=lab-01", 200), `"status":"delivered"`) {
		t.Fatal("receipt missing from transition")
	}
}

func TestNotificationDataLossDuringMaintenance(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	a.notify.lossDelay = 15000
	r.series(-65, 0, 0)
	r.at(0)
	for i := 1; i < 96; i++ {
		r.at(int64(i) * 1000)
	}
	notifyCount(t, a, "pending", 1)
	// A queued operational notice has to wait until there is a fresh site
	// assessment after restart, then respect newly active maintenance.
	r.reopen(a.warnings.profile)
	noClaim(t, a, saiTime+96000)
	notifyCount(t, a, "pending", 1)
	_, err := a.maintain(t.Context(), "start", r.template.node, maintenanceInput{Duration: "6h", Reason: "Test interval"}, "", saiTime+96000)
	if err != nil {
		t.Fatal(err)
	}
	r.at(97000)
	noClaim(t, a, saiTime+104000)
	notifyCount(t, a, "suppressed", 1)
}
