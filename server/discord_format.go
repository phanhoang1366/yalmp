package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type discordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

type discordEmbed struct {
	Title       string         `json:"title"`
	URL         string         `json:"url,omitempty"`
	Color       int            `json:"color"`
	Description string         `json:"description"`
	Fields      []discordField `json:"fields,omitempty"`
	Timestamp   string         `json:"timestamp"`
	Footer      struct {
		Text string `json:"text"`
	} `json:"footer"`
}

// Bound UTF-16 units as well as Unicode characters. Never cut a surrogate pair.
func discordLimit(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	used, cut := 0, 0
	for i, r := range s {
		if used < limit {
			cut = i
		}
		used += utf16.RuneLen(r)
		if used > limit {
			return s[:cut] + "…"
		}
	}
	return s
}

var discordEscapes = strings.NewReplacer("@", "＠", "<", "‹", ">", "›", "*", "∗", "_", "＿", "[", "［", "]", "］", "`", "’", "|", "¦", "\\", "／", "~", "∼")

func discordPlain(s string) string {
	return discordEscapes.Replace(strings.Join(strings.Fields(s), " "))
}

// At most three inline fields and three full-width fields. With a 256-unit
// title/footer and 1100-unit description even the worst case fits 6000.
func (e *discordEmbed) field(name, value string, inline bool) {
	if value == "" {
		return
	}
	limit := 1024
	if inline {
		limit = 256
	}
	e.Fields = append(e.Fields, discordField{discordLimit(name, 64), discordLimit(value, limit), inline})
}

var discordLevels = map[string]struct {
	icon  string
	color int
}{
	"NORMAL":     {"🟢", 0x2ecc71},
	"WATCH":      {"🟡", 0xf1c40f},
	"WARNING":    {"🟠", 0xe67e22},
	"CRITICAL":   {"🔴", 0xe74c3c},
	"UNASSESSED": {"⚪", 0x95a5a6},
}

func (x notification) direction() string {
	switch x.Category {
	case "loss":
		return "Assessment unavailable"
	case "retained":
		return "Warning retained"
	case "restored":
		return "Evidence restored"
	}
	switch {
	case x.State == "UNASSESSED":
		return "Assessment unavailable"
	case x.Rule == "initial_normal" || x.State == "NORMAL" && x.Previous == "UNASSESSED":
		return "Initial assessment"
	case x.Category == "recovery":
		if x.State == "NORMAL" && slices.Index(levels, x.Previous) >= watch {
			return "Recovered"
		}
		return "Recovering"
	case x.Category == "escalation":
		return "Escalation"
	}
	return "Assessment update"
}

func (x notification) assessment(inlineSAI bool) string {
	var lines []string
	if x.SAI != nil {
		if !inlineSAI {
			lines = append(lines, "**SAI** "+fixedText(x.SAI, 1)+" / 100")
		}
	} else if x.Partial != nil {
		lines = append(lines, "**Observed contribution** "+fixedText(x.Partial, 1)+" points")
	}
	if x.Quality != "" {
		quality := map[string]string{
			"good":         "Complete evidence",
			"degraded":     "⚠ Degraded evidence",
			"insufficient": "⚠ Insufficient evidence",
			"unavailable":  "⚠ Evidence unavailable",
			"paused":       "Monitoring paused",
		}[x.Quality]
		if quality == "" {
			quality = "Evidence · " + discordPlain(x.Quality)
		}
		pct := strings.TrimSuffix(strconv.FormatFloat(x.Weight*100, 'f', 1, 64), ".0")
		lines = append(lines, quality+" · "+pct+"% coverage by weight")
	}
	return strings.Join(lines, "\n")
}

func (e *discordEmbed) evidence(x notification) {
	// Keep the site score separate from the instruments behind the displayed
	// measurements. A full index may still have degraded warning evidence.
	inlineSAI := x.SAI != nil && (x.Category == "recovery" || strings.HasPrefix(x.Rule, "score_"))
	maxMetrics := 3
	if inlineSAI {
		maxMetrics--
		if x.Category != "recovery" {
			e.field("SAI", fixedText(x.SAI, 1)+" / 100", true)
		}
	}
	var sources, labels []string
	for _, m := range x.Metrics[:min(len(x.Metrics), maxMetrics)] {
		if m.Label == "" || m.Value == "" {
			continue
		}
		name := discordPlain(m.Label)
		value := "**" + discordLimit(discordPlain(m.Value), 80) + "**"
		if m.Note != "" {
			value += "\n" + discordPlain(m.Note)
		}
		e.field(name, value, true)
		if m.Node == "" {
			continue
		}
		if i := slices.Index(sources, m.Node); i >= 0 {
			labels[i] += " · " + name
		} else {
			sources = append(sources, m.Node)
			labels = append(labels, name)
		}
	}
	if inlineSAI && x.Category == "recovery" {
		e.field("SAI", fixedText(x.SAI, 1)+" / 100", true)
	}
	e.field("Assessment", x.assessment(inlineSAI), false)
	var lines []string
	for i, id := range sources {
		// MQTT IDs can contain '_' and '-' which are literal inside code spans.
		if !nodeID.MatchString(id) {
			id = discordLimit(discordPlain(id), 64)
		}
		line := "`" + id + "`"
		if len(sources) > 1 {
			line = discordLimit(labels[i], 150) + " — " + line
		}
		lines = append(lines, line)
	}
	if len(lines) == 1 {
		e.field("Source", lines[0], false)
	} else {
		e.field("Sources", strings.Join(lines, "\n"), false)
	}
	// Legacy rows contain display strings, with no recoverable per-field metadata.
	if len(x.Measurements) > 0 {
		label := "Recorded measurements"
		if x.Category == "retained" {
			label = "Missing evidence"
		}
		lines = nil
		for _, s := range x.Measurements {
			lines = append(lines, discordPlain(s))
		}
		e.field(label, strings.Join(lines, "\n"), false)
	}
}

func discordBody(x notification, t int64) []byte {
	e := discordEmbed{Timestamp: time.UnixMilli(x.At).UTC().Format(time.RFC3339Nano)}
	site := x.Site
	if !nodeID.MatchString(site) {
		site = discordLimit(discordPlain(site), 100)
	}
	if x.Category == "test" {
		e.Title = "🔵 SlopeWatch — Test notification"
		e.Color = 0x3498db
		e.Description = "Discord webhook connectivity test.\nNo warning state has changed."
		site = "Test notification"
	} else {
		state := x.State
		if _, ok := discordLevels[state]; !ok {
			state = "UNASSESSED"
		}
		style := discordLevels[state]
		name := discordPlain(x.Name)
		if name == "" {
			name = site
		}
		e.Title = discordLimit(style.icon+" "+state+" — "+name, 256)
		e.Color = style.color
		e.URL = x.dashboardLink()
		transition := state
		if _, ok := discordLevels[x.Previous]; ok {
			transition = x.Previous + " → " + state
		}
		e.Description = "**" + transition + "** · " + x.direction()
		if x.Reason != "" {
			e.Description += "\n\n" + discordLimit(discordPlain(x.Reason), 760)
		}
		if x.Experiment != "" {
			e.Description += "\nLaboratory run · " + discordLimit(discordPlain(x.Experiment), 100)
		}
		if x.Evidence > 0 && x.Evidence < x.At && (x.Category == "loss" || x.Category == "retained") {
			e.Description += fmt.Sprintf("\nLast supporting observation <t:%d:R>", x.Evidence/1000)
		}
		e.evidence(x)
	}
	if t-x.At >= 30000 {
		e.Description = "**Delayed** · " + e.Description
	}
	e.Description = discordLimit(e.Description, 1100)
	e.Footer.Text = discordLimit(fmt.Sprintf("Experimental monitoring · %s · #%d", site, x.ID), 256)
	body, _ := json.Marshal(object{"embeds": []discordEmbed{e}, "allowed_mentions": object{"parse": []string{}}})
	return body
}

// Accept only the same origin plus site route that the snapshot writer creates.
func (x notification) dashboardLink() string {
	if x.Link == "" || x.Site == "" {
		return ""
	}
	origin, ok := strings.CutSuffix(x.Link, "/#site/"+url.PathEscape(x.Site))
	if !ok || !validDashboardOrigin(origin) {
		return ""
	}
	return x.Link
}
