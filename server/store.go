package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"time"
)

//go:embed migrations/*.sql
var migrations embed.FS

const day = 86400000

type store struct {
	writer, reader *sql.DB
	days           int
	path           string
}

func openStore(path string, days int) (*store, error) {
	dsn := path + "?_pragma=busy_timeout(4000)&_pragma=foreign_keys(1)&_pragma=cache_size(-4096)&_pragma=temp_store(FILE)"
	w, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, e
	}
	w.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			w.Close()
		}
	}()
	var mode string
	if e = w.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); e != nil || mode != "wal" {
		return nil, fmt.Errorf("WAL unavailable: %v", e)
	}
	var version int
	if e = w.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return nil, e
	}
	const schema = 8
	if version > schema {
		return nil, errors.New("newer database version")
	}
	for ; version < schema; version++ {
		script, e := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", version+1))
		if e != nil {
			return nil, e
		}
		tx, e := w.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.Exec(string(script)); e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
	}
	r, e := sql.Open("sqlite", dsn+"&_pragma=query_only(1)")
	if e != nil {
		return nil, e
	}
	r.SetMaxOpenConns(3)
	ok = true
	return &store{w, r, days, path}, nil
}
func (db *store) close() { db.reader.Close(); db.writer.Close() }
func (db *store) prune(now int64) error {
	if _, err := db.writer.Exec(`DELETE FROM notifications WHERE id IN
		(SELECT id FROM notifications WHERE created<? AND status NOT IN ('pending','retrying','sending') LIMIT 1000)`, now-int64(db.days)*day); err != nil {
		return err
	}
	if _, err := db.writer.Exec(`DELETE FROM warning_samples WHERE (site,bucket) IN
		(SELECT site,bucket FROM warning_samples WHERE bucket<? LIMIT 2000)`, (now-int64(db.days)*day)/sampleInterval); err != nil {
		return err
	}
	if _, err := db.writer.Exec(`DELETE FROM warning_events WHERE id IN
		(SELECT id FROM warning_events WHERE kind='quality' AND at<? LIMIT 2000)`, now-int64(db.days)*day); err != nil {
		return err
	}
	if _, err := db.writer.Exec("UPDATE maintenance SET ended_at=expires_at WHERE ended_at IS NULL AND expires_at<=?", now); err != nil {
		return err
	}
	if _, err := db.writer.Exec("DELETE FROM last_valid WHERE at<?", now-int64(db.days)*day); err != nil {
		return err
	}
	for table, cut := range map[string]int64{"readings": now - int64(db.days)*day, "identities": now - int64(db.days+7)*day, "conflicts": now - 7*day} {
		col := "seen"
		if table == "readings" {
			col = "at"
		}
		_, e := db.writer.Exec("DELETE FROM "+table+" WHERE rowid IN (SELECT rowid FROM "+table+" WHERE "+col+"<? LIMIT 2000)", cut)
		if e != nil {
			return e
		}
	}
	return nil
}

type counts struct {
	stored, duplicates, conflicts, expired int64
	timing                                 []timingInput
}

func (db *store) batch(batch []sample) (c counts, e error) {
	// Keep exclusive use through COMMIT. On failure database/sql considers
	// the Tx done, but SQLite can still have an open transaction. Never
	// hand that connection to the warning evaluator or the next retry.
	ctx := context.Background()
	conn, e := db.writer.Conn(ctx)
	if e != nil {
		return c, e
	}
	defer conn.Close()
	discard := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }
	tx, e := conn.BeginTx(ctx, nil)
	if e != nil {
		discard()
		return c, e
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			discard()
		}
	}()
	for _, s := range batch {
		if e = db.save(tx, s, &c); e != nil {
			return c, e
		}
	}
	if e = tx.Commit(); e != nil {
		discard()
	}
	return c, e
}
func (db *store) save(tx *sql.Tx, s sample, c *counts) error {
	conflict := func() error {
		c.conflicts++
		_, e := tx.Exec("INSERT INTO conflicts VALUES(?,?,?)", s.node, s.seen, s.hash[:])
		return e
	}
	// A conflicting retry cannot supply a new binding for a previously
	// anonymous node. Check the digest before updating the inventory.
	var key [sha256.Size]byte
	if s.key != "" {
		key = sha256.Sum256([]byte(s.node + "/" + s.key))
		res, e := tx.Exec("INSERT INTO identities VALUES(?,?,?) ON CONFLICT DO NOTHING", key[:], s.hash[:], s.seen)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var hash []byte
			if e = tx.QueryRow("SELECT digest FROM identities WHERE key=?", key[:]).Scan(&hash); e != nil {
				return e
			}
			if !bytes.Equal(hash, s.hash[:]) {
				return conflict()
			}
			c.duplicates++
			c.observe(s, timingPoint{duplicate: true})
			return nil
		}
	}
	res, e := tx.Exec(`INSERT INTO nodes(node,source,site) VALUES(?,?,?)
 ON CONFLICT(node) DO UPDATE SET source=excluded.source,source_inferred=0,site=coalesce(nullif(site,''),excluded.site)
 WHERE (source_inferred=1 OR source='' OR source=excluded.source) AND (site='' OR excluded.site='' OR site=excluded.site)`, s.node, s.source, s.site)
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Release the new reservation so a rejected source cannot claim a sequence.
		if s.key != "" {
			if _, e = tx.Exec("DELETE FROM identities WHERE key=?", key[:]); e != nil {
				return e
			}
		}
		return conflict()
	}
	if s.kind == "meta" || s.kind == "status" {
		c.stored++
		_, e = tx.Exec("UPDATE nodes SET "+s.kind+"=?, "+s.kind+"_seen=? WHERE node=?", s.data, s.seen, s.node)
		return e
	}
	if s.at < s.seen-int64(db.days)*day {
		c.expired++
		return nil
	}
	var extended int64
	repeated := false
	olderTick := false
	if s.tick != nil && !s.suspect {
		extended = *s.tick
		var tick, prev, at int64
		e = tx.QueryRow(`SELECT tick,extended,at FROM readings WHERE node=? AND kind=? AND session=? AND repeated=0 AND suspect=0 ORDER BY extended DESC LIMIT 1`, s.node, s.kind, s.session).Scan(&tick, &prev, &at)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == nil {
			if s.gateway != "" {
				extended = prev + int64(int32(*s.tick-tick))
			}
			olderTick = extended < prev
			// The snapshot tick can advance while its cached fix gets older.
			if s.kind != "POS" && (s.gateway == "" && abs((s.at-at)-(extended-prev)) > 30000 ||
				extended < prev && s.at > at) {
				s.suspect = true
				s.at = s.seen
			}
			if extended <= prev && (s.kind == "MOT" || s.kind == "ENV") {
				// Invalid transmissions are quality changes, even on an old capture tick.
				const capture = `SELECT EXISTS(SELECT 1 FROM readings WHERE node=? AND kind=? AND session=? AND extended=? AND repeated=0 AND suspect=0 AND `
				if s.kind == "MOT" {
					e = tx.QueryRow(capture+`valid=1 AND json_extract(?,'$.valid') IS 1)`, s.node, s.kind, s.session, extended, s.data).Scan(&repeated)
				} else if s.gateway != "" {
					// SSP republishes entire snapshots. A cleared mask reports failure.
					e = tx.QueryRow(capture+`data->>'valid_mask' != 0 AND json_extract(?,'$.valid_mask') != 0)`, s.node, s.kind, s.session, extended, s.data).Scan(&repeated)
				} else {
					// A separate channel at the same tick is new information. Preserve
					// explicit failures even when the previous capture was valid.
					e = tx.QueryRow(capture+`NOT EXISTS(SELECT 1 FROM json_each(?) AS incoming
					  WHERE incoming.key IN ('temperature_c','humidity_percent','rain_raw','soil_raw','pressure_hpa','light_lux')
					  AND (CASE WHEN incoming.type='null' THEN json_type(readings.data,'$.'||incoming.key) IS NOT 'null'
					    ELSE json_extract(readings.data,'$.'||incoming.key) IS NULL END)))`, s.node, s.kind, s.session, extended, s.data).Scan(&repeated)
				}
				if e != nil {
					return e
				}
			}
		}
	}
	if s.kind == "POS" && !s.suspect {
		// A new transmission (even after restart) may carry the same fix.
		e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM readings WHERE node=? AND kind='POS' AND at=? AND suspect=0 AND repeated=0)`, s.node, s.at).Scan(&repeated)
		if e != nil {
			return e
		}
	}
	res, e = tx.Exec(`INSERT INTO readings(node,kind,session,gateway,mode,record,seq,stamp,basis,tick,extended,at,seen,suspect,data,repeated) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, s.node, s.kind, s.session, s.gateway, s.mode, s.record, s.seq, s.stamp, s.basis, s.tick, extended, s.at, s.seen, s.suspect, s.data, repeated)
	if e != nil {
		return e
	}
	c.stored++
	c.observe(s, timingPoint{repeated: repeated, olderTick: olderTick, suspect: s.suspect})
	if !s.suspect && !repeated {
		_, e = tx.Exec(`INSERT INTO last_valid(node,field,at)
			SELECT ?,key,? - CASE WHEN ?='ENV' THEN coalesce(CAST(json_extract(?, '$.'||key||'_age_s')*1000 AS INTEGER),0) ELSE 0 END
			FROM json_each(?) WHERE type IN ('real','integer')
			AND CASE ? WHEN 'MOT' THEN key IN ('peak_g','rms_g','roll_deg','pitch_deg')
			  WHEN 'ENV' THEN key IN ('rain_raw','soil_raw','temperature_c','humidity_percent','pressure_hpa','light_lux')
			  WHEN 'HEALTH' THEN key='battery_pct'
			  WHEN 'POS' THEN key IN ('latitude_deg','longitude_deg','altitude_m','horizontal_accuracy_m','hdop','satellites','fix_quality') END
			ON CONFLICT(node,field) DO UPDATE SET at=excluded.at WHERE at<excluded.at`, s.node, s.at, s.kind, s.data, s.data, s.kind)
		if e != nil {
			return e
		}
	}
	if !s.suspect && !repeated && s.kind == "MOT" {
		id, _ := res.LastInsertId()
		if e = updateEvents(tx, s, id, extended); e != nil {
			return e
		}
	}
	_, e = tx.Exec("UPDATE nodes SET last_seen=? WHERE node=?", s.seen, s.node)
	return e
}
func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// Only the inserted capture and its immediate valid successor can change deltas.
func updateEvents(tx *sql.Tx, s sample, id, tick int64) error {
	const query = `SELECT id,extended,data->>'impact_events',data->>'vibration_events',data->>'impact',data->>'vibration_active'
 FROM readings WHERE node=? AND kind='MOT' AND session=? AND repeated=0 AND suspect=0 AND valid=1 AND extended `
	type capture struct {
		id, tick          int64
		impact, vibration sql.NullInt64
		hit, active       bool
	}
	var prev capture
	err := tx.QueryRow(query+"<? ORDER BY extended DESC LIMIT 1", s.node, s.session, tick).Scan(&prev.id, &prev.tick, &prev.impact, &prev.vibration, &prev.hit, &prev.active)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	rows, e := tx.Query(query+">=? ORDER BY extended LIMIT 2", s.node, s.session, tick)
	if e != nil {
		return e
	}
	defer rows.Close()
	var list []capture
	for rows.Next() {
		var a capture
		if e = rows.Scan(&a.id, &a.tick, &a.impact, &a.vibration, &a.hit, &a.active); e != nil {
			return e
		}
		list = append(list, a)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if len(list) == 0 || list[0].id != id {
		return nil
	}
	delta := func(a, b sql.NullInt64, candidate bool) uint32 {
		if !a.Valid && candidate {
			return 1
		}
		if a.Valid && b.Valid {
			n := uint32(a.Int64 - b.Int64)
			if n < 1<<31 {
				return n
			}
		}
		return 0
	}
	for _, a := range list {
		_, e = tx.Exec("UPDATE readings SET impacts=?, vibrations=? WHERE id=?", delta(a.impact, prev.impact, a.hit), delta(a.vibration, prev.vibration, prev.id != 0 && !prev.active && a.active), a.id)
		if e != nil {
			return e
		}
		prev = a
	}
	return nil
}
func now() int64 { return time.Now().UnixMilli() }
