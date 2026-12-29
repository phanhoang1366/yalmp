package main

import "testing"

func completeNotice(t *testing.T, a *app, item *deliveryAttempt, result sendResult, at int64) {
	t.Helper()
	if err := a.complete(t.Context(), *item, result, at); err != nil {
		t.Fatal(err)
	}
}
func acceptNotice(t *testing.T, a *app, at int64, category string) {
	t.Helper()
	x := claimOne(t, a, at)
	if x.Category != category {
		t.Fatalf("expected %s, got %s", category, x.Category)
	}
	completeNotice(t, a, x, a.notify.provider.send(t.Context(), x.notification, at), at)
}
func pruneNotices(t *testing.T, a *app, at int64) {
	t.Helper()
	if err := a.db.prune(at); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationReceiptRetention(t *testing.T) {
	for _, cleanup := range []bool{false, true} {
		t.Run(map[bool]string{false: "control", true: "pruned"}[cleanup], func(t *testing.T) {
			a := notificationRig(t, "enabled").a
			v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
			acceptNotice(t, a, saiTime, "escalation")
			later := saiTime + int64(a.db.days)*day + 1000
			if cleanup {
				pruneNotices(t, a, later)
			}
			commitNotice(t, a, v, "NORMAL", later)
			acceptNotice(t, a, later, "recovery")
			notifyCount(t, a, "delivered", 2)
			pruneNotices(t, a, later+int64(a.db.days)*day+1)
			notifyCount(t, a, "all", 0)
		})
	}
}

func TestNotificationLongEpisode(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	episode := v.Transition
	acceptNotice(t, a, saiTime, "escalation")
	v = commitNotice(t, a, v, "CRITICAL", saiTime+1000)
	acceptNotice(t, a, saiTime+1000, "escalation")
	later := saiTime + int64(a.db.days+1)*day
	for range 3 {
		pruneNotices(t, a, later)
	}
	notifyCount(t, a, "all", 1)
	// Restore from disk with no live evidence. A retained warning still
	// needs its original receipt even after the higher escalation is over.
	r.reopen(a.warnings.profile)
	v = r.at(later - saiTime)
	if v.Supported || v.State != "CRITICAL" || v.alerts.episode != episode {
		t.Fatal(v.State, v.alerts)
	}
	v = commitNotice(t, a, v, "WARNING", later+1000)
	acceptNotice(t, a, later+1000, "recovery")
	v = commitNotice(t, a, v, "WATCH", later+2000)
	noClaim(t, a, later+2000)
	later += int64(a.db.days+1) * day
	pruneNotices(t, a, later)
	notifyCount(t, a, "delivered", 1)
	v = commitNotice(t, a, v, "NORMAL", later)
	if v.alerts.episode != 0 {
		t.Fatal("checkpoint did not close")
	}
	pruneNotices(t, a, later)
	notifyCount(t, a, "pending", 1)
	item := claimOne(t, a, later)
	pruneNotices(t, a, later)
	notifyCount(t, a, "delivered", 1)
	completeNotice(t, a, item, sendResult{problem: "Temporary outage"}, later)
	pruneNotices(t, a, later)
	notifyCount(t, a, "retrying", 1)
	r.reopen(a.warnings.profile)
	pruneNotices(t, a, later+10000)
	retry := claimOne(t, a, later+10000)
	if retry.ID != item.ID || retry.attempts != 2 || retry.State != "NORMAL" {
		t.Fatal(retry)
	}
	completeNotice(t, a, retry, sendResult{message: "789"}, later+10000)
	pruneNotices(t, a, later+10001)
	notifyCount(t, a, "delivered", 1) // Only the recent recovery remains.
	pruneNotices(t, a, later+int64(a.db.days+1)*day)
	notifyCount(t, a, "all", 0)
}

func TestNotificationReceiptIsolation(t *testing.T) {
	for _, tc := range []struct{ name, change string }{
		{"lost history", "DELETE FROM notifications"},
		{"different destination", "UPDATE notifications SET destination='other'"},
		{"different site", "UPDATE notifications SET site='another-site'"},
		{"different episode", "UPDATE notifications SET episode=episode+1"},
		{"test", "UPDATE notifications SET category='test'"},
		{"dry run", "UPDATE notifications SET status='dry-run'"},
		{"failed", "UPDATE notifications SET status='failed'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := notificationRig(t, "enabled").a
			v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
			acceptNotice(t, a, saiTime, "escalation")
			if _, err := a.db.writer.Exec(tc.change); err != nil {
				t.Fatal(err)
			}
			commitNotice(t, a, v, "NORMAL", saiTime+1)
			noClaim(t, a, saiTime+1)
			var reason string
			if err := a.db.reader.QueryRow("SELECT error FROM notifications WHERE category='recovery' AND status='suppressed'").Scan(&reason); err != nil || reason != "No accepted escalation for this episode" {
				t.Fatal(reason, err)
			}
			pruneNotices(t, a, saiTime+int64(a.db.days+1)*day)
			notifyCount(t, a, "all", 0)
		})
	}
}

func TestNotificationReceiptRetryAndNewEpisode(t *testing.T) {
	a := notificationRig(t, "enabled").a
	v := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	first := claimOne(t, a, saiTime)
	completeNotice(t, a, first, sendResult{problem: "Timeout"}, saiTime)
	acceptNotice(t, a, saiTime+10000, "escalation")
	later := saiTime + int64(a.db.days+1)*day
	pruneNotices(t, a, later)
	v = commitNotice(t, a, v, "NORMAL", later)
	acceptNotice(t, a, later, "recovery")
	// Leave the prior successful receipt in place for the next claim.
	v = commitNotice(t, a, v, "WARNING", later+1)
	item := claimOne(t, a, later+1)
	completeNotice(t, a, item, sendResult{problem: "Rejected", permanent: true}, later+1)
	v = commitNotice(t, a, v, "NORMAL", later+2)
	noClaim(t, a, later+2)
	notifyCount(t, a, "suppressed", 1)
	notifyCount(t, a, "failed", 1)
	// A pending escalation is also insufficient.
	v = commitNotice(t, a, v, "WARNING", later+3)
	commitNotice(t, a, v, "NORMAL", later+4)
	noClaim(t, a, later+4)
	notifyCount(t, a, "suppressed", 3)
}

func TestNotificationReceiptIndependentSites(t *testing.T) {
	a := notificationRig(t, "enabled").a
	a.inventory.Sites = append(a.inventory.Sites, site{ID: "second", Name: "Second", Nodes: []member{{ID: "probe", Role: "stationary"}}})
	if err := a.initWarnings(t.Context(), a.warnings.profile); err != nil {
		t.Fatal(err)
	}
	first := commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	acceptNotice(t, a, saiTime, "escalation")
	second := commitSiteNotice(t, a, "second", &warningView{}, "CRITICAL", saiTime+1)
	acceptNotice(t, a, saiTime+1, "escalation")
	later := saiTime + int64(a.db.days+1)*day
	pruneNotices(t, a, later)
	notifyCount(t, a, "delivered", 2)
	commitNotice(t, a, first, "NORMAL", later)
	// Expiry of the first site's recovery releases only its own receipt.
	noClaim(t, a, later+a.notify.maxAge)
	notifyCount(t, a, "expired", 1)
	later += int64(a.db.days+1) * day
	pruneNotices(t, a, later)
	notifyCount(t, a, "all", 1)
	commitSiteNotice(t, a, "second", second, "NORMAL", later)
	acceptNotice(t, a, later, "recovery")
}

func TestNotificationReceiptAdministrativeReset(t *testing.T) {
	r := notificationRig(t, "enabled")
	a := r.a
	triggerWarning(t, r)
	acceptNotice(t, a, saiTime+10000, "escalation")
	later := int64(a.db.days+1) * day
	r.maintenance("start", r.template.node, later)
	r.at(later + 1000)
	pruneNotices(t, a, saiTime+later+1000)
	notifyCount(t, a, "delivered", 1)
	if _, err := r.resetAt(r.resetInput(), later+2000); err != nil {
		t.Fatal(err)
	}
	pruneNotices(t, a, saiTime+later+2000)
	notifyCount(t, a, "all", 0)
}

func TestNotificationReceiptConfigurationChange(t *testing.T) {
	for _, change := range []string{"disabled", "rotated", "dry-run"} {
		t.Run(change, func(t *testing.T) {
			r := notificationRig(t, "enabled")
			a := r.a
			old := a.notify
			commitNotice(t, a, &warningView{}, "WARNING", saiTime)
			acceptNotice(t, a, saiTime, "escalation")
			switch change {
			case "disabled":
				a.notify = notifications{}
			case "rotated":
				a.notify.destination = "replacement"
			case "dry-run":
				a.notify = notifications{mode: "dry-run", destination: "local"}
			}
			r.reopen(a.warnings.profile)
			a.notify = old
			r.reopen(a.warnings.profile)
			v := a.warnings.published.Load().sites["lab-01"]
			if v.alerts.episode != 0 {
				t.Fatal("old destination remained authorized")
			}
			commitNotice(t, a, v, "NORMAL", saiTime+1)
			noClaim(t, a, saiTime+1)
			notifyCount(t, a, "all", 1)
			pruneNotices(t, a, saiTime+int64(a.db.days+1)*day)
			notifyCount(t, a, "all", 0)
		})
	}
}
