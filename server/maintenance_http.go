package main

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type adminAccess struct {
	origin, secret string
	users          map[string]bool
}

func readAdmin() (adminAccess, error) {
	c := adminAccess{origin: env("ADMIN_ORIGIN", ""), secret: env("PROXY_SECRET", ""), users: map[string]bool{}}
	names := env("ADMIN_USERS", "")
	if c.origin == "" && c.secret == "" && names == "" {
		return c, nil
	}
	bad := errors.New("set SW_ADMIN_ORIGIN to the HTTPS origin, SW_ADMIN_USERS to comma-separated accounts and SW_PROXY_SECRET to 64 hex digits, or omit all three")
	u, err := url.Parse(c.origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || c.origin != "https://"+u.Host {
		return adminAccess{}, bad
	}
	if _, err = hex.DecodeString(c.secret); err != nil || len(c.secret) != 64 {
		return adminAccess{}, bad
	}
	for _, name := range strings.Split(names, ",") {
		name = strings.TrimSpace(name)
		if !nodeID.MatchString(name) {
			return adminAccess{}, bad
		}
		c.users[name] = true
	}
	return c, nil
}
func (c adminAccess) authorized(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return c.secret != "" && err == nil && net.ParseIP(host).IsLoopback() && "https://"+r.Host == c.origin &&
		len(r.Header.Values("X-Slopewatch-User")) == 1 && c.users[r.Header.Get("X-Slopewatch-User")] &&
		len(r.Header.Values("X-Slopewatch-Proxy")) == 1 && subtle.ConstantTimeCompare([]byte(c.secret), []byte(r.Header.Get("X-Slopewatch-Proxy"))) == 1
}
func (m maintenance) tag() string { return strconv.Quote(strconv.FormatInt(m.ID, 10)) }

func (c adminAccess) allowsWrite(r *http.Request, action string) bool {
	return c.authorized(r) && len(r.Header.Values("Origin")) == 1 && r.Header.Get("Origin") == c.origin &&
		len(r.Header.Values("X-Slopewatch-Action")) == 1 && r.Header.Get("X-Slopewatch-Action") == action &&
		http.NewCrossOriginProtection().Check(r) == nil
}

func (a *app) maintenanceHTTP(w http.ResponseWriter, r *http.Request) {
	node := r.PathValue("node")
	action := "show"
	if r.Method == "PUT" || r.Method == "DELETE" {
		if !a.admin.allowsWrite(r, "maintenance") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		action = "end"
		if r.Method == "PUT" {
			action = "start"
		}
	}
	if !nodeID.MatchString(node) {
		http.Error(w, "invalid node", 400)
		return
	}
	var input maintenanceInput
	if action == "start" {
		mimeType, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || mimeType != "application/json" {
			http.Error(w, "expected JSON", 415)
			return
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid maintenance request", 400)
			return
		}
	}
	m, e := a.maintain(r.Context(), action, node, input, r.Header.Get("If-Match"), now())
	switch e {
	case unknownNode:
		http.Error(w, e.Error(), 404)
	case invalidMaintenance:
		http.Error(w, e.Error(), 400)
	case changedMaintenance:
		http.Error(w, e.Error(), 412)
	default:
		if m != nil {
			w.Header().Set("ETag", m.tag())
		}
		reply(w, m, e)
	}
}
