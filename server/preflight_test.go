package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func checkMember(t *testing.T, a *app, id string, at int64) (memberCheck, string) {
	t.Helper()
	report, err := a.siteSnapshot(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	m := report.Assessments[id]
	return m["preflight"].(memberCheck), str(m["connectivity"])
}

func TestPreflightConfiguration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sites.json")
	valid := `{"id":"x","role":"stationary","comparison_group":"g"}`
	for _, invalid := range []string{
		`{"name":"A","nodes":[` + valid + `]}`,
		`{"id":"?","name":"A","nodes":[` + valid + `]}`,
		`{"id":"a","name":"A","nodes":[` + valid + `,` + valid + `]}`,
		`{"id":"a","name":"A","nodes":[{"id":"","role":"stationary"}]}`,
		`{"id":"a","name":"A","nodes":[{"id":"x","role":"unknown"}]}`,
		`{"id":"a","name":"A","nodes":[{"id":"x","role":"portable","comparison_group":"?"}]}`,
		`{"id":"a","name":"A","nodes":[` + valid + `]},{"id":"a","name":"B","nodes":[{"id":"y","role":"portable"}]}`,
	} {
		if err := os.WriteFile(file, []byte(`{"sites":[`+invalid+`]}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadSites(file); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
	// Groups are site-local labels, including singletons.
	if err := os.WriteFile(file, []byte(`{"sites":[{"id":"a","name":"A","nodes":[`+valid+`]},{"id":"b","name":"B","nodes":[{"id":"y","role":"stationary","comparison_group":"g"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSites(file); err != nil {
		t.Fatal(err)
	}
}

func TestUndiscoveredMemberBlocksReset(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	a := r.a
	site := &a.inventory.Sites[0]
	site.Nodes = append(site.Nodes, member{ID: "phone-typo", Role: "stationary", Installation: "board-2"})
	if err := a.reconcile(saiTime - 100000); err != nil {
		t.Fatal(err)
	}
	if err := a.initWarnings(t.Context(), a.warnings.profile); err != nil {
		t.Fatal(err)
	}
	r.series(-63, 10, 3)
	missing, conn := checkMember(t, a, "phone-typo", saiTime)
	if missing.Discovered || conn != "Unknown" || missing.Readiness != "undiscovered" || missing.Baseline != "unknown" || missing.Inputs["T"] != "no_readings" {
		t.Fatal(missing, conn)
	}
	var v *warningView
	for i := int64(0); i <= 10; i++ {
		v = r.at(i * 1000)
	}
	if v.State != "WARNING" {
		t.Fatal(v.warningDecision)
	}
	r.series(11, 80, 0)
	v = r.at(80000)
	if v.State != "WARNING" || !slices.Contains(v.Blocked, "movement_incomplete:phone-typo/T") {
		t.Fatal(v.warningDecision)
	}
	r.maintenance("start", r.template.node, 81000)
	if _, err := a.maintain(t.Context(), "start", "phone-typo", maintenanceInput{Duration: "1h"}, "", saiTime+81000); err != unknownNode {
		t.Fatal(err)
	}
	v = r.at(82000)
	if r.resetInput().Token != "" || v.Summary.Maintenance != 1 || v.State != "WARNING" {
		t.Fatal(v)
	}
	members := a.warnings.published.Load().report.Assessments
	if members["phone-typo"]["preflight"].(memberCheck).Discovered || members[r.template.node]["preflight"].(memberCheck).Readiness != "maintenance" {
		t.Fatal(members)
	}
	// Correct the configuration on restart with the original site ID.
	// The remaining registered member is still in maintenance.
	before := v.Transition
	site.Nodes = site.Nodes[:1]
	if err := a.reconcile(saiTime + 83000); err != nil {
		t.Fatal(err)
	}
	r.reopen(a.warnings.profile)
	v = r.at(84000)
	if v.State != "WARNING" || !v.ChangedPolicy || v.Transition != before || r.count() != 1 || r.resetInput().Token == "" {
		t.Fatal(v.warningDecision)
	}
	v, err := r.resetAt(r.resetInput(), 85000)
	if err != nil || v.State != "UNASSESSED" || v.Trigger != "administrative_reset" || r.count() != 2 {
		t.Fatal(err, v)
	}
}

func TestPreflightSnapshotAPI(t *testing.T) {
	r := buildRig(t, "ios_motion", now()-500)
	r.a.inventory.Sites[0].Nodes = append(r.a.inventory.Sites[0].Nodes, member{ID: "never", Role: "stationary"})
	// A quiet, fully covered score can still fail the live clock gate.
	r.a.warnings.profile.MotionAge = 100
	r.series(-63, 0, 0)
	v := r.at(500)
	if !v.Result.Nodes[0].Features["T"].Available {
		t.Fatal("missing control inclination")
	}
	var response struct {
		Assessments map[string]struct {
			Check memberCheck `json:"preflight"`
		}
	}
	for _, path := range []string{"sites?cached=1", "sites"} {
		response.Assessments = nil
		if err := json.Unmarshal([]byte(request(t, r.a, path, 200)), &response); err != nil {
			t.Fatal(err)
		}
		m := response.Assessments[r.template.node].Check
		if !m.Discovered || m.Readiness == "ready" || response.Assessments["never"].Check.Readiness != "undiscovered" {
			t.Fatal(path, response)
		}
	}
	if m := r.a.warnings.published.Load().report.Assessments[r.template.node]["preflight"].(memberCheck); m.Inputs["T"] != "ineligible_clock" {
		t.Fatal(m)
	}
	var count int
	if err := r.a.db.reader.QueryRow("SELECT count(*) FROM nodes").Scan(&count); err != nil || count != 1 {
		t.Fatal("configuration created inventory records", count, err)
	}
}

func TestPreflightDiscoveryAndReconnect(t *testing.T) {
	r := buildRig(t, "ios_motion", saiTime)
	id := r.template.node
	check := func(conn, readiness string) memberCheck {
		t.Helper()
		m, got := checkMember(t, r.a, id, saiTime)
		if got != conn || m.Readiness != readiness || m.Discovered != (readiness != "undiscovered") {
			t.Fatal(got, m)
		}
		return m
	}
	check("Unknown", "undiscovered")
	r.series(-63, 0, 0)
	hb := r.sample(0, 0)
	hb.kind, hb.key, hb.data = "HB", "diag", "{}"
	put(t, r.a.db, hb)
	m := check("Reporting", "ready")
	if m.Capabilities != nil || m.LastReceived != saiTime || m.Baseline != "available" || len(m.Inputs) != 3 || len(m.Conflicts) != 0 {
		t.Fatal(m)
	}
	message := func(kind, data string) {
		x := r.template
		x.key, x.kind, x.seen, x.data = "", kind, saiTime, data
		put(t, r.a.db, x)
	}
	message("status", `{"online":false}`)
	r.reopen(r.a.warnings.profile)
	if m := check("Disconnected", "unavailable"); m.Inputs["T"] != "disconnected" || m.LastReceived != saiTime {
		t.Fatal(m)
	}
	message("status", `{"online":true}`)
	check("Reporting", "ready")
	message("meta", `{"capabilities":{"accelerometer":false}}`)
	if m := check("Reporting", "no_inputs"); !slices.Contains(m.Conflicts, "motion_disabled") || m.Baseline != "not_applicable" {
		t.Fatal(m)
	}
	message("meta", `{"capabilities":{"accelerometer":true}}`)
	if m := check("Reporting", "ready"); len(m.Conflicts) != 0 || !m.Capabilities["accelerometer"] {
		t.Fatal(m)
	}
	if m, conn := checkMember(t, r.a, id, saiTime+300000); conn != "Stale" || m.Inputs["T"] != "stale" || !m.Discovered {
		t.Fatal(m, conn)
	}
}

func TestPreflightBaselineAndMode(t *testing.T) {
	a := lab(t)
	x := fixture(t, "ios_motion")
	x.kind, x.key, x.data, x.seen = "meta", "", `{"capabilities":{"accelerometer":true}}`, saiTime-70000
	put(t, a.db, x)
	if m, _ := checkMember(t, a, x.node, saiTime); m.Baseline != "required" || m.Inputs["T"] != "no_readings" {
		t.Fatal(m)
	}
	put(t, a.db, laboratoryMotion(t)...)
	if m, _ := checkMember(t, a, x.node, saiTime); m.Baseline != "required" || m.Readiness == "ready" {
		t.Fatal(m)
	}
	laboratoryBaseline(t, a, "lab-01", saiTime-70000)
	if err := a.reconcile(saiTime); err != nil {
		t.Fatal(err)
	}
	if m, _ := checkMember(t, a, x.node, saiTime); m.Baseline != "available" || m.Readiness != "ready" {
		t.Fatal(m)
	}
	a.inventory.Sites[0].Nodes[1].Installation = "board-2"
	if err := a.reconcile(saiTime + 1000); err != nil {
		t.Fatal(err)
	}
	if m, _ := checkMember(t, a, x.node, saiTime+1000); m.Baseline != "required" || m.Inputs["T"] != "awaiting_measurement" {
		t.Fatal(m)
	}
	latest := laboratoryMotion(t)[64]
	latest.key, latest.mode, latest.at, latest.seen, latest.tick = "portable", "portable", saiTime+2000, saiTime+2000, nil
	put(t, a.db, latest)
	if m, _ := checkMember(t, a, x.node, saiTime+2000); !slices.Contains(m.Conflicts, "portable_motion") || m.Inputs["T"] != "portable" {
		t.Fatal(m)
	}
	a.inventory.Sites[0].Nodes[1].Role = "portable"
	if m, _ := checkMember(t, a, x.node, saiTime+2000); slices.Contains(m.Conflicts, "portable_motion") || m.Baseline != "not_applicable" || len(m.Inputs) != 0 {
		t.Fatal(m)
	}
}

func TestPreflightHeterogeneousSites(t *testing.T) {
	r := buildRig(t, "esp32_environment_analog", saiTime)
	a := r.a
	x := r.template
	x.kind, x.key, x.seen, x.data = "meta", "", saiTime, `{"capabilities":{"accelerometer":false,"soil_moisture":true,"surface_wetness":true}}`
	put(t, a.db, x)
	for i := -70; i <= 0; i++ {
		env := r.sample(i*5, 0)
		env.data = `{"rain_raw":4085,"soil_raw":3260}`
		put(t, a.db, env)
	}
	a.inventory.Sites = append(a.inventory.Sites, site{ID: "other", Name: "Other", Nodes: []member{{ID: "missing", Role: "stationary"}}})
	if m, _ := checkMember(t, a, x.node, saiTime); m.Baseline != "not_applicable" || len(m.Inputs) != 2 || m.Inputs["T"] != "" || m.Readiness != "ready" {
		t.Fatal(m)
	}
	if m, _ := checkMember(t, a, "missing", saiTime); m.Discovered || m.Readiness != "undiscovered" {
		t.Fatal(m)
	}
	x.data = `{"capabilities":{"accelerometer":false,"soil_moisture":false}}`
	put(t, a.db, x)
	if m, _ := checkMember(t, a, x.node, saiTime); !slices.Contains(m.Conflicts, "soil_disabled") || m.Inputs["S"] != "" {
		t.Fatal(m)
	}
}

func TestPreflightMixedAndMaintenance(t *testing.T) {
	r := buildRig(t, "gateway_motion", saiTime)
	a := r.a
	a.profiles = lab(t).profiles
	r.series(-64, 0, 0)
	put(t, a.db, laboratoryEnv(t, constantADC(2265), constantADC(2000))...)
	if m, _ := checkMember(t, a, r.template.node, saiTime); len(m.Inputs) != 5 || m.Baseline != "available" {
		t.Fatal(m)
	}
	phone := fixture(t, "ios_motion")
	phone.site = "other-site"
	a.inventory.Sites[0].Nodes = append(a.inventory.Sites[0].Nodes, member{ID: phone.node, Role: "stationary"})
	phone.kind, phone.key, phone.seen, phone.data = "meta", "", saiTime, `{"capabilities":{"accelerometer":true}}`
	put(t, a.db, phone)
	if m, _ := checkMember(t, a, phone.node, saiTime); !slices.Contains(m.Conflicts, "site_mismatch") || m.PublishedSite != "other-site" {
		t.Fatal(m)
	}
	r.maintenance("start", phone.node, 1000)
	r.maintenance("start", r.template.node, 2000)
	for i, state := range []string{"degraded", "paused"} {
		v, err := a.siteSnapshot(t.Context(), saiTime+int64(i+1)*1000)
		if err != nil {
			t.Fatal(err)
		}
		if s := v.Summaries["lab-01"]; s.Maintenance != i+1 || s.State != state {
			t.Fatal(s)
		}
		if v.Assessments[phone.node]["preflight"].(memberCheck).Readiness != "maintenance" {
			t.Fatal(v)
		}
	}
}
