package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type discord struct {
	endpoint string
	client   *http.Client
}

func newDiscord(raw string) *discord {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 4 * time.Second, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 1,
	}
	return &discord{raw + "?wait=true", &http.Client{Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func discordBody(x notification, t int64) []byte {
	title := "SlopeWatch · Experimental · " + x.title()
	if t-x.At >= 30000 {
		title = "Delayed · " + title
	}
	color := 0x617381
	switch x.Category {
	case "escalation":
		color = map[string]int{"WATCH": 0xd99b22, "WARNING": 0xe36919, "CRITICAL": 0xd23139}[x.State]
	case "recovery":
		color = 0x26855c
	case "retained", "loss":
		color = 0xc49230
	}
	description := x.summary()
	if x.Site != "" {
		// The operator-controlled display name is plain text, never Markdown.
		name := strings.NewReplacer("@", "＠", "<", "‹", ">", "›", "*", "∗", "_", "＿", "[", "［", "]", "］", "`", "’", "|", "¦", "\\", "／").Replace(shortText(x.Name, 96))
		description = name + " (" + x.Site + ")\n" + description
	}
	description = shortLines(description, 1750) + fmt.Sprintf("\nRecorded <t:%d:F>", x.At/1000)
	footer := fmt.Sprintf("Experimental monitoring · N%d", x.ID)
	if x.Transition > 0 {
		footer += fmt.Sprintf(" · Decision #%d", x.Transition)
	}
	if x.Profiles != "" {
		footer += " · " + shortText(x.Profiles, 150)
	}
	embed := object{"title": shortText(title, 120), "color": color, "description": description,
		"timestamp": time.UnixMilli(x.At).UTC().Format(time.RFC3339Nano), "footer": object{"text": footer}}
	if x.Link != "" {
		embed["url"] = x.Link
	}
	body, _ := json.Marshal(object{"embeds": []object{embed}, "allowed_mentions": object{"parse": []string{}}})
	return body
}
func shortLines(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func retryDelay(value string) int64 {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 {
		return 0
	}
	return int64(math.Ceil(min(seconds, 365*86400) * 1000))
}
func (d *discord) send(ctx context.Context, x notification, t int64) sendResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(discordBody(x, t)))
	if err != nil {
		return sendResult{problem: "Invalid webhook configuration", permanent: true}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		// Even wrapped URL errors can contain the complete credential.
		return sendResult{problem: "Connection failed or timed out"}
	}
	defer resp.Body.Close()
	var result sendResult
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	var response struct {
		ID    string      `json:"id"`
		Retry json.Number `json:"retry_after"`
	}
	valid := err == nil && len(data) <= 65536 && json.Unmarshal(data, &response) == nil
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		result.pause = retryDelay(resp.Header.Get("X-RateLimit-Reset-After"))
	}
	switch {
	case resp.StatusCode == 429:
		result.problem = "Discord rate limit"
		result.pause = max(result.pause, retryDelay(resp.Header.Get("Retry-After")), 1000)
		if valid {
			result.pause = max(result.pause, retryDelay(response.Retry.String()))
		}
	case resp.StatusCode >= 500 || resp.StatusCode == 408:
		result.problem = "Discord temporarily unavailable"
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404:
		result.problem = "Webhook unavailable or revoked"
		result.permanent = true
	case resp.StatusCode >= 300:
		result.problem = fmt.Sprintf("Discord rejected request (HTTP %d)", resp.StatusCode)
		result.permanent = true
	default:
		id, e := strconv.ParseUint(response.ID, 10, 64)
		if resp.StatusCode == 200 && valid && e == nil && id > 0 && strconv.FormatUint(id, 10) == response.ID {
			result.message = response.ID
		} else {
			result.problem = "Discord acceptance unconfirmed"
		}
	}
	return result
}
