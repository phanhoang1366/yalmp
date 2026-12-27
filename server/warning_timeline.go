package main

import (
	"context"
	"net/http"
	"strconv"
)

const sampleInterval = 5000
const maxTimelineTransitions = 2048

func (db *store) sampleWarnings(ctx context.Context, snap *warningSnapshot) error {
	tx, err := db.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for site, v := range snap.sites {
		r := v.Result
		_, err = tx.ExecContext(ctx, `INSERT INTO warning_samples
           (site,bucket,at,sai,observed,coverage,quality,assessment_quality,policy)
           VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(site,bucket) DO NOTHING`,
			site, snap.at/sampleInterval, snap.at, r.SAI, r.Observed, r.Weight, v.Quality, r.Quality, v.Policy)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

type timelineEvent struct {
	ID       int64  `json:"id"`
	At       int64  `json:"at"`
	State    string `json:"state"`
	Previous string `json:"previous_state"`
	Rule     string `json:"rule"`
}

// The most recent earlier transition anchors the state strip. An unknown
// prefix stays blank, even if a later transition has a previous_state.
func (a *app) warningTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	site := q.Get("site")
	from, e := strconv.ParseInt(q.Get("from"), 10, 64)
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if e != nil || err != nil || !nodeID.MatchString(site) || from < 0 || to <= from || to-from > day {
		http.Error(w, "expected site and a positive interval up to 24 hours", 400)
		return
	}
	data, err := a.db.timeline(r.Context(), site, from, to)
	reply(w, data, err)
}

func (db *store) timeline(ctx context.Context, site string, from, to int64) (object, error) {
	tx, err := db.reader.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// At most 17,281 rows. Share digest strings across points and keep
	// numeric precision. No chart request scans the telemetry table.
	rows, err := tx.QueryContext(ctx, `SELECT at,sai,observed,coverage,quality,assessment_quality,policy
        FROM warning_samples WHERE site=? AND bucket BETWEEN ? AND ? AND at>=? AND at<=? ORDER BY bucket`,
		site, from/sampleInterval, to/sampleInterval, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([][7]any, 0, (to-from)/sampleInterval+1)
	policies := []string{}
	index := map[string]int{}
	for rows.Next() {
		var at int64
		var score *float64
		var observed, coverage float64
		var quality, assessment, digest string
		if err := rows.Scan(&at, &score, &observed, &coverage, &quality, &assessment, &digest); err != nil {
			return nil, err
		}
		i, ok := index[digest]
		if !ok {
			i = len(policies)
			index[digest] = i
			policies = append(policies, digest)
		}
		points = append(points, [7]any{at, score, observed, coverage, quality, assessment, i})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	const fields = `SELECT id,at,detail->>'state',detail->>'previous_state',
        CASE WHEN detail->'reset' IS NOT NULL THEN 'administrative_reset' ELSE detail->>'$.candidate.rule' END
        FROM warning_events WHERE site=? AND kind='transition' AND `
	rows, err = tx.QueryContext(ctx, `SELECT * FROM (`+fields+`at<? ORDER BY at DESC,id DESC LIMIT 1)
        UNION ALL `+fields+`at BETWEEN ? AND ? ORDER BY at,id LIMIT ?`, site, from, site, from, to, maxTimelineTransitions+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []timelineEvent{}
	var truncated bool
	for rows.Next() {
		if len(events) == maxTimelineTransitions {
			truncated = true
			break
		}
		var event timelineEvent
		if err := rows.Scan(&event.ID, &event.At, &event.State, &event.Previous, &event.Rule); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return object{"site": site, "from": from, "to": to, "interval_ms": sampleInterval, "samples": points, "policies": policies, "transitions": events, "truncated": truncated}, nil
}
