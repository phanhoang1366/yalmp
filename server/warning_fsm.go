package main

import (
	"maps"
	"slices"
	"strings"
)

const (
	unassessed = iota
	normal
	watch
	warning
	critical
)

var levels = []string{"UNASSESSED", "NORMAL", "WATCH", "WARNING", "CRITICAL"}

// Each channel accrues only paired source, receipt and evaluator elapsed
// time. Independent clocks allow asynchronous MOT and ENV observations.
type channelProof struct {
	evidenceClock
	Evaluated int64 `json:"evaluated_at"`
	Elapsed   int64 `json:"eligible_ms"`
}

type candidate struct {
	Target   string                  `json:"target"`
	Rule     string                  `json:"rule"`
	Node     string                  `json:"node,omitempty"`
	Start    int64                   `json:"started_at"`
	Required int64                   `json:"required_ms"`
	Elapsed  int64                   `json:"eligible_ms"`
	Evidence map[string]channelProof `json:"evidence"`
}

type invalidation struct {
	Rule   string `json:"rule"`
	Node   string `json:"node,omitempty"`
	Reason string `json:"reason"`
}

// Keep the most recent interruption visible across polls, never across
// transitions or restarts. A transient clearance failure can last one tick.
type interruption struct {
	invalidation
	At     int64    `json:"at"`
	Blocks []string `json:"blocked,omitempty"`
}

func discontinuity(last channelProof, c evidenceClock) string {
	switch {
	case c.Revision != last.Revision:
		return "revision_changed"
	case c.Since != last.Since:
		return "eligibility_changed"
	case c.Session != last.Session || c.Gateway != last.Gateway || c.Mode != last.Mode:
		return "session_changed"
	case c.At < last.At || c.Seen < last.Seen:
		return "clock_reversed"
	case c.At-last.At > c.Gap || c.Seen-last.Seen > c.Gap:
		return "observation_gap"
	}
	return ""
}

// No mutations of the previous candidate. The caller can discard a complete
// decision on a failed transaction without publishing or undoing partial work.
func accumulate(old, c candidate) (candidate, string) {
	if old.Start == 0 {
		return c, ""
	}
	if len(old.Evidence) != len(c.Evidence) || old.Target != c.Target {
		return c, "source_changed"
	}
	keys := slices.Sorted(maps.Keys(c.Evidence))
	for _, key := range keys {
		prev, ok := old.Evidence[key]
		if !ok {
			return c, "source_changed"
		}
		if why := discontinuity(prev, c.Evidence[key].evidenceClock); why != "" {
			return c, why
		}
	}
	c.Start = old.Start
	c.Elapsed = c.Required
	for key, proof := range c.Evidence {
		prev := old.Evidence[key]
		if proof.At == prev.At {
			proof = prev
		} else {
			proof.Elapsed = prev.Elapsed + min(proof.At-prev.At, proof.Seen-prev.Seen, proof.Evaluated-prev.Evaluated)
		}
		c.Evidence[key] = proof
		c.Elapsed = min(c.Elapsed, proof.Elapsed)
	}
	return c, ""
}

// Confirmed fields survive process restarts. Timers are deliberately volatile.
type confirmedWarning struct {
	State             string         `json:"state"`
	Entered           int64          `json:"entered_at,omitempty"`
	Transition        int64          `json:"last_transition_id,omitempty"`
	Trigger           string         `json:"last_rule,omitempty"`
	LastEvidence      int64          `json:"last_evidence_at,omitempty"`
	LastSupport       int64          `json:"last_support_at,omitempty"`
	Quality           string         `json:"quality"`
	AssessmentQuality string         `json:"assessment_quality"`
	Policy            string         `json:"policy_digest"`
	EntryPolicy       string         `json:"entry_policy_digest,omitempty"`
	Origins           map[string]int `json:"required_sources,omitempty"`
}

type warningDecision struct {
	confirmedWarning
	At               int64          `json:"at"`
	Supported        bool           `json:"supported"`
	SupportRule      string         `json:"support_rule,omitempty"`
	Recovery         *recoveryInfo  `json:"recovery,omitempty"`
	ChangedPolicy    bool           `json:"configuration_changed"`
	Candidates       []candidate    `json:"candidates"`
	Resets           []invalidation `json:"resets"`
	LastInterruption *interruption  `json:"last_interruption,omitempty"`
	Overrides        []string       `json:"active_overrides"`
	Reasons          []string       `json:"reasons"`
	Blocked          []string       `json:"blocked"`
	Confirmed        *candidate     `json:"confirmed,omitempty"`
}

func (p warningProfile) release(b warningFrame, old confirmedWarning, v warningLevel) ([]string, []string) {
	blocked := slices.Clone(b.Blocks)
	keys := slices.Clone(b.clearKeys)
	for _, id := range slices.Sorted(maps.Keys(old.Origins)) {
		c, ok := b.Clocks[id]
		if !ok {
			blocked = append(blocked, "original_source_missing:"+id)
			continue
		}
		if c.Revision != old.Origins[id] {
			reason := "calibration_changed:"
			if strings.HasSuffix(id, "/T") || strings.HasSuffix(id, "/D") {
				reason = "baseline_changed:"
			}
			blocked = append(blocked, reason+id)
		}
		keys = append(keys, id)
	}
	if b.ClearCeiling >= v.Release {
		blocked = append(blocked, "release_score_not_met")
	}
	for _, m := range b.Motion {
		if reaches(m.Tilt, v.ReleaseTilt) {
			blocked = append(blocked, "displacement_persists:"+m.Node)
		}
		if m.Rate == nil || reaches(*m.Rate, p.ReleaseRate) {
			blocked = append(blocked, "rate_not_clear:"+m.Node)
		}
	}
	return keys, blocked
}

// decide is independent of SQLite, scheduling and HTTP. The evaluation
// timestamp belongs to the same snapshot as all source clocks.
func (p warningProfile) decide(old warningDecision, b warningFrame, digest, reset string) warningDecision {
	t := b.Result.At
	if old.State == "" {
		old.State = levels[unassessed]
	}
	current := slices.Index(levels, old.State)
	next := warningDecision{confirmedWarning: old.confirmedWarning, At: t, Candidates: []candidate{}, Resets: []invalidation{}, Overrides: []string{}, Reasons: []string{}, Blocked: []string{}}
	next.Quality = b.quality
	next.AssessmentQuality = b.Result.Quality
	next.LastEvidence = max(old.LastEvidence, b.Latest)
	next.Policy = digest
	next.ChangedPolicy = old.EntryPolicy != "" && old.EntryPolicy != digest
	if next.ChangedPolicy {
		next.Reasons = append(next.Reasons, "configuration_changed")
	}
	switch {
	case old.Policy != "" && old.Policy != digest:
		reset = "policy_changed"
	case old.At > 0 && t < old.At:
		reset = "clock_reversed"
	case old.At > 0 && t-old.At > p.Stall:
		reset = "evaluator_stall"
	}
	if reset != "" {
		next.Reasons = append(next.Reasons, reset)
	}
	if b.quality == "unavailable" || b.quality == "paused" || b.quality == "insufficient" {
		next.Reasons = append(next.Reasons, "assessment_"+b.quality)
	}
	pending := map[string]candidate{}
	for _, c := range old.Candidates {
		pending[c.Rule+"/"+c.Node] = c
	}
	var winner candidate
	best := -1
	higher := false
	propose := func(target int, rule, node string, seconds int64, keys []string) {
		c := candidate{Target: levels[target], Rule: rule, Node: node, Start: t, Required: seconds * 1000, Evidence: map[string]channelProof{}}
		for _, k := range keys {
			x, ok := b.Clocks[k]
			if !ok {
				return
			}
			c.Evidence[k] = channelProof{evidenceClock: x, Evaluated: t}
		}
		if len(c.Evidence) == 0 {
			return
		}
		id := rule + "/" + node
		prev, ok := pending[id]
		delete(pending, id)
		if ok {
			why := reset
			if why == "" {
				c, why = accumulate(prev, c)
			}
			if why != "" {
				next.Resets = append(next.Resets, invalidation{rule, node, why})
			}
		}
		if target > current && target >= watch {
			higher = true
		}
		if c.Elapsed >= c.Required && target > best {
			best, winner = target, c
		}
		next.Candidates = append(next.Candidates, c)
	}

	// Overrides are tested on every reliable node. Score gates use only
	// the paired T/D winner. Ties prefer the physical rule, then node ID.
	tiers := []warningLevel{{}, {}, p.Watch, p.Warning, p.Critical}
	activeLevel := unassessed
	var strongest string
	// LastEvidence can advance on unrelated channels during a retained
	// warning. Track only clocks used by a matching activation predicate.
	var support int64
	recordSupport := func(keys []string) {
		for _, k := range keys {
			support = max(support, b.Clocks[k].At)
		}
	}
	for target := critical; target >= watch; target-- {
		v := tiers[target]
		suffix := strings.ToLower(levels[target])
		for _, m := range b.Motion {
			override := func(rule string, seconds int64, keys ...string) {
				next.Overrides = append(next.Overrides, rule+":"+m.Node)
				if target > activeLevel {
					strongest = rule + ":" + m.Node
				}
				activeLevel = max(activeLevel, target)
				if target >= current {
					recordSupport(keys)
				}
				if target > current {
					propose(target, rule, m.Node, seconds, keys)
				}
			}
			if reaches(m.Tilt, v.Tilt) {
				override("inclination_"+suffix, v.TiltHold, m.Node+"/T")
			}
			if target == critical && reaches(m.Tilt, p.Warning.Tilt) && p.progressing(m, p.CriticalRate) {
				override("progressive_critical", p.ProgressiveHold, m.Node+"/T", m.Node+"/D")
			}
		}
		keys, why := p.scoreCondition(b, target, v.Score)
		if why == "" {
			if target > activeLevel {
				strongest = "score_" + suffix
			}
			activeLevel = max(activeLevel, target)
			if target >= current {
				recordSupport(keys)
			}
			if target > current {
				propose(target, "score_"+suffix, "", v.Hold, keys)
			}
		} else if target > current {
			next.Blocked = append(next.Blocked, suffix+":"+why)
		}
	}

	v := tiers[max(watch, current)]
	keys, blocks := p.release(b, old.confirmedWarning, v)
	if higher {
		blocks = append(blocks, "higher_candidate_active")
	}
	if len(blocks) == 0 {
		switch current {
		case unassessed:
			propose(normal, "initial_normal", "", p.Initialize, keys)
		case watch, warning, critical:
			propose(current-1, "recovery_confirmed", "", v.Recovery, keys)
		}
	} else {
		next.Blocked = append(next.Blocked, blocks...)
	}
	for _, id := range slices.Sorted(maps.Keys(pending)) {
		c := pending[id]
		why := reset
		if why == "" {
			why = "condition_cleared"
		}
		if b.Latest == 0 {
			why = "evidence_lost"
		}
		next.Resets = append(next.Resets, invalidation{c.Rule, c.Node, why})
	}
	if best < 0 {
		next.LastInterruption = old.LastInterruption
		if len(next.Resets) > 0 {
			x := &interruption{invalidation: next.Resets[0], At: t}
			if (x.Rule == "initial_normal" || x.Rule == "recovery_confirmed") && (x.Reason == "condition_cleared" || x.Reason == "evidence_lost") {
				x.Blocks = blocks
			}
			next.LastInterruption = x
		}
		if current == unassessed {
			next.Reasons = append(next.Reasons, "awaiting_confirmation")
		}
		next.Supported = current == normal && len(blocks) == 0 || current >= watch && activeLevel >= current
		if next.Supported {
			if current == normal {
				recordSupport(keys)
			}
			next.LastSupport = max(next.LastSupport, support)
		}
		if current > unassessed && !next.Supported {
			next.Reasons = append(next.Reasons, "state_retained")
		}
		if current >= watch {
			next.explainRecovery(p, b, current, v, blocks, strongest)
		}
		return next
	}

	next.Confirmed = &winner
	// A new state starts with the actual winning proof, even on recovery.
	next.LastSupport = 0
	for _, proof := range winner.Evidence {
		next.LastSupport = max(next.LastSupport, proof.At)
	}
	next.State, next.Entered, next.Trigger, next.EntryPolicy = winner.Target, t, winner.Rule, digest
	next.ChangedPolicy = false
	next.Supported = activeLevel >= best || best == normal
	next.Reasons = append(next.Reasons, winner.Rule)
	if best == normal {
		next.Origins = nil
	} else if best > current {
		next.Origins = maps.Clone(old.Origins)
		if next.Origins == nil {
			next.Origins = map[string]int{}
		}
		for key, proof := range winner.Evidence {
			if _, pinned := next.Origins[key]; !pinned {
				next.Origins[key] = proof.Revision
			}
		}
	}
	// A lower escalation must not erase elapsed time for stronger targets.
	// Only the newly entered level may start a recovery timer next tick.
	next.Candidates = slices.DeleteFunc(next.Candidates, func(c candidate) bool { return slices.Index(levels, c.Target) <= best })
	if best >= watch {
		// The transition proof and Blocked describe the outgoing state.
		// Use the newly confirmed level and origins for current clearance.
		_, checks := p.release(b, next.confirmedWarning, tiers[best])
		if len(next.Candidates) > 0 {
			checks = append(checks, "higher_candidate_active")
		}
		next.explainRecovery(p, b, best, tiers[best], checks, strongest)
	}
	return next
}
