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
	c := warningChange{view: &warningView{Site: "lab-01", Name: "Experimental slope A", Profile: "laboratory-warning-v1", Version: 1}}
	v := c.view
	c.old.State = "WATCH"
	v.State = "WARNING"
	v.Trigger = "inclination_warning"
	v.Quality = "degraded"
	v.Transition = 48
	v.At = saiTime
	v.LastSupport = saiTime - 200
	v.Result = saiResult{Profile: "laboratory-v1", Version: 1, Observed: 31.3, Weight: .7, Features: map[string]saiFeature{
		"T": {saiMetric: saiMetric{Value: numeric(3.42), Available: true}, Node: "station-01"},
		"D": {saiMetric: saiMetric{Value: numeric(.67), Available: true}, Node: "station-01"},
	}}
	x := n.snapshot(c, "escalation")
	x.ID = 8
	x.Experiment = "EXP-02"
	first := string(discordBody(x, saiTime))
	if strings.Contains(first, " / 100") || !strings.Contains(first, "Observed contribution 31.3") || !strings.Contains(first, "#site/lab-01") || !strings.Contains(first, "3.42°") {
		t.Fatal(first)
	}
	var examples []json.RawMessage
	examples = append(examples, json.RawMessage(first))
	c.old.State = "CRITICAL"
	v.Trigger = "recovery_confirmed"
	v.Transition = 55
	v.Result.SAI = numeric(44.2)
	v.Result.Weight = 1
	v.Quality = "good"
	x = n.snapshot(c, "recovery")
	x.ID = 12
	examples = append(examples, discordBody(x, saiTime+40000))
	examples = append(examples, discordBody(notification{At: saiTime, ID: 13, Category: "test", Reason: "Discord webhook connectivity test. No warning state has changed."}, saiTime))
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
	x.Name = "@everyone <@12345> @here " + strings.Repeat("台", 10000)
	x.Reason = strings.Repeat("🌧", 5000)
	var payload struct {
		Embeds []struct{ Title, Description string }
	}
	if err = json.Unmarshal(discordBody(x, saiTime), &payload); err != nil || len(payload.Embeds) != 1 || len([]rune(payload.Embeds[0].Description)) > 2000 || strings.Contains(payload.Embeds[0].Description, "@") {
		t.Fatal("embed limits or mentions")
	}
}
