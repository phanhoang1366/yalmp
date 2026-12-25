package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMaintenanceHTTP(t *testing.T) {
	a := service(t)
	device := fixture(t, "gateway_motion")
	put(t, a.db, device)
	const origin = "https://monitor.example.test"
	secret := strings.Repeat("ab", 32)
	target := "/api/v1/nodes/" + device.node + "/maintenance"
	call := func(method, body string, headers map[string]string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, origin+target, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5555"
		for k, v := range map[string]string{"Origin": origin, "X-Slopewatch-Proxy": secret, "X-Slopewatch-User": "operator", "X-Slopewatch-Action": "maintenance", "Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"} {
			req.Header.Set(k, v)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d %s, want %d", method, w.Code, w.Body.String(), want)
		}
		return strings.TrimSpace(w.Body.String())
	}
	const payload = `{"duration":"6h","reason":"Battery conservation"}`
	call("PUT", payload, nil, 403)
	call("DELETE", "", nil, 403)
	t.Setenv("SW_ADMIN_ORIGIN", origin)
	t.Setenv("SW_ADMIN_USERS", "operator,second")
	t.Setenv("SW_PROXY_SECRET", "")
	if _, err := readAdmin(); err == nil {
		t.Fatal("missing secret accepted")
	}
	t.Setenv("SW_PROXY_SECRET", secret)
	var err error
	if a.admin, err = readAdmin(); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"Origin": "https://other.example.test", "X-Slopewatch-Proxy": "wrong", "X-Slopewatch-User": "viewer", "X-Slopewatch-Action": "", "Sec-Fetch-Site": "cross-site"} {
		for _, method := range []string{"DELETE", "PUT"} {
			call(method, payload, map[string]string{key: value}, 403)
		}
	}
	call("PUT", payload, map[string]string{"Origin": ""}, 403)
	call("PUT", payload, map[string]string{"Content-Type": "text/plain"}, 415)
	for _, bad := range []string{`{}`, `{"duration":"0"}`, `{"duration":"indefinite","extra":1}`, payload + "{}", `{"duration":"1h","reason":"line\ntwo"}`, `{"duration":"6h","reason":"` + strings.Repeat("ă", 161) + `"}`} {
		call("PUT", bad, nil, 400)
	}
	if call("GET", "", nil, 200) != "null" {
		t.Fatal("unauthorized mutation")
	}
	result := call("PUT", payload, nil, 200)
	if !strings.Contains(result, "Battery conservation") || result != call("PUT", payload, nil, 200) || result != call("GET", "", nil, 200) {
		t.Fatal(result)
	}
	call("DELETE", "", map[string]string{"If-Match": `"2"`}, 412)
	call("DELETE", "", map[string]string{"If-Match": `"1"`}, 200)
	call("DELETE", "", nil, 200)
	if call("GET", "", nil, 200) != "null" {
		t.Fatal("still active")
	}
	target = "/api/v1/nodes/no-such-node/maintenance"
	call("PUT", payload, nil, 404)
	target = "/api/v1/nodes/not%20valid/maintenance"
	call("PUT", payload, nil, 400)
}

func TestMaintenanceExpiryRestart(t *testing.T) {
	a := service(t)
	p := fixture(t, "ios_status")
	put(t, a.db, p)
	start := now() - 3600000
	command := func(at int64, action string, options ...string) *maintenance {
		t.Helper()
		m, e := a.maintenanceCommand(append([]string{"maintenance", action, p.node}, options...), at)
		if e != nil {
			t.Fatal(e)
		}
		return m.(*maintenance)
	}
	m := command(start, "start")
	if *m.Expires != start+6*3600000 {
		t.Fatal(m)
	}
	if !strings.Contains(request(t, a, "nodes", 200), `"state":"Disconnected"`) {
		t.Fatal("connectivity lost")
	}
	a.db.close()
	db, e := openStore(a.db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	a.db = db
	defer db.close()
	if command(*m.Expires-1, "show").ID != m.ID || command(*m.Expires, "show") != nil {
		t.Fatal("expiry")
	}
	if e = db.prune(*m.Expires); e != nil {
		t.Fatal(e)
	}
	var end int64
	if e = db.reader.QueryRow("SELECT ended_at FROM maintenance WHERE id=?", m.ID).Scan(&end); e != nil || end != *m.Expires {
		t.Fatal(e, end)
	}
	m = command(end, "start", "indefinite", "Experiment")
	if m.Expires != nil || command(end+90*day, "show").ID != m.ID {
		t.Fatal(m)
	}
	command(end+90*day, "end")
	if body := request(t, a, "nodes", 200); !strings.Contains(body, `"state":"Disconnected"`) || !strings.Contains(body, `"maintenance":null`) {
		t.Fatal(body)
	}
}

func TestMaintenanceConcurrent(t *testing.T) {
	a := service(t)
	p := fixture(t, "gateway_status")
	put(t, a.db, p)
	db, e := openStore(a.db.path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	var wg sync.WaitGroup
	for _, app := range []*app{a, {db: db}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, e := app.maintain(context.Background(), "start", p.node, maintenanceInput{Duration: "1h"}, "", now())
			if e != nil || m.ID != 1 {
				t.Error(m, e)
			}
		}()
	}
	wg.Wait()
	var total int
	if e = db.reader.QueryRow("SELECT count(*) FROM maintenance").Scan(&total); e != nil || total != 1 {
		t.Fatal(total, e)
	}
}

func readSummary(t *testing.T, a *app) siteSummary {
	t.Helper()
	var out struct{ Summaries map[string]siteSummary }
	body := request(t, a, "sites", 200)
	if e := json.Unmarshal([]byte(body), &out); e != nil {
		t.Fatal(e)
	}
	return out.Summaries["lab-01"]
}
func TestMaintenanceAvailability(t *testing.T) {
	a := lab(t)
	phone := fixture(t, "ios_status")
	board := fixture(t, "gateway_status")
	board.data = `{"online":false}`
	put(t, a.db, phone, board)
	if s := readSummary(t, a); s.State != "unavailable" || s.Disconnected != 2 || s.Reporting != 0 || s.Eligible != 2 {
		t.Fatal(s)
	}
	set := func(node, action string, at int64) {
		t.Helper()
		if _, e := a.maintain(context.Background(), action, node, maintenanceInput{Duration: "1h"}, "", at); e != nil {
			t.Fatal(e)
		}
	}
	start := now() - 150000
	set(board.node, "start", start)
	set(phone.node, "start", start)
	if s := readSummary(t, a); s.State != "paused" || s.Eligible != 0 || s.Maintenance != 2 {
		t.Fatal(s)
	}
	phone.data = `{"online":true}`
	health := fixture(t, "ios_health_background")
	motion := fixture(t, "ios_motion")
	end := now() - 2000
	health.at = end
	health.seen = end
	health.mode = "stationary"
	put(t, a.db, phone, health)
	var batch []sample
	for i := 0; i < 120; i++ {
		tick := int64(100000 + i*1000)
		motion.tick = &tick
		motion.key = fmt.Sprint(i)
		motion.at = end - 119000 + int64(i)*1000
		motion.seen = motion.at
		batch = append(batch, motion)
	}
	if c := put(t, a.db, batch...); c.stored != 120 {
		t.Fatal(c)
	}
	if _, e := a.baselineCommand([]string{"baseline", "set", motion.node}, end); e != nil {
		t.Fatal(e)
	}
	if s := readSummary(t, a); s.State != "paused" || strings.Contains(request(t, a, "sites", 200), `"inclination_deg"`) {
		t.Fatal(s)
	}
	if !strings.Contains(request(t, a, "nodes", 200), `"state":"Reporting"`) {
		t.Fatal("reporting hidden")
	}
	set(phone.node, "end", end+500)
	if body := request(t, a, "sites", 200); !strings.Contains(body, `"state":"awaiting_measurement"`) {
		t.Fatal(body)
	}
	if s := readSummary(t, a); s.State != "unavailable" || s.Eligible != 1 || s.Reporting != 1 {
		t.Fatal(s)
	}
	motion.at = end + 1000
	motion.seen = motion.at
	motion.key = "new"
	*motion.tick += 1000
	put(t, a.db, motion)
	// Hold the post-maintenance sample age constant regardless of how
	// long the 120-row baseline took to write under the race detector.
	summary := func() siteSummary {
		t.Helper()
		report, err := a.siteSnapshot(context.Background(), end+2000)
		if err != nil {
			t.Fatal(err)
		}
		return report.Summaries["lab-01"]
	}
	if s := summary(); s.State != "degraded" || s.MissingMovement || !s.MissingEnvironment || s.Reporting != 1 || s.Maintenance != 1 {
		t.Fatal(s)
	}
	set(board.node, "end", end+1000)
	if s := summary(); s.Eligible != 2 || s.State != "degraded" || s.Disconnected != 1 || s.Reporting != 1 {
		t.Fatal(s)
	}
	set(phone.node, "start", end+1100)
	if s := summary(); s.Eligible != 1 || s.Reporting != 0 || s.Maintenance != 1 || s.State != "unavailable" {
		t.Fatal(s)
	}
	if !strings.Contains(request(t, a, fmt.Sprintf("history?node=%s&field=inclination_deg&from=%d&to=%d", phone.node, end, end+1100), 200), "profile_version") {
		t.Fatal("history lost")
	}
}

func TestMaintenanceLateReplay(t *testing.T) {
	a := lab(t)
	base := now() - 12000
	first := observation(t, base, 0, 2400)
	second := observation(t, base, 1, 2400)
	put(t, a.db, first, second)
	if !strings.Contains(request(t, a, "sites", 200), `"plate":"Wet"`) {
		t.Fatal("expected initial wet state")
	}
	for _, op := range []struct {
		action string
		at     int64
	}{{"start", base + 5500}, {"end", base + 9500}} {
		if _, e := a.maintain(context.Background(), op.action, first.node, maintenanceInput{Duration: "indefinite"}, "", op.at); e != nil {
			t.Fatal(e)
		}
	}
	late := observation(t, base, 2, 2500)
	late.at = base + 8000
	late.seen = now()
	put(t, a.db, late)
	if s := readSummary(t, a); s.State != "unavailable" {
		t.Fatal(s)
	}
	post := observation(t, base, 3, 2600)
	post.at = base + 10000
	post.seen = now()
	put(t, a.db, post)
	if body := request(t, a, "sites", 200); strings.Contains(body, `"plate":"Wet"`) || strings.Contains(body, `"percent":`) || !strings.Contains(body, `"state":"insufficient"`) {
		t.Fatal(body)
	}
	history := request(t, a, fmt.Sprintf("history?node=%s&field=rain_state&from=%d&to=%d", late.node, late.at, post.at), 200)
	if !strings.Contains(history, `"high":1`) {
		t.Fatal(history)
	}
}

func TestMaintenanceExpiryCounterBoundary(t *testing.T) {
	a := lab(t)
	s := fixture(t, "gateway_motion")
	end := now() - 60000
	s.at = end - 1000
	s.seen = s.at
	put(t, a.db, s)
	if _, e := a.maintain(context.Background(), "start", s.node, maintenanceInput{Duration: "1h"}, "", end-3600000); e != nil {
		t.Fatal(e)
	}
	// The cumulative impact total jumps by eight across the boundary,
	// then by one during live operation.
	var points []sample
	data := s.data
	for i := 0; i < 60; i++ {
		tick := int64(125000 + i*1000)
		s.tick = &tick
		s.key = fmt.Sprint(i)
		s.at = end + int64(i+1)*1000
		s.seen = s.at
		count := 10
		if i >= 30 {
			count++
		}
		s.data = strings.Replace(data, `"impact_events":2`, fmt.Sprintf(`"impact_events":%d`, count), 1)
		points = append(points, s)
	}
	put(t, a.db, points...)
	var result struct {
		Assessments map[string]struct {
			Movement struct{ Short struct{ Impacts *int } }
		}
	}
	body := request(t, a, "sites", 200)
	if e := json.Unmarshal([]byte(body), &result); e != nil {
		t.Fatal(e)
	}
	if impacts := result.Assessments[s.node].Movement.Short.Impacts; impacts == nil || *impacts != 1 {
		t.Fatal(body)
	}
	var total int
	if e := a.db.reader.QueryRow("SELECT sum(impacts) FROM readings WHERE node=? AND at>=?", s.node, end).Scan(&total); e != nil || total != 9 {
		t.Fatal(total, e)
	}
}
