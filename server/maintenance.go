package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type maintenance struct {
	ID      int64  `json:"id"`
	Started int64  `json:"started_at"`
	Expires *int64 `json:"expires_at"`
	Reason  string `json:"reason"`
}
type maintenanceInput struct {
	Duration string `json:"duration"`
	Reason   string `json:"reason"`
}

var invalidMaintenance = errors.New("use 1h, 6h, 12h, 24h or indefinite and a single-line reason of at most 160 characters")
var unknownNode = errors.New("unknown node")
var changedMaintenance = errors.New("maintenance changed, refresh the node")

func validReason(reason string) bool {
	return utf8.ValidString(reason) && utf8.RuneCountInString(reason) <= 160 && strings.IndexFunc(reason, unicode.IsControl) < 0
}

func (input maintenanceInput) validate(t int64) (*int64, error) {
	if !validReason(input.Reason) {
		return nil, invalidMaintenance
	}
	if input.Duration == "indefinite" {
		return nil, nil
	}
	hours := map[string]int64{"1h": 1, "6h": 6, "12h": 12, "24h": 24}[input.Duration]
	if hours == 0 {
		return nil, invalidMaintenance
	}
	end := t + hours*3600000
	return &end, nil
}

// Return either an active interval or the lower time bound for live features.
// Expiry is effective on the clock even when the service was stopped.
func maintenanceAt(ctx context.Context, tx *sql.Tx, node string, t int64) (*maintenance, int64, error) {
	return maintenanceThrough(ctx, tx, node, t, allCommitted)
}

// Administrative commands use the last recorded transition. A site snapshot
// may only see transitions through its evaluation time.
func maintenanceThrough(ctx context.Context, tx *sql.Tx, node string, t, cutoff int64) (*maintenance, int64, error) {
	var m maintenance
	var end *int64
	e := tx.QueryRowContext(ctx, `SELECT id,started_at,expires_at,ended_at,reason FROM maintenance WHERE node=? AND started_at<=? ORDER BY id DESC LIMIT 1`, node, cutoff).Scan(&m.ID, &m.Started, &m.Expires, &end, &m.Reason)
	if e == sql.ErrNoRows {
		return nil, 0, nil
	}
	if e != nil {
		return nil, 0, e
	}
	if end != nil && *end <= cutoff {
		return nil, *end, nil
	}
	if m.Expires != nil && *m.Expires <= t {
		return nil, *m.Expires, nil
	}
	return &m, 0, nil
}
func (a *app) maintain(ctx context.Context, action, node string, input maintenanceInput, expected string, t int64) (*maintenance, error) {
	if !nodeID.MatchString(node) {
		return nil, unknownNode
	}
	var expires *int64
	var e error
	if action == "start" {
		expires, e = input.validate(t)
		if e != nil {
			return nil, e
		}
	}
	db := a.db.writer
	if action == "show" {
		db = a.db.reader
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	// Serialize CLI and HTTP changes before checking the active row.
	if action != "show" {
		_, e = tx.ExecContext(ctx, `UPDATE maintenance SET ended_at=expires_at WHERE node=? AND ended_at IS NULL AND expires_at<=?`, node, t)
		if e != nil {
			return nil, e
		}
	}
	var exists bool
	if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM nodes WHERE node=?)", node).Scan(&exists); e != nil {
		return nil, e
	}
	if !exists {
		return nil, unknownNode
	}
	m, cut, e := maintenanceAt(ctx, tx, node, t)
	if e != nil {
		return nil, e
	}
	if action == "start" && m == nil {
		if cut > t {
			return nil, changedMaintenance
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO maintenance(node,started_at,expires_at,reason) VALUES(?,?,?,?)`, node, t, expires, strings.TrimSpace(input.Reason))
		if e != nil {
			return nil, e
		}
		m, _, e = maintenanceAt(ctx, tx, node, t)
		if e != nil {
			return nil, e
		}
	} else if action == "end" && m != nil {
		if t < m.Started || expected != "" && expected != m.tag() {
			return nil, changedMaintenance
		}
		if _, e = tx.ExecContext(ctx, "UPDATE maintenance SET ended_at=? WHERE id=?", t, m.ID); e != nil {
			return nil, e
		}
		m = nil
	}
	return m, tx.Commit()
}
func (a *app) maintenanceCommand(args []string, t int64) (any, error) {
	if len(args) < 3 || len(args) > 5 || args[1] != "start" && ((args[1] != "show" && args[1] != "end") || len(args) != 3) {
		return nil, errors.New("usage: slopewatch maintenance start NODE [6h|1h|12h|24h|indefinite] [REASON] or maintenance show|end NODE")
	}
	in := maintenanceInput{Duration: "6h"}
	if len(args) > 3 {
		in.Duration = args[3]
	}
	if len(args) > 4 {
		in.Reason = args[4]
	}
	return a.maintain(context.Background(), args[1], args[2], in, "", t)
}
