package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type object = map[string]any
type sample struct {
	node, source, site, kind, session, gateway, mode, record, seq, stamp, basis, key string
	tick                                                                             *int64
	at, seen                                                                         int64
	data                                                                             string
	hash                                                                             [32]byte
	suspect                                                                          bool
	invalidStamp                                                                     bool
}

var invalid = errors.New("malformed")
var missingSource = errors.New("missing source")
var invalidSource = errors.New("invalid or contradictory source")
var unsupported = errors.New("unsupported")
var mismatch = errors.New("topic mismatch")
var nodeID = regexp.MustCompile("^[A-Za-z0-9_.-]{1,64}$")
var routes = map[string]string{"MOT": "telemetry/motion", "ENV": "telemetry/environment", "POS": "telemetry/position", "HB": "diagnostics", "HEALTH": "diagnostics"}
var motion = []string{"rms_g", "peak_g", "roll_deg", "pitch_deg"}
var sourceID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")

// The mask describes the four SSP channels, independent of publisher identity.
var envChannels = []struct {
	key, health string
	bit         uint64
	min, max    float64
}{
	{"temperature_c", "temperature", 1, -40, 80},
	{"humidity_percent", "humidity", 2, 0, 100},
	{"rain_raw", "rain", 4, 0, 4095},
	{"soil_raw", "soil", 8, 0, 4095},
	{"pressure_hpa", "pressure", 0, math.SmallestNonzeroFloat64, math.MaxFloat64},
	{"light_lux", "ambient_light", 0, 0, math.MaxFloat64},
}

func validEnvironment(d object, ssp bool) bool {
	mask, hasMask := uintField(d["valid_mask"], 8)
	if (ssp || has(d, "valid_mask")) && !hasMask {
		return false
	}
	observed := false
	for _, c := range envChannels {
		v, present := d[c.key]
		if c.bit != 0 && hasMask {
			if ssp && !present || (mask&c.bit != 0) != (v != nil) {
				return false
			}
		}
		if age, ok := d[c.key+"_age_s"]; ok && (!present || !number(age, 0, math.MaxInt32)) {
			return false
		}
		if !present {
			continue
		}
		observed = true
		if v == nil { // Explicit failed measurement.
			continue
		}
		if !number(v, c.min, c.max) {
			return false
		}
		if c.key == "rain_raw" || c.key == "soil_raw" {
			if _, ok := uintField(v, 12); !ok {
				return false
			}
		}
	}
	return observed
}

func str(v any) string            { s, _ := v.(string); return s }
func boolean(v any) bool          { _, ok := v.(bool); return ok }
func has(m object, k string) bool { _, ok := m[k]; return ok }
func uintField(v any, bits int) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, e := strconv.ParseUint(string(n), 10, bits)
	return u, e == nil
}
func number(v any, min, max float64) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	f, e := n.Float64()
	return e == nil && f >= min && f <= max
}

const earliestUTC = 946684800000 // 2000-01-01 UTC, milliseconds
const clockSkewMS = 5000

var utcFormat = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$`)

func timestamp(s string) (int64, bool) {
	if !utcFormat.MatchString(s) {
		return 0, false
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	return t.UnixMilli(), e == nil && t.Year() > 0
}
func encode(v any) string { b, _ := json.Marshal(v); return string(b) }
func decode(prefix, topic string, b []byte, seen int64) (s sample, err error) {
	if !utf8.Valid(b) || !json.Valid(b) {
		return s, invalid
	}
	var m object
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if dec.Decode(&m) != nil || m == nil || !finite(m, 0) {
		return s, invalid
	}
	s.node = str(m["node_id"])
	s.seen = seen
	path := prefix + "/" + s.node + "/"
	if !nodeID.MatchString(s.node) || !strings.HasPrefix(topic, path) {
		return s, mismatch
	}
	suffix := topic[len(path):]
	if _, ok := uintField(m["schema_version"], 32); !ok {
		return s, invalid
	}
	if m["schema_version"] != json.Number("1") {
		return s, unsupported
	}
	s.gateway = str(m["gateway_session_id"])
	s.site = str(m["site_id"])
	if has(m, "gateway_session_id") && s.gateway == "" || has(m, "site_id") && s.site == "" {
		return s, invalid
	}
	if !has(m, "source") {
		return s, missingSource
	}
	s.source = str(m["source"])
	if !sourceID.MatchString(s.source) || m["gateway"] == "landslided" && s.source != "gateway" {
		return s, invalidSource
	}
	s.mode = str(m["deployment_mode"])
	if has(m, "deployment_mode") && s.mode != "portable" && s.mode != "stationary" {
		return s, invalid
	}
	if suffix == "meta" || suffix == "status" {
		if has(m, "message_type") {
			return s, mismatch
		}
		s.kind = suffix
		if suffix == "status" {
			if !boolean(m["online"]) || str(m["reason"]) == "" {
				return s, invalid
			}
		} else {
			if has(m, "gateway") && str(m["gateway"]) == "" {
				return s, invalid
			}
			if has(m, "capabilities") {
				caps, ok := m["capabilities"].(object)
				if !ok {
					return s, invalid
				}
				for _, v := range caps {
					if !boolean(v) {
						return s, invalid
					}
				}
			}
		}
		s.data = encode(m)
		s.hash = sha256.Sum256([]byte(s.data))
		return s, nil
	}
	s.kind = str(m["message_type"])
	if s.kind == "" {
		return s, invalid
	}
	if routes[s.kind] == "" {
		return s, unsupported
	}
	if routes[s.kind] != suffix {
		return s, mismatch
	}
	s.session = str(m["session_id"])
	if s.session == "" {
		return s, invalid
	}
	d, _ := m["data"].(object)
	gw := s.gateway != ""
	if gw && s.kind == "HEALTH" {
		if has(m, "sequence") || has(m, "data") || has(m, "record_id") {
			return s, invalid
		}
		s.basis = "reported_at"
		d = object{}
	} else {
		bits, tickKey := 64, "source_uptime_ms"
		s.basis = "measured_at"
		if gw {
			bits, tickKey = 32, "mcu_uptime_ms"
			s.basis = "received_at"
		} else if s.mode == "" {
			return s, invalid
		}
		seq, ok := uintField(m["sequence"], bits)
		tick, good := uintField(m[tickKey], bits)
		if !ok || !good || tick > math.MaxInt64 || d == nil || !gw && seq == 0 {
			return s, invalid
		}
		t := int64(tick)
		s.tick = &t
		s.seq = strconv.FormatUint(seq, 10)
		s.key = encode([]string{s.session, s.seq})
		if has(m, "record_id") {
			s.record = str(m["record_id"])
			if !gw || s.record == "" || s.kind != "ENV" && s.kind != "MOT" && s.kind != "POS" {
				return s, invalid
			}
			s.key = encode([]string{s.record})
			// Preserve pre-source landslided MOT/ENV digests on migrated retries.
			if s.source == "gateway" && s.kind != "POS" {
				delete(m, "source")
			}
		}
	}
	s.hash = sha256.Sum256([]byte(encode(m)))
	// Gateway timer snapshots have no sequence. Coalesce only identical
	// envelopes (including reported_at) across a commit/PUBACK crash.
	if gw && s.kind == "HEALTH" {
		s.key = "health:" + string(s.hash[:])
	}
	s.stamp = str(m[s.basis])
	at, ok := timestamp(s.stamp)
	if !ok {
		s.invalidStamp = true
		return s, invalid
	}
	s.at = at
	if at > seen+clockSkewMS || at < earliestUTC {
		s.invalidStamp = at < earliestUTC
		s.suspect = true
		s.at = seen
	}
	switch s.kind {
	case "MOT":
		if !validMotion(d, gw) {
			return s, invalid
		}
		if has(m, "quality") {
			d["quality"] = m["quality"]
		}
	case "ENV":
		if !validEnvironment(d, gw) {
			return s, invalid
		}
	case "POS":
		if !decodePosition(&s, d, at) {
			return s, invalid
		}
	case "HB", "HEALTH":
		if d["battery_pct"] != nil && !number(d["battery_pct"], 0, 100) {
			return s, invalid
		}
		for _, k := range []string{"motion_stale", "environment_stale", "location_updates_paused", "background_location_enabled", "background_monitoring_enabled"} {
			if has(d, k) && !boolean(d[k]) {
				return s, invalid
			}
		}
		if s.kind == "HB" {
			_, heap := uintField(d["free_heap_bytes"], 32)
			flags, ok := uintField(d["flags"], 8)
			if !heap || !ok || d["uart_tx_error"] != (flags&1 != 0) {
				return s, invalid
			}
		}
		diagnostics := d
		if gw {
			h, ok := m["health"].(object)
			if !ok || !boolean(h["serial_connected"]) {
				return s, invalid
			}
			diagnostics = h
			for _, k := range []string{"health", "statistics", "last_heartbeat", "storage", "delivery"} {
				if has(m, k) {
					d[k] = m[k]
				}
			}
		}
		for _, k := range []string{"receiver_connected", "fix_available"} {
			if has(diagnostics, k) && !boolean(diagnostics[k]) {
				return s, invalid
			}
		}
	}
	s.data = encode(d)
	return s, nil
}

// Keep stamp and basis as the original envelope clock. Only a usable fix
// supplies the POS history and freshness clock, even for a cached snapshot.
func decodePosition(s *sample, d object, envelope int64) bool {
	if d["valid"] != true || !number(d["latitude_deg"], -90, 90) ||
		!number(d["longitude_deg"], -180, 180) || !number(d["fix_age_s"], 0, math.MaxFloat64) {
		return false
	}
	if v := d["altitude_m"]; v != nil && !number(v, -math.MaxFloat64, math.MaxFloat64) {
		return false
	}
	for _, key := range []string{"horizontal_accuracy_m", "hdop"} {
		if v := d[key]; v != nil && !number(v, 0, math.MaxFloat64) {
			return false
		}
	}
	for _, key := range []string{"satellites", "fix_quality"} {
		if v := d[key]; v != nil {
			if n, ok := uintField(v, 8); !ok || key == "fix_quality" && n == 0 {
				return false
			}
		}
	}
	fix, ok := timestamp(str(d["fix_at"]))
	if d["fix_time_source"] == "untrusted" {
		s.suspect = true
		return d["fix_at"] == nil || ok
	}
	if has(d, "fix_time_source") && d["fix_time_source"] != "receiver" && d["fix_time_source"] != "estimated" {
		return false
	}
	if !ok || fix > envelope+clockSkewMS {
		return false
	}
	if fix < earliestUTC || fix > s.seen+clockSkewMS {
		s.suspect = true
	} else if !s.suspect {
		s.at = fix
	}
	return true
}

func finite(v any, depth int) bool {
	if depth > 32 {
		return false
	}
	switch x := v.(type) {
	case json.Number:
		_, e := x.Float64()
		return e == nil
	case object:
		for _, item := range x {
			if !finite(item, depth+1) {
				return false
			}
		}
	case []any:
		for _, item := range x {
			if !finite(item, depth+1) {
				return false
			}
		}
	}
	return true
}
func validMotion(d object, gw bool) bool {
	if !boolean(d["valid"]) {
		return false
	}
	valid := d["valid"] == true
	for i, k := range motion {
		v := d[k]
		if !has(d, k) {
			return false
		}
		if !valid {
			if v != nil {
				return false
			}
			continue
		}
		if i >= 2 && !gw && v == nil {
			continue
		}
		bound := []float64{8, 8, 180.001, 90.001}[i]
		if !gw && i < 2 {
			bound = math.MaxFloat64
		}
		low := -bound
		if i < 2 {
			low = 0
		}
		if !number(v, low, bound) {
			return false
		}
	}
	if gw || has(d, "impact_events") || has(d, "vibration_events") {
		for _, k := range []string{"impact_events", "vibration_events"} {
			if _, ok := uintField(d[k], 32); !ok {
				return false
			}
		}
	}
	if gw {
		flags, ok := uintField(d["flags"], 8)
		if !ok {
			return false
		}
		for i, k := range []string{"vibration_active", "impact", "valid", "overrun", "i2c_fault"} {
			if d[k] != (flags&(1<<i) != 0) {
				return false
			}
		}
		return true
	}
	if !valid {
		return has(d, "impact") && d["impact"] == nil && has(d, "vibration_active") && (d["vibration_active"] == nil || boolean(d["vibration_active"]))
	}
	return boolean(d["impact"]) && boolean(d["vibration_active"]) && (d["crest_factor"] == nil || number(d["crest_factor"], 0, math.MaxFloat64))
}
