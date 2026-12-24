package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const osm = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"

type mapSettings struct {
	Tiles  string `json:"tiles"`
	Credit string `json:"credit"`
	fixed  map[string][]float64
}

func readMaps() (mapSettings, error) {
	m := mapSettings{Tiles: env("TILES", osm), Credit: env("TILE_CREDIT", "")}
	if m.Tiles == "off" {
		m.Tiles = ""
	} else {
		u, e := url.Parse(m.Tiles)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !strings.Contains(m.Tiles, "{z}") || !strings.Contains(m.Tiles, "{x}") || !strings.Contains(m.Tiles, "{y}") || m.Tiles != osm && m.Credit == "" {
			return m, errors.New("invalid SW_TILES or missing SW_TILE_CREDIT")
		}
	}
	raw := env("INSTALLATIONS", "{}")
	invalid := errors.New("invalid SW_INSTALLATIONS")
	var coords map[string][]*float64
	if json.Unmarshal([]byte(raw), &coords) != nil || coords == nil {
		return m, invalid
	}
	m.fixed = map[string][]float64{}
	for node, p := range coords {
		if !nodeID.MatchString(node) || len(p) != 2 || p[0] == nil || p[1] == nil || *p[0] < -90 || *p[0] > 90 || *p[1] < -180 || *p[1] > 180 {
			return m, invalid
		}
		m.fixed[node] = []float64{*p[0], *p[1]}
	}
	return m, nil
}

type fix struct {
	At      int64   `json:"at"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Break   bool    `json:"break"`
	Session string  `json:"session"`
}

// Preserve paired fixes and discontinuities before thinning. Never reconstruct
// locations from independently aggregated channel extrema.
func (a *app) track(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	node := q.Get("node")
	from, e1 := strconv.ParseInt(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseInt(q.Get("to"), 10, 64)
	if !nodeID.MatchString(node) || e1 != nil || e2 != nil || from < 0 || to <= from || to-from > 7*day {
		http.Error(w, "invalid node or range", 400)
		return
	}
	width := (to - from + 999) / 1000
	if q.Has("width") {
		v, e := strconv.ParseInt(q.Get("width"), 10, 64)
		if e != nil || v < width || v > 7*day {
			http.Error(w, "invalid width", 400)
			return
		}
		width = v
	}
	rows, e := a.db.reader.QueryContext(r.Context(), `SELECT at,session,latitude_deg,longitude_deg,
		kind='POS' AND mode='portable' AND valid=1 AND suspect=0
		FROM readings WHERE node=? AND at>=? AND at<? AND kind IN ('POS','HB','HEALTH')
		AND (kind='POS' AND repeated=0 OR `+positionLoss+`)
		ORDER BY at,kind='POS' DESC,id`, node, from, to)
	if e != nil {
		reply(w, nil, e)
		return
	}
	defer rows.Close()
	result := []fix{}
	var prev fix
	interrupted := false
	limit := a.intervals[node].limit("POS")
	for rows.Next() {
		var p fix
		var lat, lon sql.NullFloat64
		var ok sql.NullBool
		if e = rows.Scan(&p.At, &p.Session, &lat, &lon, &ok); e != nil {
			reply(w, nil, e)
			return
		}
		if !ok.Bool || !lat.Valid || !lon.Valid {
			interrupted = true
			continue
		}
		if len(result) > 0 && p.At == prev.At {
			continue
		}
		p.Lat, p.Lon = lat.Float64, lon.Float64
		p.Break = interrupted || len(result) > 0 && (p.Session != prev.Session || p.At-prev.At > limit)
		interrupted = false
		prev = p
		if n := len(result); n > 0 && result[n-1].At/width == p.At/width {
			p.Break = p.Break || result[n-1].Break
			result[n-1] = p
		} else {
			result = append(result, p)
		}
	}
	reply(w, result, rows.Err())
}
