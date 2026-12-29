package main

import (
	"bytes"
	"encoding/json"
	"slopewatch/internal/calibration"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func discordFeature(id string, value float64) saiFeature {
	return saiFeature{Node: id, saiMetric: saiMetric{Value: numeric(value), Available: true}}
}

func discordChange(t *testing.T, from, to, rule string) warningChange {
	t.Helper()
	p := warningLab(t)
	policy, err := json.Marshal(object{"warning": p})
	if err != nil {
		t.Fatal(err)
	}
	v := &warningView{Site: "lab-01", Name: "Experimental slope", Profile: p.ID, Version: p.Version}
	v.State, v.Trigger, v.Policy = to, rule, "frozen"
	v.At, v.Transition = saiTime, 2232
	v.Confirmed = &candidate{Target: to, Rule: rule}
	v.Result = saiResult{Profile: p.Scoring, Version: p.ScoringVersion, Features: map[string]saiFeature{}}
	return warningChange{kind: "transition", old: confirmedWarning{State: from}, view: v, policy: warningPolicy{"frozen", string(policy)}}
}

func rendered(t *testing.T, x notification) discordEmbed {
	t.Helper()
	var body struct {
		Embeds   []discordEmbed `json:"embeds"`
		Mentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(discordBody(x, x.At), &body); err != nil || len(body.Embeds) != 1 ||
		body.Mentions.Parse == nil || len(body.Mentions.Parse) > 0 {
		t.Fatal("invalid payload", err, body)
	}
	return body.Embeds[0]
}

func fieldText(e discordEmbed, name string) string {
	for _, f := range e.Fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

func TestDiscordDirectionAndColor(t *testing.T) {
	for _, tc := range []struct {
		from, to, category, direction string
		color                         int
	}{
		{"NORMAL", "WARNING", "escalation", "Escalation", 0xe67e22},
		{"WARNING", "CRITICAL", "escalation", "Escalation", 0xe74c3c},
		{"CRITICAL", "WARNING", "recovery", "Recovering", 0xe67e22},
		{"WARNING", "WATCH", "recovery", "Recovering", 0xf1c40f},
		{"WATCH", "NORMAL", "recovery", "Recovered", 0x2ecc71},
		{"", "WARNING", "retained", "Warning retained", 0xe67e22},
		{"", "CRITICAL", "restored", "Evidence restored", 0xe74c3c},
		{"", "UNASSESSED", "loss", "Assessment unavailable", 0x95a5a6},
	} {
		x := notification{At: saiTime, ID: 5, Site: "lab-01", Name: "Experimental slope", Previous: tc.from, State: tc.to, Category: tc.category, Transition: 2232, Profiles: "lab profile"}
		e := rendered(t, x)
		if e.Color != tc.color || !strings.Contains(e.Title, tc.to+" — "+x.Name) || !strings.Contains(e.Description, tc.direction) ||
			tc.from != "" && !strings.Contains(e.Description, tc.from+" → "+tc.to) || e.Footer.Text != "Experimental monitoring · lab-01 · #5" || e.URL != "" {
			t.Fatal(tc, e)
		}
	}
	c := discordChange(t, "UNASSESSED", "NORMAL", "initial_normal")
	n := notifications{minimum: watch}
	e := rendered(t, n.snapshot(c, "recovery"))
	if n.transition(c) != "" || strings.Contains(e.Description, "Recovered") || !strings.Contains(e.Description, "Initial assessment") {
		t.Fatal(e)
	}
	e = rendered(t, notification{At: saiTime, ID: 8, Category: "test", SAI: numeric(1), State: "WARNING", Metrics: []noticeMetric{{Label: "Wrong", Value: "1"}}})
	if e.Color != 0x3498db || len(e.Fields) > 0 || !strings.Contains(e.Title, "Test notification") ||
		!strings.Contains(e.Description, "No warning state has changed") || e.Footer.Text != "Experimental monitoring · Test notification · #8" {
		t.Fatal(e)
	}
}

func TestDiscordDirectAndProgressive(t *testing.T) {
	c := discordChange(t, "WARNING", "CRITICAL", "inclination_critical")
	v := c.view
	v.Quality = "insufficient"
	v.Confirmed.Node = "duo-s-01"
	v.Confirmed.Required, v.Confirmed.Elapsed = 10000, 10780
	v.Result.Weight, v.Result.Observed = .75, 35
	v.Result.Features = map[string]saiFeature{"T": discordFeature("other", 12), "S": discordFeature("probe", 78)}
	v.Result.Nodes = []saiNode{{ID: "duo-s-01", Features: map[string]saiFeature{"T": discordFeature("", 8.48), "D": discordFeature("", 2.11)}}}
	n := notifications{dashboard: "https://monitor.example.test"}
	e := rendered(t, n.snapshot(c, "escalation"))
	raw, _ := json.Marshal(e)
	if e.URL != "https://monitor.example.test/#site/lab-01" || !strings.Contains(e.Description, "inclination") ||
		fieldText(e, "Inclination") != "**8.48°**" || fieldText(e, "Minimum hold") != "**10 s**" || fieldText(e, "Inclination threshold") != "**5.00°**" ||
		fieldText(e, "Assessment") != "**Observed contribution** 35.0 points\n⚠ Insufficient evidence · 75% coverage by weight" ||
		strings.Count(string(raw), "duo-s-01") != 1 || strings.Contains(string(raw), " / 100") || strings.Contains(string(raw), "other") || strings.Contains(string(raw), "probe") {
		t.Fatal(e)
	}
	for i, f := range e.Fields {
		if f.Inline != (i < 3) {
			t.Fatal(e)
		}
	}
	c.policy.digest = "unrelated"
	v.Confirmed.Required = 0
	e = rendered(t, n.snapshot(c, "escalation"))
	if fieldText(e, "Inclination threshold") != "" || fieldText(e, "Minimum hold") != "" {
		t.Fatal(e)
	}
	v.Trigger = "progressive_critical"
	v.Confirmed.Rule = v.Trigger
	v.Motion = []motionEvidence{{Node: "other", Recent: numeric(8)}, {Node: "duo-s-01", Tilt: 8.48, Rate: numeric(2.11), Recent: numeric(1.25)}}
	e = rendered(t, n.snapshot(c, "escalation"))
	if fieldText(e, "Short-term trend") != "**+1.25°/min**" || fieldText(e, "Inclination trend") != "**+2.11°/min**" || fieldText(e, "Source") != "`duo-s-01`" {
		t.Fatal(e)
	}
}

func TestDiscordRecoveryMeasurements(t *testing.T) {
	c := discordChange(t, "CRITICAL", "WARNING", "recovery_confirmed")
	c.view.Quality = "degraded"
	r := &c.view.Result
	r.SAI, r.Weight = numeric(0), 1
	r.Features["T"] = discordFeature("duo-s-01", .23)
	r.Features["D"] = discordFeature("duo-s-01", .02)
	n := notifications{}
	e := rendered(t, n.snapshot(c, "recovery"))
	if fieldText(e, "SAI") != "0.0 / 100" || fieldText(e, "Assessment") != "⚠ Degraded evidence · 100% coverage by weight" ||
		fieldText(e, "Inclination trend") != "**+0.02°/min**" || fieldText(e, "Inclination") != "**0.23°**" {
		t.Fatal(e)
	}
	r.Features["T"] = discordFeature("duo-s-01", 0)
	r.Features["D"] = discordFeature("duo-s-01", -.0001)
	e = rendered(t, n.snapshot(c, "recovery"))
	if fieldText(e, "Inclination") != "**0.00°**" || fieldText(e, "Inclination trend") != "**0.00°/min**" {
		t.Fatal(e)
	}
	r.Features["T"] = saiFeature{Node: "duo-s-01", saiMetric: saiMetric{Value: numeric(0)}}
	r.Features["D"] = discordFeature("duo-s-01", -.12)
	e = rendered(t, n.snapshot(c, "recovery"))
	if fieldText(e, "Inclination") != "" || fieldText(e, "Inclination trend") != "**-0.12°/min**" {
		t.Fatal(e)
	}
	delete(r.Features, "D")
	r.SAI = nil
	r.Weight = .75
	e = rendered(t, n.snapshot(c, "recovery"))
	if fieldText(e, "SAI") != "" || fieldText(e, "Source") != "" || !strings.Contains(fieldText(e, "Assessment"), "0.0 points") {
		t.Fatal(e)
	}
}

func TestDiscordScoreContributors(t *testing.T) {
	c := discordChange(t, "NORMAL", "WATCH", "score_watch")
	r := &c.view.Result
	provisional := true
	soil := saiFeature{Node: "probe", Contribution: numeric(20), Calibration: &calibration.Profile{Provisional: &provisional},
		Range: &calibration.SoilRange{Status: "beyond_wet_reference", Clamped: true}, Parts: map[string]saiMetric{
			"level": {Available: true, Value: numeric(100), PartContribution: numeric(14)},
			"trend": {Available: true, Value: numeric(5), PartContribution: numeric(6)},
		}}
	vibration := discordFeature("board", 90)
	vibration.Contribution = numeric(9)
	wet := discordFeature("probe", 30)
	wet.Contribution = numeric(3)
	r.Features = map[string]saiFeature{"S": soil, "R": wet, "V": vibration, "T": discordFeature("unused", 0)}
	r.Weight, r.Observed = .4, 32
	e := rendered(t, notifications{}.snapshot(c, "escalation"))
	sources := fieldText(e, "Sources")
	if !strings.Contains(sources, "Relative soil moisture · Wetting trend — `probe`") || !strings.Contains(sources, "Vibration activity — `board`") ||
		!strings.Contains(fieldText(e, "Relative soil moisture"), "Beyond wet reference") || !strings.Contains(fieldText(e, "Wetting trend"), "+5.00 pp/min") ||
		!strings.Contains(fieldText(e, "Wetting trend"), "Provisional") || fieldText(e, "Surface wetness") != "" || fieldText(e, "Inclination") != "" {
		t.Fatal(e)
	}
	r.SAI, r.Weight = numeric(32), 1
	c.view.Quality = "good"
	e = rendered(t, notifications{}.snapshot(c, "escalation"))
	if fieldText(e, "SAI") != "32.0 / 100" || fieldText(e, "Assessment") != "Complete evidence · 100% coverage by weight" ||
		fieldText(e, "Wetting trend") != "" || strings.Contains(fieldText(e, "Sources"), "Wetting trend") || !strings.Contains(e.Description, "25-point threshold") {
		t.Fatal(e)
	}
	r.SAI = nil
	c.view.Quality = "insufficient"
	delete(soil.Parts, "trend")
	soil.Contribution = numeric(14)
	r.Features["S"] = soil
	r.Weight, r.Observed = .34, 26
	e = rendered(t, notifications{}.snapshot(c, "escalation"))
	if fieldText(e, "Surface wetness") != "**30.0%**" || fieldText(e, "Relative soil moisture") == "" || fieldText(e, "Wetting trend") != "" {
		t.Fatal(e)
	}
}

func TestDiscordFrozenRetry(t *testing.T) {
	rig := notificationRig(t, "enabled")
	triggerWarning(t, rig)
	a := rig.a
	first := claimOne(t, a, saiTime+11000)
	body := discordBody(first.notification, first.At)
	if !bytes.Contains(body, []byte("5.50°")) || !bytes.Contains(body, []byte("5.00°")) || first.Transition == 0 || first.Profiles == "" || first.Evidence == 0 {
		t.Fatal(string(body), first)
	}
	if err := a.complete(t.Context(), *first, sendResult{problem: "Temporary failure"}, saiTime+11000); err != nil {
		t.Fatal(err)
	}
	rig.tick(12, 7.5)
	p := a.warnings.profile
	p.Version++
	p.Critical.Tilt = 7
	a.notify.dashboard = "https://changed.example.test"
	rig.reopen(p)
	retry := claimOne(t, a, saiTime+18000)
	if !bytes.Equal(body, discordBody(retry.notification, saiTime+18000)) {
		t.Fatal("retry changed the original decision")
	}
	delayed := discordBody(retry.notification, retry.At+30000)
	if !bytes.Contains(delayed, []byte("Delayed")) || !bytes.Contains(delayed, []byte(time.UnixMilli(first.At).UTC().Format(time.RFC3339Nano))) {
		t.Fatal(string(delayed))
	}
}

func TestDiscordLegacyLimitsAndMentions(t *testing.T) {
	var x notification
	if err := json.Unmarshal([]byte(`{"state":"WARNING","previous":"NORMAL","category":"escalation","rule":"inclination_warning","reason":"Recorded reason.","measurements":["Inclination 3.80° · original-01"],"quality":"insufficient","observed":29.8,"weight":0.75}`), &x); err != nil {
		t.Fatal(err)
	}
	x.At = saiTime
	e := rendered(t, x)
	if !strings.Contains(fieldText(e, "Recorded measurements"), "3.80° · original-01") || fieldText(e, "Minimum hold") != "" || !strings.Contains(e.Description, "Recorded reason.") {
		t.Fatal(e)
	}
	long := "@everyone <@&123> **test** `x` [fake](link) " + strings.Repeat("🌧", 3000)
	x.Name = "Đồi phía Bắc " + long
	x.Site = strings.Repeat("z", 64)
	x.Reason = "Primary reason. " + long
	x.Link = mockWebhook
	x.Measurements = []string{long}
	x.Experiment = long
	x.Quality = long
	for _, id := range []string{"a", "b", "c"} {
		x.addMetric(long, long, strings.Repeat(id, 64), long)
	}
	e = rendered(t, x)
	size := func(s string) int { return len(utf16.Encode([]rune(s))) }
	count := size(e.Title) + size(e.Description) + size(e.Footer.Text)
	if size(e.Title) > 256 || size(e.Description) > 4096 || size(e.Footer.Text) > 2048 || len(e.Fields) > 25 ||
		!strings.Contains(e.Title, "WARNING — Đồi phía Bắc") || !strings.Contains(e.Description, "Primary reason.") || e.URL != "" {
		t.Fatal(e)
	}
	for _, f := range e.Fields {
		if size(f.Name) > 256 || size(f.Value) > 1024 || f.Name == "" || f.Value == "" {
			t.Fatal(f)
		}
		count += size(f.Name) + size(f.Value)
	}
	if count > 6000 {
		t.Fatal(count)
	}
	b, _ := json.Marshal(e)
	for _, bad := range []string{"@", "[fake]", "**test**", mockToken, "�"} {
		if strings.Contains(string(b), bad) {
			t.Fatal("unsafe embed", bad)
		}
	}
}
