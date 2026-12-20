package main

import "encoding/json"

// V1 advertises capabilities but no publication schedule. Position zero
// explicitly means continuous, while omission leaves the mode unknown.
type cadence struct {
	Env      int64  `json:"env_s"`
	Health   int64  `json:"health_s"`
	Position *int64 `json:"position_s"`
}

func (c cadence) limit(kind string) int64 {
	switch kind {
	case "MOT":
		return 5000
	case "ENV":
		return max(15000, 3*c.Env*1000)
	case "HEALTH":
		return max(20000, 2*c.Health*1000)
	case "HB":
		return 15000
	case "POS":
		if c.Position == nil {
			return 30000
		}
		if *c.Position == 0 {
			return 10000
		}
		return (2*(*c.Position) + 30) * 1000
	}
	return 0
}
func applyFreshness(n object, latest map[string]object, t int64, c cadence) {
	diag := latest["HEALTH"]
	diagKind := "HEALTH"
	if hb := latest["HB"]; hb != nil && (diag == nil || hb["at"].(int64) > diag["at"].(int64)) {
		diag = hb
		diagKind = "HB"
	}
	var status struct{ Online bool }
	if raw, ok := n["status"].(json.RawMessage); ok {
		json.Unmarshal(raw, &status)
	}
	state := "Unknown"
	var health object
	var diagAt int64
	if diag != nil {
		diagAt = diag["at"].(int64)
		state = "Stale"
		if age := t - diagAt; age >= 0 && age <= c.limit(diagKind) {
			state = "Reporting"
		}
		json.Unmarshal(diag["data"].(json.RawMessage), &health)
		if inner, ok := health["health"].(object); ok {
			health = inner
		}
	} else if n["last_seen"] != nil {
		state = "Unverified"
	}
	if n["status"] != nil && !status.Online {
		state = "Disconnected"
	}
	n["state"] = state
	for k, v := range latest {
		at := v["at"].(int64)
		age := t - at
		limit := c.limit(k)
		// Only later evidence can invalidate a capture. A backlog, PUBACK
		// or retained status cannot change the capture clock.
		covered := diag != nil && diagAt >= at && diagAt <= t
		same := diag != nil && diag["session"] == v["session"]
		stale := age < 0 || age > limit || covered && !same
		if covered && same {
			stale = stale || (k == "MOT" || k == "ENV") && health["serial_connected"] == false ||
				k == "MOT" && health["motion_stale"] == true || k == "ENV" && health["environment_stale"] == true
		}
		v["stale"] = stale
		v["ttl_ms"] = limit
		if k == "ENV" {
			flags, _ := health["environment_fields_stale"].(object)
			fields := object{}
			for key, name := range map[string]string{"temperature_c": "temperature", "humidity_percent": "humidity", "rain_raw": "rain", "soil_raw": "soil"} {
				fields[key] = stale || covered && same && flags[name] == true
			}
			v["field_stale"] = fields
		}
	}
}
