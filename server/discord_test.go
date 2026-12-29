package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiscordHTTP(t *testing.T) {
	for _, tc := range []struct {
		status    int
		body      string
		permanent bool
		pause     int64
	}{
		{200, `{"id":"12345678"}`, false, 0}, {200, "invalid", false, 0}, {200, `{"id":"secret"}`, false, 0}, {204, "", false, 0},
		{429, `{"retry_after":12.125}`, false, 12125}, {429, "invalid", false, 7000},
		{503, "", false, 0}, {408, "", false, 0}, {400, "", true, 0}, {401, "", true, 0}, {403, "", true, 0}, {404, "", true, 0}, {307, "", true, 0},
	} {
		var calls atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.RawQuery != "wait=true" || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("webhook protocol")
			}
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"allowed_mentions":{"parse":[]}`) || strings.Contains(string(b), mockToken) {
				t.Error("unsafe request")
			}
			if tc.status == 429 {
				w.Header().Set("Retry-After", "7")
			}
			if tc.status == 307 {
				w.Header().Set("Location", "/redirect")
			}
			w.WriteHeader(tc.status)
			if tc.body != "" {
				io.WriteString(w, tc.body)
			} else if tc.status != 204 {
				io.WriteString(w, mockWebhook)
			}
		}))
		d := newDiscord(server.URL + "/" + mockToken)
		d.client.Transport = server.Client().Transport
		r := d.send(t.Context(), notification{At: saiTime, Category: "test", ID: 12}, saiTime)
		server.Close()
		if calls.Load() != 1 || r.permanent != tc.permanent || r.pause != tc.pause || strings.Contains(r.problem, mockToken) {
			t.Fatal(tc, r)
		}
		if tc.status == 200 && strings.Contains(tc.body, "12345678") {
			if r.message != "12345678" || r.problem != "" {
				t.Fatal(r)
			}
		} else if r.message != "" || r.problem == "" {
			t.Fatal(tc, r)
		}
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("DNS failure at " + mockWebhook)
}
func TestDiscordTimeoutAndRedaction(t *testing.T) {
	d := newDiscord(mockWebhook)
	d.client.Transport = failingTransport{}
	r := d.send(t.Context(), notification{}, saiTime)
	if r.permanent || r.problem == "" || strings.Contains(r.problem, mockToken) {
		t.Fatal("unsanitized error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	d = newDiscord(server.URL + "/" + mockToken)
	d.client.Timeout = 50 * time.Millisecond
	r = d.send(t.Context(), notification{}, saiTime)
	if r.permanent || r.problem == "" || strings.Contains(r.problem, mockToken) {
		t.Fatal("timeout")
	}
	a := notificationRig(t, "enabled").a
	commitNotice(t, a, &warningView{}, "WARNING", saiTime)
	item := claimOne(t, a, saiTime)
	if e := a.complete(t.Context(), *item, r, saiTime+100); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"system", "notifications", "warnings", "warnings/history?site=lab-01"} {
		text := request(t, a, path, 200)
		if strings.Contains(text, mockToken) || strings.Contains(text, "discord.com/api/") {
			t.Fatal("credential in", path)
		}
	}
}

func TestDiscordExamples(t *testing.T) {
	n := notifications{dashboard: "https://monitor.example.test"}
	var examples []json.RawMessage
	for _, tc := range []struct {
		from, to, category, rule, quality string
		tilt, trend, score, weight        float64
		required, delay                   int64
	}{
		{"NORMAL", "WARNING", "escalation", "inclination_warning", "insufficient", 3.80, 0, 29.8, .75, 10000, 0},
		{"WARNING", "CRITICAL", "escalation", "inclination_critical", "insufficient", 8.48, 0, 35, .75, 10000, 0},
		{"CRITICAL", "WARNING", "recovery", "recovery_confirmed", "degraded", .23, .02, 0, 1, 120000, 40000},
		{"WARNING", "WATCH", "recovery", "recovery_confirmed", "good", .20, -.08, 2.5, 1, 180000, 0},
		{"WATCH", "NORMAL", "recovery", "recovery_confirmed", "good", .18, 0, 2.1, 1, 300000, 0},
	} {
		c := discordChange(t, tc.from, tc.to, tc.rule)
		v := c.view
		v.Quality = tc.quality
		v.At += int64(len(examples)) * 600000
		v.LastSupport = v.At - 200
		v.Confirmed.Required = tc.required
		v.Confirmed.Elapsed = tc.required + 150
		v.Result.Features["T"] = discordFeature("duo-s-01", tc.tilt)
		v.Result.Features["D"] = discordFeature("duo-s-01", tc.trend)
		v.Result.Observed = tc.score
		v.Result.Weight = tc.weight
		if tc.weight == 1 {
			v.Result.SAI = numeric(tc.score)
		} else {
			v.Confirmed.Node = "duo-s-01"
		}
		x := n.snapshot(c, tc.category)
		x.ID = int64(4 + len(examples))
		examples = append(examples, discordBody(x, v.At+tc.delay))
	}
	examples = append(examples, discordBody(notification{At: saiTime + 3600000, ID: 9, Category: "test"}, saiTime+3600000))
	data, err := json.MarshalIndent(examples, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "discord-examples.json")
	if os.Getenv("SW_UPDATE_DISCORD_EXAMPLES") == "1" {
		if err = os.WriteFile(path, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")) != string(data) {
		t.Fatal("Discord examples changed", err)
	}
}
