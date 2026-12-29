package main

type publisherInfo struct {
	Capabilities map[string]bool
	Mode         string `json:"deployment_mode"`
}

// Member checks explain the current assessment. They never change feature
// selection, the reporting denominator, maintenance or warning decisions.
type memberCheck struct {
	Discovered    bool              `json:"discovered"`
	LastReceived  int64             `json:"last_received_at,omitempty"`
	PublishedSite string            `json:"published_site,omitempty"`
	Mode          string            `json:"deployment_mode,omitempty"`
	Capabilities  map[string]bool   `json:"capabilities"`
	Conflicts     []string          `json:"conflicts,omitempty"`
	Baseline      string            `json:"baseline"`
	Inputs        map[string]string `json:"inputs"`
	Readiness     string            `json:"readiness"`
}

func (a *app) memberCheck(site string, at int64, registered bool, station object, meta publisherInfo, latest map[string]object, report object, score saiNode) memberCheck {
	caps := meta.Capabilities
	c := memberCheck{
		Discovered: registered, PublishedSite: str(station["site"]), Mode: meta.Mode,
		Capabilities: caps, Baseline: "not_applicable", Inputs: map[string]string{},
	}
	for _, key := range []string{"last_seen", "status_seen", "meta_seen"} {
		seen, _ := station[key].(int64)
		c.LastReceived = max(c.LastReceived, seen)
	}
	// Prefer measurement evidence over retained metadata. Some gateways
	// do not publish a mode. A missing mode remains unknown.
	var last int64
	for _, sample := range latest {
		t := sample["at"].(int64)
		if m := str(sample["mode"]); m != "" && (t > last || t == last && m == "portable") {
			last, c.Mode = t, m
		}
	}
	movement, _ := report["movement"].(object)
	if c.PublishedSite != "" && c.PublishedSite != site {
		c.Conflicts = append(c.Conflicts, "site_mismatch")
	}
	if score.expectsMotion && (c.Mode == "portable" || movement["state"] == "portable") {
		c.Conflicts = append(c.Conflicts, "portable_motion")
	}
	// Stationary alone does not require an accelerometer. Flag explicit
	// contradictions with observed motion or an installed calibration.
	if enabled, known := caps["accelerometer"]; known && !enabled && latest["MOT"]["stale"] == false {
		c.Conflicts = append(c.Conflicts, "motion_disabled")
	}
	if enabled, known := caps["soil_moisture"]; known && !enabled && a.profiles.At(score.ID, "soil", at) != nil {
		c.Conflicts = append(c.Conflicts, "soil_disabled")
	}
	if enabled, known := caps["surface_wetness"]; known && !enabled && a.profiles.At(score.ID, "rain", at) != nil {
		c.Conflicts = append(c.Conflicts, "rain_disabled")
	}
	var keys []string
	if score.expectsMotion {
		keys = append(keys, "T", "D", "V")
		c.Baseline = "unknown"
		if b, _ := movement["reference"].(*reference); b != nil {
			c.Baseline = "available"
		} else if movement["state"] != "portable" && (caps["accelerometer"] || latest["MOT"] != nil) {
			c.Baseline = "required"
		}
	}
	if score.expectsSoil {
		keys = append(keys, "S")
	}
	if score.expectsRain {
		keys = append(keys, "R")
	}
	ready, usable := 0, 0
	for _, key := range keys {
		f := score.Features[key]
		quality := f.Quality
		if quality == "unsupported" {
			// A calibrated channel with no capability declaration or
			// observations has not been explicitly disabled.
			quality = "no_readings"
		}
		if f.Contribution != nil {
			live := true
			if a.warnings != nil {
				_, live = a.warnings.profile.clock(a.scoring, at, key, f, score.since)
			}
			if !live {
				quality = "ineligible_clock"
			} else {
				usable++
				if f.Available {
					ready++
				}
			}
		}
		c.Inputs[key] = quality
	}
	switch {
	case !c.Discovered:
		c.Readiness = "undiscovered"
	case report["maintenance"] != nil:
		c.Readiness = "maintenance"
	case len(keys) == 0:
		c.Readiness = "no_inputs"
	case usable == 0:
		c.Readiness = "unavailable"
	case ready == len(keys):
		c.Readiness = "ready"
	default:
		c.Readiness = "partial"
	}
	return c
}
