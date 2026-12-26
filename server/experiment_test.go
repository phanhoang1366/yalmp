package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExperimentUpgradeAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v6.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for version := 1; version <= 6; version++ {
		script, e := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", version))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = old.Exec(string(script)); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = old.Exec(`INSERT INTO nodes(node,source,site) VALUES('probe','gateway','lab-01')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	db, err := openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer db.close()
	var source string
	if err = db.reader.QueryRow("SELECT source FROM nodes WHERE node='probe'").Scan(&source); err != nil || source != "gateway" {
		t.Fatal(err)
	}
	a := &app{db: db}
	a.inventory, err = loadSites("deploy/sites.example.json")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start, err := a.recordExperiment(ctx, 0, runStart("CUSTOM"), saiTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.writer.Exec(`CREATE TRIGGER fail_marker BEFORE INSERT ON experiment_events BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = a.recordExperiment(ctx, start.ID, runEvent(1, "finish", 0), saiTime+100); err == nil {
		t.Fatal("expected rollback")
	}
	if x := runRead(t, a, start.ID); x.Status != "running" || x.Revision != 1 {
		t.Fatal(x)
	}
}

func runStart(template string) experimentRequest {
	return experimentRequest{Request: "test-request-" + template, Start: &experimentStart{Template: template, Site: "lab-01", Name: "Test run"}}
}
func runEvent(rev int, typ string, step int) experimentRequest {
	return experimentRequest{Request: fmt.Sprintf("test-action-%d-%s", rev, typ), Revision: rev, Event: &experimentAction{Type: typ, Step: step}}
}
func runRead(t *testing.T, a *app, id int64) experiment {
	t.Helper()
	var d struct{ Experiment experiment }
	if err := json.Unmarshal([]byte(request(t, a, fmt.Sprintf("experiments/%d", id), 200)), &d); err != nil {
		t.Fatal(err)
	}
	return d.Experiment
}

func TestExperimentTemplates(t *testing.T) {
	a := lab(t)
	ctx := context.Background()
	for i, p := range templates() {
		in := runStart(p.ID)
		out, err := a.recordExperiment(ctx, 0, in, saiTime)
		if err != nil {
			t.Fatal(p.ID, err)
		}
		again, err := a.recordExperiment(ctx, 0, in, saiTime+300)
		if err != nil || again != out {
			t.Fatal("start retry", again, err)
		}
		x := runRead(t, a, out.ID)
		if x.Plan.Version != p.Version || x.Status != "running" || len(x.Context.Participants) != 2 || x.Context.Participants[0].Soil == nil {
			t.Fatal(x)
		}
		if p.ID == "EXP-01" && x.Steps[0].ObserveUntil != saiTime+1800000 {
			t.Fatal(x)
		}
		if p.ID == "EXP-04" && x.Plan.Steps[6].Offset != 360 {
			t.Fatal(x)
		}
		stop := runEvent(1, "abort", 0)
		stop.Request += fmt.Sprint(i)
		if _, err := a.recordExperiment(ctx, out.ID, stop, saiTime+1000); err != nil {
			t.Fatal(err)
		}
		if runRead(t, a, out.ID).Status != "aborted" {
			t.Fatal("abort")
		}
		if _, err := a.recordExperiment(ctx, out.ID, runEvent(2, "finish", 0), saiTime+1200); err != wrongStep {
			t.Fatal(err)
		}
	}
	var page struct {
		Experiments []experimentSummary
		Next        int `json:"next_before"`
	}
	if err := json.Unmarshal([]byte(request(t, a, "experiments?site=lab-01&limit=2", 200)), &page); err != nil || len(page.Experiments) != 2 || page.Next != 8 {
		t.Fatal(page, err)
	}
	if err := json.Unmarshal([]byte(request(t, a, "experiments?before=8", 200)), &page); err != nil || len(page.Experiments) != 7 {
		t.Fatal(page, err)
	}
}

func TestExperimentPlateaus(t *testing.T) {
	ctx := context.Background()
	a := lab(t)
	start, err := a.recordExperiment(ctx, 0, runStart("EXP-02"), saiTime)
	if err != nil {
		t.Fatal(err)
	}
	id := start.ID
	apply := func(q experimentRequest, offset int64, want error) {
		t.Helper()
		out, err := a.recordExperiment(ctx, id, q, saiTime+offset)
		if err != want {
			t.Fatalf("%s %v want %v", q.Event.Type, err, want)
		}
		if err == nil && out.At != saiTime+offset {
			t.Fatal(out)
		}
	}
	apply(runEvent(1, "advance", 1), 100, wrongStep)
	apply(runEvent(1, "skip", 2), 100, wrongStep)
	confirm := runEvent(1, "confirm", 1)
	h := 5.24
	confirm.Event.Value, confirm.Event.Unit = &h, "mm"
	apply(confirm, 2000, nil)
	copy, err := a.recordExperiment(ctx, id, confirm, saiTime+9000)
	if err != nil || copy.At != saiTime+2000 {
		t.Fatal(copy, err)
	}
	apply(runEvent(2, "confirm", 1), 3000, wrongStep)
	path := a.db.path
	a.db.close()
	a.db, err = openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.close()
	x := runRead(t, a, id)
	s := x.Steps[0]
	if x.Current != 1 || *x.Plan.Steps[0].Target != 0 || s.Confirmed != saiTime+2000 || *s.Value != 5.24 || s.Unit != "mm" || math.Abs(*s.Angle-1) > .001 ||
		s.ObserveFrom != saiTime+12000 || s.ObserveUntil != saiTime+62000 || x.Steps[1].Started != 0 {
		t.Fatal(s)
	}
	apply(runEvent(2, "advance", 1), 76000, nil)
	apply(runEvent(3, "skip", 2), 79000, nil)
	c := runEvent(4, "confirm", 3)
	angle := 2.02
	c.Event.Value, c.Event.Unit = &angle, "deg"
	apply(c, 81000, nil)
	apply(runEvent(5, "advance", 3), 96000, nil)
	apply(runEvent(6, "finish", 0), 100000, nil)
	x = runRead(t, a, id)
	if x.Status != "completed" || *x.Ended != saiTime+100000 || x.Steps[0].ObserveUntil != saiTime+62000 || x.Steps[0].End != saiTime+76000 ||
		x.Steps[1].Status != "skipped" || x.Steps[2].ObserveUntil-x.Steps[2].ObserveFrom != 5000 || x.Steps[3].Status != "unfinished" {
		t.Fatal(x.Steps)
	}
	apply(runEvent(7, "skip", 4), 105000, wrongStep)
}

func TestExperimentConcurrency(t *testing.T) {
	ctx := context.Background()
	a := lab(t)
	a.inventory.Sites = append(a.inventory.Sites, site{ID: "other", Name: "Other", Nodes: []member{{ID: "lab2"}}})
	first, err := a.recordExperiment(ctx, 0, runStart("EXP-03"), saiTime)
	if err != nil {
		t.Fatal(err)
	}
	second := runStart("CUSTOM")
	if _, err = a.recordExperiment(ctx, 0, second, saiTime); err != runningExperiment {
		t.Fatal(err)
	}
	second.Start.Site = "other"
	if _, err = a.recordExperiment(ctx, 0, second, saiTime); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := runEvent(1, "marker", 0)
			e.Request += fmt.Sprint(i)
			e.Event.Label = "Gentle table tap"
			_, err := a.recordExperiment(ctx, first.ID, e, saiTime+100)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	n := 0
	for err := range results {
		if err == nil {
			n++
		} else if err != wrongStep {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
	for i, typ := range []string{"marker", "marker", "disturbance_start", "disturbance_end", "retrospective", "finish"} {
		in := runEvent(i+2, typ, 0)
		in.Event.Notes = "Independent annotation"
		if typ == "marker" {
			in.Event.Label = "Table tap"
		}
		if typ == "disturbance_start" {
			in.Event.Node = "duo-s-01"
		}
		if typ == "disturbance_end" {
			if _, err := a.recordExperiment(ctx, first.ID, runEvent(i+2, "disturbance_start", 0), saiTime+200); err != wrongStep {
				t.Fatal(err)
			}
		}
		at := saiTime + int64(i)*10 + 200
		got, err := a.recordExperiment(ctx, first.ID, in, at)
		if err != nil {
			t.Fatal(err)
		}
		again, err := a.recordExperiment(ctx, first.ID, in, at+100)
		if err != nil || again != got {
			t.Fatal(again, err)
		}
		in.Event.Notes = "changed"
		if _, err := a.recordExperiment(ctx, first.ID, in, at+200); err != wrongStep {
			t.Fatal(err)
		}
	}
	var page struct {
		Events []recordedAction
		Next   int `json:"next_before"`
	}
	if err := json.Unmarshal([]byte(request(t, a, "experiments/1?limit=3", 200)), &page); err != nil || page.Next != 6 || page.Events[1].Type != "retrospective" || page.Events[2].Node != "duo-s-01" {
		t.Fatal(page, err)
	}
}

func TestExperimentReferences(t *testing.T) {
	a := lab(t)
	for _, deg := range []float64{0, .5, 1, 2, 3, 5, 90} {
		x, _ := a.newExperiment(*runStart("EXP-04").Start, saiTime)
		h := 300 * math.Sin(deg*rad)
		e := experimentAction{Type: "confirm", Step: 1, Value: &h, Unit: "mm"}
		if err := x.apply(&e, saiTime+50); err != nil || math.Abs(*x.Steps[0].Angle-deg) > 1e-8 {
			t.Fatal(deg, err)
		}
	}
	for _, v := range []struct {
		template, unit string
		value          float64
		valid          bool
	}{
		{"EXP-02", "deg", -1, false}, {"EXP-02", "mm", 301, false}, {"EXP-04", "rad", 5, false}, {"EXP-04", "deg", 91, false},
		{"EXP-05A", "drops", 2.5, false}, {"EXP-05A", "drops", 2, true}, {"EXP-05B", "mL", 9.2, true}, {"EXP-05B", "%", 3, false},
	} {
		x, _ := a.newExperiment(*runStart(v.template).Start, saiTime)
		evt := experimentAction{Type: "confirm", Step: 1, Unit: v.unit, Value: &v.value}
		if (x.apply(&evt, saiTime+20) == nil) != v.valid {
			t.Fatal(v)
		}
	}
}

func TestExperimentAccess(t *testing.T) {
	a := lab(t)
	const origin = "https://monitor.example.test"
	a.admin = adminAccess{origin, strings.Repeat("ab", 32), map[string]bool{"operator": true}}
	call := func(url, body, change string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", origin+"/api/v1/experiments"+url, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:3333"
		for k, v := range map[string]string{"Origin": origin, "X-Slopewatch-User": "operator", "X-Slopewatch-Proxy": a.admin.secret, "X-Slopewatch-Action": "experiment", "Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"} {
			req.Header.Set(k, v)
		}
		if change != "" {
			req.Header.Set(change, "wrong")
			if change == "Sec-Fetch-Site" {
				req.Header.Set(change, "cross-site")
			}
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String(), body)
		}
	}
	start := runStart("EXP-02")
	for _, key := range []string{"Origin", "X-Slopewatch-User", "X-Slopewatch-Proxy", "X-Slopewatch-Action", "Sec-Fetch-Site"} {
		call("", encode(start), key, 403)
		call("/1/events", encode(runEvent(1, "abort", 0)), key, 403)
	}
	for _, fragment := range []string{`"site":"unknown"`, `"nodes":["other"]`, `"nodes":["iphone6s-01","iphone6s-01"]`, `"template":"absent"`, `"parameters":{"length_mm":0}`, `"parameters":{"observe_s":-1}`, `"parameters":{"length_mm":-1}`, `"started_at":10`} {
		call("", `{"request_id":"invalid-test-id","start":{"site":"lab-01","template":"EXP-02",`+fragment+`}}`, "", 400)
	}
	call("", encode(start), "Content-Type", 415)
	call("", encode(start), "", 200)
	call("/1/events", encode(runEvent(1, "abort", 0)), "", 200)
	call("/1/events", encode(runEvent(2, "finish", 0)), "", 409)
	request(t, a, "experiments/1?limit=0", 400)
	request(t, a, "experiments?limit=101", 400)
	request(t, a, "experiments/100", 404)
}

func TestExperimentProvenance(t *testing.T) {
	ctx := context.Background()
	phone, _ := initializationRig(t, .1, .2, -70)
	a := phone.a
	v := phone.at(660)
	scheduled := *a.profiles["duo-s-01"]["soil"][0]
	scheduled.Version++
	scheduled.Effective = time.UnixMilli(saiTime + 1000)
	a.profiles["duo-s-01"]["soil"] = append(a.profiles["duo-s-01"]["soil"], &scheduled)
	before := encode(v.Result)
	got, err := a.recordExperiment(ctx, 0, runStart("EXP-07"), saiTime+800)
	if err != nil {
		t.Fatal(err)
	}
	x := runRead(t, a, got.ID)
	if x.Context.State != v.State || x.Context.Policy != v.Policy || x.Context.Participants[0].Baseline == 0 || x.Context.Participants[1].Source != "ios" {
		t.Fatal(x.Context)
	}
	if after := encode(snapshotScores(t, a, saiTime+660)["lab-01"]); after != before {
		t.Fatal("recording changed SAI")
	}
	if _, err = a.maintain(ctx, "start", "duo-s-01", maintenanceInput{"1h", "testing"}, "", saiTime+1000); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.writer.Exec("UPDATE baselines SET stop=? WHERE node='iphone6s-01'", saiTime+1500); err != nil {
		t.Fatal(err)
	}
	a.warnings.policies["lab-01"] = warningPolicy{digest: "changed"}
	if _, err = a.recordExperiment(ctx, got.ID, runEvent(1, "finish", 0), saiTime+2000); err != nil {
		t.Fatal(err)
	}
	if err = a.db.prune(saiTime + 31*day); err != nil {
		t.Fatal(err)
	}
	tx, err := a.db.reader.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	x, err = getExperiment(ctx, tx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.experimentHistory(ctx, tx, x, saiTime+31*day)
	if err != nil {
		t.Fatal(err)
	}
	nodes := h["nodes"].([]object)
	if h["outside_retention"] != true || h["policy_changed"] != true || nodes[0]["calibration_due"] != true || nodes[0]["maintenance_changed"] != true || nodes[1]["baseline_changed"] != true || nodes[1]["MOT"] != nil ||
		x.Context.Policy != v.Policy || x.Context.Participants[1].Baseline == 0 || x.Status != "completed" {
		t.Fatal(h, x)
	}
}
