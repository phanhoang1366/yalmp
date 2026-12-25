package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Run a real evaluator with controlled ticks, without an HTTP client.
func TestLiveTimeline(t *testing.T) {
	ctx := context.Background()
	r := buildRig(t, "ios_motion", saiTime)
	r.series(-65, 15, 5.2)
	w := r.a.warnings
	tick := func(i int64) {
		ch := make(chan time.Time)
		close(ch)
		w.loop(ctx, r.a, func() time.Time { return time.UnixMilli(r.end + i) }, ch)
	}
	tick(0)
	for i := 1; i <= 10; i++ {
		r.at(int64(i) * 1000)
	}
	tick(11000)
	if w.sampleErrors.Load() != 0 || w.lastSample.Load() != r.end+11000 || r.count() != 1 {
		t.Fatal("missing live sample or transition")
	}
	tick(30000)
	read := func(site string, start int64) string {
		return request(t, r.a, fmt.Sprintf("warnings/timeline?site=%s&from=%d&to=%d", site, r.end+start, r.end+40000), 200)
	}
	var result struct {
		Samples     [][]any
		Policies    []string
		Transitions []timelineEvent
	}
	before := read("lab-01", 0)
	if err := json.Unmarshal([]byte(before), &result); err != nil || len(result.Samples) != 3 || len(result.Policies) != 1 || len(result.Transitions) != 1 {
		t.Fatal(err, before)
	}
	if result.Transitions[0].State != "CRITICAL" || result.Transitions[0].Rule != "inclination_critical" || result.Samples[0][1] != nil || result.Samples[0][2].(float64) <= 0 || result.Samples[2][3] != float64(0) {
		t.Fatal(before)
	}
	// Capture and publish late data, then repeat the sample within its bucket.
	late := r.sample(20, 0)
	late.seen = r.end + 30000
	put(t, r.a.db, late)
	tick(30200)
	if read("lab-01", 0) != before {
		t.Fatal("history rewritten")
	}
	var anchor struct{ Transitions []timelineEvent }
	if err := json.Unmarshal([]byte(read("lab-01", 20000)), &anchor); err != nil || len(anchor.Transitions) != 1 || anchor.Transitions[0].ID != result.Transitions[0].ID {
		t.Fatal("state anchor missing", err)
	}
	if err := json.Unmarshal([]byte(read("other", 0)), &result); err != nil || len(result.Samples) != 0 || len(result.Transitions) != 0 {
		t.Fatal("mixed sites", err)
	}
	if err := r.a.db.prune(r.end + 40*day); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(read("lab-01", 0)), &result); err != nil || len(result.Samples) != 0 || len(result.Transitions) != 1 {
		t.Fatal("sample TTL changed durable decisions", err)
	}
	for _, q := range []string{"", "site=lab-01&from=1", "site=bad/name&from=1&to=2", "site=x&from=-1&to=1", "site=x&from=2&to=2", "site=x&from=0&to=86400001"} {
		request(t, r.a, "warnings/timeline?"+q, 400)
	}
}

func TestTimelineFailureIndependent(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	r.series(-65, 10, 5.2)
	for i := 0; i < 10; i++ {
		r.at(int64(i) * 1000)
	}
	if _, e := r.a.db.writer.Exec("CREATE TRIGGER sample_fail BEFORE INSERT ON warning_samples BEGIN SELECT RAISE(ABORT,'sample failure'); END"); e != nil {
		t.Fatal(e)
	}
	w := r.a.warnings
	closed := make(chan time.Time)
	close(closed)
	w.loop(context.Background(), r.a, func() time.Time { return time.UnixMilli(r.end + 10000) }, closed)
	if w.sampleErrors.Load() != 1 || w.lastSample.Load() != 0 || w.published.Load().failure != "" || r.count() != 1 {
		t.Fatal("sampling affected warning persistence")
	}
}

func TestWarningDisplaySnapshot(t *testing.T) {
	r := buildRig(t, "ios_motion", now()-100)
	r.series(-65, 0, 3.2)
	v := r.at(now() - r.end)
	var cached siteReport
	if e := json.Unmarshal([]byte(request(t, r.a, "sites?cached=1", 200)), &cached); e != nil || cached.At != v.At || cached.SAI["lab-01"].Observed != v.Result.Observed {
		t.Fatal("dashboard recomputed the evaluator snapshot", e)
	}
	site := r.a.inventory.Sites[0]
	site.Timezone = "Asia/Ho_Chi_Minh"
	policy, e := r.a.policyFor(r.a.warnings.profile, site)
	if e != nil || policy.digest != v.Policy {
		t.Fatal("display timezone changed policy", e)
	}
	p := scoringProfile(t)
	p.Weights["S"] = .3
	p.LevelFraction = .6
	level, trend := 70., 20.
	f := p.soilFeature(saiMetric{Score: &level, Available: true}, saiMetric{Score: &trend, Available: true}, nil)
	a, b := f.Parts["level"], f.Parts["trend"]
	nearSAI(t, a.PartContribution, 12.6)
	nearSAI(t, b.PartContribution, 2.4)
	nearSAI(t, f.Contribution, 15)
	f = p.soilFeature(saiMetric{Score: &level, Available: true}, missingMetric("S_trend", "insufficient_history"), nil)
	if f.Parts["trend"].PartContribution != nil || f.Score != nil {
		t.Fatal("missing trend counted")
	}
	nearSAI(t, f.Contribution, 12.6)
}
