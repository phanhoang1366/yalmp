package main

import (
	"cmp"
	"slices"
	"sync"
)

const (
	timingWindow = 300000
	streamLimit  = 128
	pointLimit   = 512
	p95Minimum   = 20
)

// Only the envelope delay gate. Live evidence also needs eligibility,
// observation age, coverage and, for ENV, the individual channel age.
func deliveryGate(delay, limit int64) string {
	switch {
	case delay > limit:
		return "delayed"
	case delay < -clockSkewMS:
		return "future_skew"
	default:
		return "within_limits"
	}
}

type streamKey struct{ node, kind string }
type timingPoint struct {
	seen, delay, commit                                       int64
	gateway, invalid, duplicate, repeated, olderTick, suspect bool
}
type timingInput struct {
	key   streamKey
	point timingPoint
}

// Carry the transaction's actual disposition back to the writer. No
// statistics are published from a failed attempt or an uncommitted row.
func (c *counts) observe(s sample, point timingPoint) {
	if s.kind != "MOT" && s.kind != "ENV" {
		return
	}
	point.gateway, point.seen, point.invalid = s.gateway != "", s.seen, s.invalidStamp
	at := s.at
	if s.suspect {
		// The history timestamp may have been replaced with receipt time.
		at, _ = timestamp(s.stamp)
	}
	point.delay = s.seen - at
	c.timing = append(c.timing, timingInput{streamKey{s.node, s.kind}, point})
}

type deliveryRing struct {
	points        [pointLimit]timingPoint
	next, count   int
	last, dropped int64
}

type deliveryTiming struct {
	mu      sync.Mutex
	streams map[streamKey]*deliveryRing
	evicted int64
	refresh sync.Mutex
	cache   *deliveryReport
}

func (d *deliveryTiming) record(input timingInput) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.streams == nil {
		d.streams = make(map[streamKey]*deliveryRing)
	}
	r := d.streams[input.key]
	if r == nil {
		if len(d.streams) == streamLimit {
			var oldest streamKey
			for k, stream := range d.streams {
				if oldest.node == "" || stream.last < d.streams[oldest].last {
					oldest = k
				}
			}
			d.evicted = max(d.evicted, d.streams[oldest].last)
			delete(d.streams, oldest)
		}
		r = new(deliveryRing)
		d.streams[input.key] = r
	}
	r.dropped = max(r.dropped, r.points[r.next].seen)
	r.points[r.next] = input.point
	r.next = (r.next + 1) % pointLimit
	r.count = min(pointLimit, r.count+1)
	r.last = max(r.last, input.point.seen)
}

type deliveryReport struct {
	From      int64          `json:"from"`
	At        int64          `json:"at"`
	Window    int64          `json:"window_ms"`
	Skew      int64          `json:"future_limit_ms"`
	Minimum   int            `json:"p95_min_samples"`
	Truncated bool           `json:"truncated"`
	Streams   []streamTiming `json:"streams"`
}

type streamTiming struct {
	Node         string   `json:"node"`
	Stream       string   `json:"stream"`
	Basis        string   `json:"basis"`
	Limit        int64    `json:"limit_ms"`
	Truncated    bool     `json:"truncated"`
	Count        int      `json:"count"`
	Late         int      `json:"late"`
	Future       int      `json:"future"`
	Invalid      int      `json:"invalid_timestamp"`
	Duplicates   int      `json:"duplicates"`
	Repeated     int      `json:"repeated"`
	Older        int      `json:"out_of_order"`
	Suspect      int      `json:"suspect_clock"`
	Eligible     *float64 `json:"timing_eligible_pct"`
	LastEligible int64    `json:"last_eligible_receipt_at,omitempty"`
	Last         int64    `json:"last_received_at,omitempty"`
	Status       string   `json:"latest_timing,omitempty"`
	Latest       *int64   `json:"latest_ms"`
	Median       *float64 `json:"median_ms"`
	P95          *int64   `json:"p95_ms"`
	Min          *int64   `json:"min_ms"`
	Max          *int64   `json:"max_ms"`
	Commit       *int64   `json:"latest_receipt_to_commit_ms"`
}

func (r *deliveryRing) summarize(k streamKey, from, t, limit int64) streamTiming {
	s := streamTiming{Node: k.node, Stream: k.kind, Limit: limit, Truncated: r.dropped >= from, Basis: "measured_at"}
	delays := make([]int64, 0, r.count)
	var last, commit int64
	for i := 0; i < r.count; i++ {
		p := r.points[(r.next+pointLimit-r.count+i)%pointLimit]
		if p.seen < from || p.seen > t {
			continue
		}
		if p.gateway {
			s.Basis = "received_at"
		}
		switch {
		case p.duplicate:
			s.Duplicates++
			continue
		case p.invalid:
			s.Invalid++
			continue
		case p.repeated:
			s.Repeated++
			continue
		}
		if p.olderTick {
			s.Older++
		}
		status := deliveryGate(p.delay, limit)
		switch status {
		case "delayed":
			s.Late++
		case "future_skew":
			s.Future++
		default:
			s.LastEligible = max(s.LastEligible, p.seen)
		}
		if p.suspect && status != "future_skew" {
			s.Suspect++
		}
		if p.seen >= s.Last {
			s.Last, s.Status, last, commit = p.seen, status, p.delay, p.commit
		}
		delays = append(delays, p.delay)
	}
	n := len(delays)
	if n == 0 {
		return s
	}
	slices.Sort(delays)
	median := float64(delays[(n-1)/2]+delays[n/2]) / 2
	fraction := 100 * float64(n-s.Late-s.Future) / float64(n)
	lo, hi := delays[0], delays[n-1]
	s.Count, s.Eligible, s.Latest, s.Commit = n, &fraction, &last, &commit
	s.Min, s.Median, s.Max = &lo, &median, &hi
	if n >= p95Minimum {
		p95 := delays[(95*n-1)/100]
		s.P95 = &p95
	}
	return s
}

// All dashboards share an immutable snapshot. Copy one ring at a time
// so sorting and HTTP serialization never hold the writer's lock.
func (a *app) deliveryReport(t int64) *deliveryReport {
	d := &a.timing
	d.refresh.Lock()
	defer d.refresh.Unlock()
	if d.cache != nil && t >= d.cache.At && t-d.cache.At < 1000 {
		return d.cache
	}
	from := max(a.start.UnixMilli(), t-timingWindow+1)
	report := &deliveryReport{From: from, At: t, Window: timingWindow, Skew: clockSkewMS, Minimum: p95Minimum, Streams: []streamTiming{}}
	d.mu.Lock()
	report.Truncated = d.evicted >= from
	keys := make([]streamKey, 0, len(d.streams))
	for k, r := range d.streams {
		if r.last >= from {
			keys = append(keys, k)
		}
	}
	d.mu.Unlock()
	slices.SortFunc(keys, func(a, b streamKey) int { return cmp.Or(cmp.Compare(a.node, b.node), cmp.Compare(b.kind, a.kind)) })
	for _, k := range keys {
		d.mu.Lock()
		var ring deliveryRing
		if r := d.streams[k]; r != nil {
			ring = *r
		}
		d.mu.Unlock()
		limit := a.scoring.Delay
		if k.kind == "ENV" {
			limit = a.intervals[k.node].soilFilter(true, 0).step
		}
		s := ring.summarize(k, from, t, limit)
		if s.Count+s.Invalid+s.Duplicates+s.Repeated > 0 {
			report.Streams = append(report.Streams, s)
		}
	}
	d.cache = report
	return report
}
