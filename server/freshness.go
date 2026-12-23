package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

type envField struct {
	At    int64    `json:"at"`
	Value *float64 `json:"value"`
	Age   int64    `json:"age_ms,omitempty"`
}
type fieldSet map[string]envField

// Keep the latest packet intact. Look back only within the freshness
// interval and same session for other channels sent independently.
func environmentFields(ctx context.Context, tx *sql.Tx, node string, r object, from int64) error {
	fields := fieldSet{}
	r["fields"] = fields
	add := func(at int64, b []byte) error {
		var data object
		if e := json.Unmarshal(b, &data); e != nil {
			return e
		}
		for _, c := range envChannels {
			value, present := data[c.key]
			if _, found := fields[c.key]; found || !present {
				continue
			}
			field := envField{At: at}
			if x, ok := value.(float64); ok {
				field.Value = &x
			}
			if age, ok := data[c.key+"_age_s"].(float64); ok {
				field.Age = int64(age * 1000)
			}
			fields[c.key] = field
		}
		return nil
	}
	end := r["at"].(int64)
	if e := add(end, r["data"].(json.RawMessage)); e != nil {
		return e
	}
	if end < from || r["gateway"] != "" {
		return nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT at,data FROM readings WHERE node=? AND kind='ENV' AND session=? AND mode=? AND suspect=0 AND repeated=0 AND at BETWEEN ? AND ? ORDER BY at DESC,extended DESC,id DESC LIMIT -1 OFFSET 1`, node, r["session"], r["mode"], from, end)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var data []byte
		if e = rows.Scan(&at, &data); e != nil {
			return e
		}
		if e = add(at, data); e != nil {
			return e
		}
		if len(fields) == len(envChannels) {
			break
		}
	}
	return rows.Err()
}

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
			values, _ := v["fields"].(fieldSet)
			for _, channel := range envChannels {
				f, ok := values[channel.key]
				if !ok {
					continue
				}
				fault := diag != nil && diagAt >= f.At && diagAt <= t && (!same || health["serial_connected"] == false || health["environment_stale"] == true || flags[channel.health] == true)
				fields[channel.key] = stale || t-f.At+f.Age > limit || fault
			}
			v["field_stale"] = fields
		}
	}
}
