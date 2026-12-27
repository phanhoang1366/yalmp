package main

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func (r *warningRig) maintenance(action, node string, offset int64) {
	r.t.Helper()
	_, err := r.a.maintain(r.t.Context(), action, node, maintenanceInput{Duration: "1h"}, "", r.end+offset)
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *warningRig) resetInput() warningResetInput {
	s := r.a.warnings.published.Load()
	return warningResetInput{Token: s.resetToken(r.a.inventory.Sites[0], s.at), Reason: "Replaced mount", Confirm: true}
}

func (r *warningRig) resetAt(in warningResetInput, offset int64) (*warningView, error) {
	return r.a.resetWarning(r.t.Context(), r.a.inventory.Sites[0], "operator", in, func() int64 { return r.end + offset })
}

func TestWarningResetHTTP(t *testing.T) {
	r := buildRig(t, "gateway_motion", now()-12000)
	triggerWarning(t, r)
	a := r.a
	const origin = "https://monitor.example.test"
	a.admin = adminAccess{origin, strings.Repeat("ab", 32), map[string]bool{"operator": true}}
	h := a.handler()
	call := func(method, path, body string, change map[string]string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, origin+"/api/v1/warnings"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5555"
		for k, v := range map[string]string{"Origin": origin, "X-Slopewatch-Proxy": a.admin.secret, "X-Slopewatch-User": "operator", "X-Slopewatch-Action": "warning-reset", "Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"} {
			req.Header.Set(k, v)
		}
		for k, v := range change {
			req.Header.Set(k, v)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("wanted %d, got %d %s", want, out.Code, out.Body.String())
		}
		return out.Body.String()
	}
	const path = "/lab-01/reset"
	const fake = `{"token":"old","confirm":true,"reason":"Testing"}`
	call("POST", path, fake, nil, 409)
	call("POST", "/missing/reset", fake, nil, 404)
	r.maintenance("start", r.template.node, 11000)
	r.at(now() - r.end)
	viewer := map[string]string{"X-Slopewatch-User": "reader"}
	if strings.Contains(call("GET", "", "", viewer, 200), "reset_tokens") {
		t.Fatal("viewer received reset controls")
	}
	var response struct {
		Tokens map[string]string `json:"reset_tokens"`
	}
	if e := json.Unmarshal([]byte(call("GET", "", "", nil, 200)), &response); e != nil || response.Tokens["lab-01"] == "" {
		t.Fatal(e, response)
	}
	in := warningResetInput{Token: response.Tokens["lab-01"], Confirm: true, Reason: "  Retired old mount  "}
	body := encode(in)
	for k, v := range map[string]string{"Origin": "https://other.test", "Sec-Fetch-Site": "cross-site", "X-Slopewatch-Action": "maintenance", "X-Slopewatch-User": "reader", "X-Slopewatch-Proxy": ""} {
		call("POST", path, body, map[string]string{k: v}, 403)
	}
	call("POST", path, body, map[string]string{"Content-Type": "text/plain"}, 415)
	for _, bad := range []string{`{}`, body + "{}", strings.Replace(body, "true", "false", 1), `{"actor":"reader",` + body[1:], strings.Repeat(" ", 2100) + body} {
		call("POST", path, bad, nil, 400)
	}
	for _, why := range []string{"", "   ", "one\ntwo", strings.Repeat("đ", 161)} {
		in.Reason = why
		call("POST", path, encode(in), nil, 400)
	}
	call("POST", path, fake, nil, 409)
	if r.count() != 1 {
		t.Fatal("invalid request changed warning")
	}
	if !strings.Contains(call("POST", path, body, nil, 200), `"state":"UNASSESSED"`) {
		t.Fatal("wrong reset state")
	}
	call("POST", path, body, nil, 409)
	if r.count() != 2 {
		t.Fatal("repeated reset")
	}
	history := call("GET", "/history?site=lab-01", "", nil, 200)
	for _, field := range []string{`"actor":"operator"`, `"reason":"Retired old mount"`, `"previous_state":"CRITICAL"`, `"candidate"`, `"previous_required_sources"`, `"maintenance_ids"`} {
		if !strings.Contains(history, field) {
			t.Fatal("missing audit field", field)
		}
	}
	redacted := call("GET", "/history?site=lab-01", "", viewer, 200)
	if !strings.Contains(redacted, `"reset":`) || strings.Contains(redacted, "Retired old mount") || strings.Contains(redacted, `"actor"`) {
		t.Fatal("bad reader audit")
	}
}

func TestWarningResetMaintenance(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	triggerWarning(t, r)
	a := r.a
	other := fixture(t, "gateway_motion")
	put(t, a.db, other)
	s := &a.inventory.Sites[0]
	s.Nodes = append(s.Nodes, member{ID: other.node, Role: "portable", Installation: "board-2"})
	r.reopen(a.warnings.profile)
	r.maintenance("start", r.template.node, 11000)
	if v := r.at(12000); v.State != "CRITICAL" || r.resetInput().Token != "" {
		t.Fatal("partial pause")
	}
	r.maintenance("start", other.node, 12500)
	r.at(13000)
	in := r.resetInput()
	if in.Token == "" {
		t.Fatal("missing token")
	}
	reject := func(at int64) {
		t.Helper()
		if _, e := r.resetAt(in, at); e != resetConflict || r.count() != 1 {
			t.Fatal("reset accepted", e)
		}
	}
	reject(12999)
	reject(13000 + a.warnings.profile.Stall + 1)
	r.maintenance("end", other.node, 13100)
	reject(13200) // Still paused in the last evaluator snapshot.
	r.maintenance("start", other.node, 13300)
	reject(13400)
	r.at(13500)
	reject(13600)
	in = r.resetInput()
	r.at(3610999)
	calls := 0
	_, err := a.resetWarning(t.Context(), *s, "operator", in, func() int64 { calls++; return r.end + 3610998 + int64(calls) })
	if err != resetConflict || calls != 2 || r.count() != 1 {
		t.Fatal("expiry before commit", calls, err)
	}
	reject(3611000)
}

func TestWarningResetFreshEvidence(t *testing.T) {
	r := notificationRig(t, "enabled")
	triggerWarning(t, r)
	a := r.a
	if _, err := a.db.writer.Exec("UPDATE baselines SET stop=?", r.end+11000); err != nil {
		t.Fatal(err)
	}
	laboratoryBaseline(t, a, "lab-01", r.end+11000)
	r.series(12, 80, 0)
	before := r.at(80000)
	if !slices.Contains(before.Blocked, "baseline_changed:iphone6s-01/T") {
		t.Fatal(before.Blocked)
	}
	r.maintenance("start", r.template.node, 80100)
	r.series(81, 145, 0)
	paused := r.at(145000)
	if paused.State != "CRITICAL" || paused.Transition != before.Transition {
		t.Fatal("maintenance cleared the warning")
	}
	in := r.resetInput()
	v, err := r.resetAt(in, 145100)
	if err != nil {
		t.Fatal(err)
	}
	if v.State != "UNASSESSED" || v.Transition <= before.Transition || v.Supported || v.Recovery != nil || len(v.Candidates) != 0 || v.Confirmed != nil || len(v.Origins) != 0 || v.LastSupport != 0 || v.LastEvidence != 0 || v.alerts != (noticeState{}) {
		t.Fatal(v.warningDecision)
	}
	if paused.State != "CRITICAL" || len(paused.Origins) == 0 {
		t.Fatal("mutated published history")
	}
	notifyCount(t, a, "suppressed", 1)
	noClaim(t, a, r.end+145200)
	r.reopen(a.warnings.profile)
	if v = r.at(146000); v.State != "UNASSESSED" || v.Trigger != "administrative_reset" || v.alerts.episode != 0 || r.resetInput().Token != "" {
		t.Fatal("failed restart", v.warningDecision)
	}
	timeline, e := a.db.timeline(t.Context(), "lab-01", r.end, r.end+146000)
	if e != nil {
		t.Fatal(e)
	}
	marks := timeline["transitions"].([]timelineEvent)
	if len(marks) != 2 || marks[1].Rule != "administrative_reset" || marks[1].State != "UNASSESSED" || marks[1].ID != v.Transition {
		t.Fatal(marks)
	}
	r.maintenance("end", r.template.node, 146100)
	if v = r.at(146200); len(v.Candidates) != 0 || len(v.Clocks) != 0 {
		t.Fatal("maintenance evidence leaked", v.warningDecision)
	}
	r.series(147, 211, 0)
	v = r.at(211000)
	if len(v.Candidates) != 1 || v.Candidates[0].Rule != "initial_normal" || v.Candidates[0].Elapsed != 0 || v.Clocks[r.template.node+"/T"].Revision != 2 {
		t.Fatal(v.warningDecision, v.Clocks)
	}
	for i := 212; i < 241; i++ {
		if v = r.tick(i, 0); v.State != "UNASSESSED" {
			t.Fatal("early normal", v.warningDecision)
		}
	}
	if v = r.tick(241, 0); v.State != "NORMAL" || v.Trigger != "initial_normal" {
		t.Fatal(v.warningDecision)
	}
	notifyCount(t, a, "all", 1)
	r.maintenance("start", r.template.node, 241100)
	r.at(242000)
	if r.resetInput().Token != "" {
		t.Fatal("NORMAL resettable")
	}
}

func TestWarningResetRollbackAndConcurrency(t *testing.T) {
	r := notificationRig(t, "enabled")
	triggerWarning(t, r)
	a := r.a
	r.maintenance("start", r.template.node, 11000)
	paused := r.at(12000)
	in := r.resetInput()
	if _, err := a.db.writer.Exec(`CREATE TRIGGER reject_reset BEFORE DELETE ON notification_sites
 BEGIN SELECT RAISE(ABORT,'simulated failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.resetAt(in, 12100); err == nil || r.count() != 1 || a.warnings.published.Load().sites["lab-01"] != paused {
		t.Fatal("partial reset", err)
	}
	if saved, e := a.db.loadConfirmed(t.Context(), "lab-01"); e != nil || saved.State != "CRITICAL" {
		t.Fatal(e, saved)
	}
	notifyCount(t, a, "pending", 1)
	if _, e := a.db.writer.Exec("DROP TRIGGER reject_reset"); e != nil {
		t.Fatal(e)
	}
	result := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := r.resetAt(in, 12200); result <- err }()
	}
	r.at(12200)
	first, second := <-result, <-result
	if !(first == nil && second == resetConflict || second == nil && first == resetConflict) || r.count() != 2 || r.at(12300).State != "UNASSESSED" {
		t.Fatal(first, second, r.count())
	}
	notifyCount(t, a, "suppressed", 1)
}

func TestWarningResetDuringExperiment(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	f := startAnalysis(t, a, "EXP-06")
	f.action(0, "marker", "Transient impact", 0, nil, "")
	triggerWarning(t, r)
	f.action(10500, "marker", "Return to baseline", 0, nil, "")
	item := claimOne(t, a, r.end+10700)
	r.maintenance("start", r.template.node, 11000)
	r.at(12000)
	if _, err := r.resetAt(r.resetInput(), 12100); err != nil {
		t.Fatal(err)
	}
	if err := a.complete(t.Context(), *item, sendResult{message: "12345"}, r.end+12200); err != nil {
		t.Fatal(err)
	}
	notifyCount(t, a, "delivered", 1)
	f.action(18000, "finish", "", 0, nil, "")
	report := f.report()
	w := report.Warnings
	if len(w.Decisions) != 2 || w.Decisions[1].Kind != "reset" || w.Decisions[1].Candidate != nil || w.Transitions != 1 || w.StateMS["CRITICAL"] != 2100 || w.stateAt(r.end+12500) != "UNASSESSED" || report.Trials[1].Recoveries != 0 || report.Trials[1].TransitionMS != nil {
		t.Fatal(w, report.Trials)
	}
	// The next real escalation must still qualify, even without an intervening NORMAL.
	r.maintenance("end", r.template.node, 19000)
	r.series(20, 85, 5.5)
	r.at(85000)
	for i := 86; i <= 95; i++ {
		r.tick(i, 5.5)
	}
	latest := a.warnings.published.Load().sites["lab-01"]
	if latest.State != "CRITICAL" || latest.alerts.episode != latest.Transition || latest.Transition <= item.Transition {
		t.Fatal(latest.warningDecision, latest.alerts)
	}
	notifyCount(t, a, "all", 2)
	notifyCount(t, a, "pending", 1)
}

func TestWarningResetElevatedLevels(t *testing.T) {
	for _, scenario := range []struct {
		state   string
		tilt    float64
		seconds int
	}{{"WATCH", 1.4, 30}, {"WARNING", 3.2, 10}, {"CRITICAL", 5.2, 10}} {
		t.Run(scenario.state, func(t *testing.T) {
			r := notificationRig(t, "dry-run")
			r.series(-65, 0, scenario.tilt)
			r.at(0)
			for i := 1; i <= scenario.seconds; i++ {
				r.tick(i, scenario.tilt)
			}
			r.maintenance("start", r.template.node, 31000)
			v := r.at(32000)
			if v.State != scenario.state {
				t.Fatal(v.State)
			}
			if v, e := r.resetAt(r.resetInput(), 32100); e != nil || v.State != "UNASSESSED" {
				t.Fatal(e, v)
			}
			want := 1
			if scenario.state == "WATCH" {
				want = 0
			}
			notifyCount(t, r.a, "all", want)
		})
	}
}
