package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The evaluator knows only the destination fingerprint. The URL stays in
// the HTTP adapter, never in a policy, event, log or dashboard response.
type notifications struct {
	mode, destination, dashboard string
	configured                   bool
	minimum                      int
	maxAge, lossDelay            int64
	retained, restored           bool
	provider                     notificationProvider
	wake                         chan struct{}
}
type notificationProvider interface {
	send(context.Context, notification, int64) sendResult
}
type sendResult struct {
	message, problem string
	permanent        bool
	pause            int64 // destination-wide delay in ms
}

func (n notifications) modeName() string {
	if n.mode == "" {
		return "disabled"
	}
	return n.mode
}
func (n notifications) signal() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

var discordEndpoint = regexp.MustCompile(`^https://discord\.com/api/(?:v10/)?webhooks/([1-9][0-9]{15,19})/([A-Za-z0-9_-]{32,200})$`)

func readNotifications(warningMode string) (notifications, error) {
	n := notifications{mode: env("NOTIFICATION_MODE", "disabled"), dashboard: strings.TrimSuffix(env("DASHBOARD_URL", ""), "/"), wake: make(chan struct{}, 1)}
	if !slices.Contains([]string{"disabled", "dry-run", "enabled"}, n.mode) {
		return n, errors.New("invalid SW_NOTIFICATION_MODE (disabled, dry-run or enabled)")
	}
	if env("NOTIFICATION_PROVIDER", "discord") != "discord" {
		return n, errors.New("SW_NOTIFICATION_PROVIDER must be discord")
	}
	if n.mode == "enabled" && warningMode != "experimental" {
		return n, errors.New("enabled notifications require experimental mode in SW_WARNING_PROFILE")
	}
	n.minimum = slices.Index(levels, strings.ToUpper(env("NOTIFICATION_MIN_LEVEL", "warning")))
	if n.minimum < watch {
		return n, errors.New("SW_NOTIFICATION_MIN_LEVEL must be watch, warning or critical")
	}
	var err error
	seconds := func(name, fallback string, lo, hi int) int64 {
		v, e := strconv.Atoi(env(name, fallback))
		if e != nil || v < lo || v > hi {
			err = fmt.Errorf("SW_%s must be %d to %d seconds", name, lo, hi)
		}
		return int64(v) * 1000
	}
	n.maxAge = seconds("NOTIFICATION_MAX_AGE_S", "900", 30, 86400)
	n.lossDelay = seconds("NOTIFICATION_LOSS_S", "0", 0, 86400)
	flag := func(name string) bool {
		v := env(name, "false")
		if v != "true" && v != "false" {
			err = fmt.Errorf("SW_%s must be true or false", name)
		}
		return v == "true"
	}
	n.retained = flag("NOTIFICATION_RETAINED")
	n.restored = flag("NOTIFICATION_RESTORED")
	if err != nil {
		return n, err
	}
	if n.dashboard != "" {
		u, e := url.Parse(n.dashboard)
		if e != nil || len(n.dashboard) > 512 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || n.dashboard != "https://"+u.Host {
			return n, errors.New("SW_DASHBOARD_URL must be a public HTTPS origin")
		}
	}
	raw := env("DISCORD_WEBHOOK_URL", "")
	n.configured = raw != ""
	match := discordEndpoint.FindStringSubmatch(raw)
	if n.configured && match == nil {
		return n, errors.New("invalid SW_DISCORD_WEBHOOK_URL (expected Discord HTTPS webhook endpoint without query or fragment)")
	}
	switch n.mode {
	case "enabled":
		if !n.configured {
			return n, errors.New("enabled notifications require SW_DISCORD_WEBHOOK_URL")
		}
		if n.dashboard == "" {
			return n, errors.New("enabled notifications require SW_DASHBOARD_URL")
		}
		n.destination = fmt.Sprintf("%x", sha256.Sum256([]byte(match[1]+"/"+match[2])))
		n.provider = newDiscord(raw)
	case "dry-run":
		n.destination = "local"
	}
	return n, nil
}

// Immutable, provider-independent snapshot. No operator notes, location,
// full assessment documents or live reads during delivery.
type notification struct {
	ID           int64    `json:"id,omitempty"`
	Transition   int64    `json:"transition_id,omitempty"`
	Site         string   `json:"site,omitempty"`
	Name         string   `json:"name,omitempty"`
	Category     string   `json:"category"`
	Previous     string   `json:"previous,omitempty"`
	State        string   `json:"state,omitempty"`
	At           int64    `json:"at"`
	Evidence     int64    `json:"evidence_at,omitempty"`
	Rule         string   `json:"rule,omitempty"`
	Reason       string   `json:"reason"`
	Quality      string   `json:"quality,omitempty"`
	SAI          *float64 `json:"sai,omitempty"`
	Partial      *float64 `json:"observed,omitempty"`
	Weight       float64  `json:"weight"`
	Measurements []string `json:"measurements,omitempty"`
	Profiles     string   `json:"profiles,omitempty"`
	Experiment   string   `json:"experiment,omitempty"`
	Link         string   `json:"link,omitempty"`
}

func (n notifications) snapshot(c warningChange, category string) notification {
	v := c.view
	r := v.Result
	x := notification{Site: v.Site, Name: shortText(v.Name, 96), Category: category, At: v.At, State: v.State, Quality: v.Quality,
		Evidence: v.LastSupport, SAI: r.SAI, Weight: r.Weight, Profiles: fmt.Sprintf("%s v%d · %s v%d", v.Profile, v.Version, r.Profile, r.Version)}
	if n.dashboard != "" {
		x.Link = n.dashboard + "/#site/" + url.PathEscape(v.Site)
	}
	if r.SAI == nil && r.Weight > 0 {
		x.Partial = &r.Observed
	}
	switch category {
	case "retained":
		x.Reason = "Warning retained. Supporting evidence is missing."
		if v.Recovery != nil {
			for _, b := range v.Recovery.Blockers {
				if b.Code == "original_source_missing" && len(x.Measurements) < 4 {
					x.Measurements = append(x.Measurements, "Missing · "+b.Node+"/"+b.Channel)
				}
			}
		}
		return x
	case "restored":
		x.Reason = "Required observations are available again. The warning state is unchanged."
		x.Evidence = v.Latest
		return x
	case "loss":
		x.Reason = "All eligible stations stopped reporting. Current site conditions are unknown."
		x.Evidence = v.Summary.LastValid
		return x
	}
	x.Transition, x.Previous, x.Rule = v.Transition, c.old.State, v.Trigger
	switch {
	case x.State == "NORMAL":
		x.Reason = "The evaluator confirmed a return to NORMAL."
	case category == "recovery":
		x.Reason = "Recovery in progress. The evaluator confirmed a lower warning level."
	case strings.HasPrefix(x.Rule, "inclination_"):
		x.Reason = "Relative inclination stayed above the configured threshold."
	case x.Rule == "progressive_critical":
		x.Reason = "The evaluator confirmed progressive displacement."
	default:
		x.Reason = "The configured score and evidence conditions persisted."
	}
	// An override may have been confirmed on a different node from the
	// score winner. Prefer the actual triggering instrument for T and D.
	for i, key := range []string{"T", "D", "S", "R"} {
		f := r.Features[key]
		if i < 2 && v.Confirmed != nil && v.Confirmed.Node != "" {
			f = saiFeature{}
			for _, node := range r.Nodes {
				if node.ID == v.Confirmed.Node {
					f = node.Features[key]
					f.Node = node.ID
					break
				}
			}
		}
		if !f.Available || f.Value == nil || f.Node == "" {
			continue
		}
		label := []string{"Inclination", "Trend", "Relative soil moisture", "Surface wetness"}[i]
		unit := []string{"°", "°/min", "%", "%"}[i]
		x.Measurements = append(x.Measurements, label+" "+fixedText(f.Value, []int{2, 2, 1, 1}[i])+unit+" · "+f.Node)
	}
	return x
}
func shortText(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

func (x notification) title() string {
	switch x.Category {
	case "test":
		return "Test notification"
	case "loss":
		return "Site telemetry unavailable"
	case "retained":
		return x.State + " retained"
	case "restored":
		return "Evidence restored · " + x.State
	case "recovery":
		if x.State == "NORMAL" {
			return "Return to NORMAL"
		}
		return "Recovery to " + x.State
	default:
		return x.State + " escalation"
	}
}
func (x notification) summary() string {
	parts := []string{x.Reason}
	if x.Previous != "" {
		parts = append(parts, x.Previous+" → "+x.State)
	}
	if x.Experiment != "" {
		parts = append(parts, "Laboratory run · "+x.Experiment)
	}
	parts = append(parts, x.Measurements...)
	if x.SAI != nil {
		parts = append(parts, "SAI "+fixedText(x.SAI, 1)+" / 100")
	} else if x.Partial != nil {
		parts = append(parts, "Observed contribution "+fixedText(x.Partial, 1)+" points")
	}
	if x.Quality != "" {
		parts = append(parts, fmt.Sprintf("Evidence · %s · %.1f%% weight", x.Quality, 100*x.Weight))
	}
	if x.Evidence > 0 {
		parts = append(parts, "Evidence · "+time.UnixMilli(x.Evidence).UTC().Format(time.RFC3339Nano))
	}
	return strings.Join(parts, "\n")
}
