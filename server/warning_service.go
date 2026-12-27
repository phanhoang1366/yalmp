package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

type warningView struct {
	alerts  noticeState
	Site    string       `json:"site"`
	Name    string       `json:"name"`
	Summary *siteSummary `json:"summary,omitempty"`
	Mode    string       `json:"mode"`
	Profile string       `json:"profile"`
	Version int          `json:"version"`
	Since   int64        `json:"time_in_state_ms"`
	warningDecision
	warningFrame
}

type warningSnapshot struct {
	sites   map[string]*warningView
	report  *siteReport
	at      int64
	failure string
}

// Serialize the evaluator and explicit administrative resets from snapshot
// selection through publication. Readers only see committed snapshots.
type warningService struct {
	writeMu      sync.Mutex
	profile      warningProfile
	policies     map[string]warningPolicy
	checkpoint   map[string]int64
	published    atomic.Pointer[warningSnapshot]
	previous     time.Time
	lastCommit   atomic.Int64
	lastSample   atomic.Int64
	sampleErrors atomic.Int64
}

func (a *app) initWarnings(ctx context.Context, p warningProfile) error {
	w := &warningService{profile: p, policies: map[string]warningPolicy{}, checkpoint: map[string]int64{}}
	snap := &warningSnapshot{sites: map[string]*warningView{}}
	for _, v := range a.inventory.Sites {
		policy, e := a.policyFor(p, v)
		if e != nil {
			return e
		}
		saved, e := a.db.loadConfirmed(ctx, v.ID)
		if e != nil {
			return e
		}
		w.policies[v.ID] = policy
		snap.sites[v.ID] = &warningView{Site: v.ID, Name: v.Name, Mode: p.Mode, Profile: p.ID, Version: p.Version, warningDecision: warningDecision{confirmedWarning: saved}}
	}
	if err := a.restoreNotifications(ctx, p.Mode, snap.sites); err != nil {
		return err
	}
	w.published.Store(snap)
	a.warnings = w
	return nil
}

func (w *warningService) resetReason(t time.Time) string {
	if w.previous.IsZero() {
		return "evaluator_started"
	}
	wall := t.UnixMilli() - w.previous.UnixMilli()
	elapsed := t.Sub(w.previous).Milliseconds()
	if wall < 0 || elapsed < 0 || abs(wall-elapsed) > w.profile.Tolerance {
		return "clock_discontinuity"
	}
	if elapsed > w.profile.Stall {
		return "evaluator_stall"
	}
	return ""
}

func (w *warningService) evaluateWithClock(ctx context.Context, a *app, clock func() time.Time) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	// A reset may have committed while this tick waited for the lock.
	// Never pair that decision with a pre-reset evaluation time.
	t := clock()
	old := w.published.Load()
	reset := w.resetReason(t)
	w.previous = t
	if old.failure != "" {
		reset = old.failure
	}
	failed := func(code string, err error) error {
		w.published.Store(&warningSnapshot{sites: old.sites, at: old.at, failure: code})
		return err
	}
	r, err := a.siteSnapshot(ctx, t.UnixMilli())
	if err != nil {
		return failed("evaluation_failed", err)
	}
	snap := &warningSnapshot{sites: map[string]*warningView{}, at: r.At, report: r}
	var changes []warningChange
	for _, site := range r.Sites {
		id := site.ID
		policy := w.policies[id]
		prev := old.sites[id].warningDecision
		frame := w.profile.evidence(r.Profile, r.SAI[id])
		decision := w.profile.decide(prev, frame, policy.digest, reset)
		summary := r.Summaries[id]
		view := &warningView{Site: id, Name: site.Name, Summary: &summary, Mode: w.profile.Mode, Profile: w.profile.ID, Version: w.profile.Version, warningDecision: decision, warningFrame: frame}
		snap.sites[id] = view
		kind := ""
		switch {
		case decision.Confirmed != nil:
			kind = "transition"
		case prev.Policy != "" && prev.Policy != decision.Policy:
			kind = "configuration"
		case prev.Quality != decision.Quality || prev.AssessmentQuality != decision.AssessmentQuality:
			kind = "quality"
		}
		before := old.sites[id].alerts
		view.alerts = a.notify.health(before, view, reset)
		if kind != "" || decision.LastEvidence > prev.LastEvidence && r.At-w.checkpoint[id] >= 60000 || view.alerts.changed(before) {
			changes = append(changes, warningChange{old: prev.confirmedWarning, view: view, policy: policy, kind: kind, before: before})
		}
	}
	if err = a.saveWarnings(ctx, changes); err != nil {
		return failed("persistence_failed", err)
	}
	for _, c := range changes {
		w.checkpoint[c.view.Site] = r.At
	}
	if len(changes) > 0 {
		w.lastCommit.Store(r.At)
	}
	w.published.Store(snap)
	// Operational deliveries check the latest committed site summary.
	if len(changes) > 0 {
		a.notify.signal()
	}
	return nil
}

func (a *app) runWarnings(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	w := a.warnings
	if len(w.policies) == 0 {
		return
	}
	ticker := time.NewTicker(time.Duration(w.profile.Interval) * time.Millisecond)
	defer ticker.Stop()
	w.loop(ctx, a, time.Now, ticker.C)
}

func (w *warningService) loop(ctx context.Context, a *app, clock func() time.Time, ticks <-chan time.Time) {
	samples := make(chan *warningSnapshot, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for snap := range samples {
			write, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			err := a.db.sampleWarnings(write, snap)
			cancel()
			if err != nil {
				w.sampleErrors.Add(1)
				log.Printf("warning history sample: %v", err)
			} else {
				w.lastSample.Store(snap.at)
			}
		}
	}()
	defer func() { close(samples); <-done }()
	var bucket int64 = -1
	for {
		// Never use a tick buffered before an evaluator stall as the clock.
		tick, cancel := context.WithTimeout(ctx, time.Duration(w.profile.Stall)*time.Millisecond)
		err := w.evaluateWithClock(tick, a, clock)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("warning evaluation: %v", err)
		}
		// Only committed snapshots enter history. Sampling cannot stall the
		// scheduler, alter a candidate or publish a speculative transition.
		if snap := w.published.Load(); err == nil && snap.at/sampleInterval != bucket {
			bucket = snap.at / sampleInterval
			select {
			case samples <- snap:
			default:
				w.sampleErrors.Add(1)
			}
		}
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
		}
	}
}
