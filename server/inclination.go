package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
)

type motionPoint struct {
	id                        int64
	at, seen, impacts, starts int64
	session, gateway, mode    string
	valid, hit, active, fault bool
	peak, rms                 float64
	roll, pitch               *float64
}

func (p motionPoint) vector() vector { return up(*p.roll, *p.pitch) }
func (p motionPoint) quality(s settings) string {
	if p.mode == "portable" {
		return "portable"
	}
	if !p.valid || p.fault || p.roll == nil || p.pitch == nil || !(math.Abs(*p.roll) <= 180 && math.Abs(*p.pitch) <= 90) {
		return "invalid"
	}
	if p.hit || p.active || p.peak > s.Peak || p.rms > s.RMS {
		return "dynamic"
	}
	return "available"
}
func eachMotion(ctx context.Context, tx *sql.Tx, node string, from, to int64, visit func(motionPoint)) error {
	rows, e := tx.QueryContext(ctx, `SELECT id,at,seen,session,coalesce(gateway,''),coalesce(mode,''),valid IS 1,roll_deg,pitch_deg,coalesce(peak_g,0),coalesce(rms_g,0),
 data->>'impact' IS 1,data->>'vibration_active' IS 1,data->>'overrun' IS 1 OR data->>'i2c_fault' IS 1 OR peak_g IS NULL OR rms_g IS NULL,impacts,vibrations
 FROM readings WHERE node=? AND kind='MOT' AND suspect=0 AND repeated=0 AND at>=? AND at<? ORDER BY at,extended,id`, node, from, to)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var p motionPoint
		if e = rows.Scan(&p.id, &p.at, &p.seen, &p.session, &p.gateway, &p.mode, &p.valid, &p.roll, &p.pitch, &p.peak, &p.rms, &p.hit, &p.active, &p.fault, &p.impacts, &p.starts); e != nil {
			return e
		}
		visit(p)
	}
	return rows.Err()
}
func (a *app) inclinationHistory(ctx context.Context, node string, from, to, width int64) ([]bucket, error) {
	tx, e := a.db.reader.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	refs, e := query(ctx, tx, "SELECT revision,start,coalesce(stop,?) AS until,reference FROM baselines WHERE node=? AND start<? AND (stop IS NULL OR stop>?) ORDER BY start,revision", to, node, to, from)
	if e != nil {
		return nil, e
	}
	out := []bucket{}
	for _, r := range refs {
		var b reference
		if e = json.Unmarshal([]byte(str(r["reference"])), &b); e != nil {
			return nil, e
		}
		v := up(b.Roll, b.Pitch)
		rev := int(r["revision"].(int64))
		var previous motionPoint
		e = eachMotion(ctx, tx, node, max(from, b.Start), min(to, r["until"].(int64)), func(p motionPoint) {
			start := p.at / width * width
			if len(out) == 0 || out[len(out)-1].At != start || out[len(out)-1].Version != rev {
				out = append(out, bucket{At: start, Version: rev})
			}
			point := &out[len(out)-1]
			point.End = p.at
			// A coarse bucket can otherwise hide an entire outage between extrema.
			if previous.at != 0 && (p.at-previous.at > 2000 || p.session != previous.session || p.gateway != previous.gateway) {
				point.Missing++
			}
			previous = p
			if p.quality(b.Limits) != "available" {
				point.Missing++
				return
			}
			x := v.angle(p.vector())
			if point.Low == nil || x < *point.Low {
				point.Low = &x
				point.LowAt = &p.at
			}
			if point.High == nil || x > *point.High {
				point.High = &x
				point.HighAt = &p.at
			}
		})
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}
