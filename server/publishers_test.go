package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublisherDiscovery(t *testing.T) {
	a := service(t)
	direct := fixture(t, "ios_environment")
	if direct.source != "ios" {
		t.Fatalf("missing declared identity %q", direct.source)
	}
	put(t, a.db, direct, fixture(t, "ios_status"))
	retry := direct
	retry.source = "android"
	retry.hash[0] ^= 1
	if c := put(t, a.db, retry); c.conflicts != 1 {
		t.Fatal(c)
	}
	if body := request(t, a, "nodes", 200); !strings.Contains(body, `"source":"ios"`) {
		t.Fatal(body)
	}
	put(t, a.db, fixture(t, "ios_metadata"))
	put(t, a.db, fixture(t, "gateway_motion"), fixture(t, "android_metadata"), fixture(t, "android_motion"),
		fixture(t, "android_environment"), fixture(t, "android_health_no_env"), fixture(t, "esp32_environment"),
		fixture(t, "esp32_metadata"), fixture(t, "future_metadata"), fixture(t, "future_environment"))
	var list []struct {
		Node, Source string
		Latest       map[string]struct{ Mode, Basis string }
	}
	get := func() {
		if e := json.Unmarshal([]byte(request(t, a, "nodes", 200)), &list); e != nil {
			t.Fatal(e)
		}
	}
	get()
	want := map[string]string{"duo-s-01": "gateway", direct.node: "ios", "handset-a": "android", "handset-b": "android", "bench-a": "esp32", "bench-c": "weather.v2"}
	if len(list) != len(want) {
		t.Fatal(list)
	}
	for _, n := range list {
		if s, ok := want[n.Node]; !ok || n.Source != s {
			t.Fatal(n)
		}
		switch n.Node {
		case "handset-a":
			if n.Latest["MOT"].Mode != "portable" || n.Latest["ENV"].Basis != "measured_at" {
				t.Fatal(n)
			}
		case "handset-b":
			if len(n.Latest) != 1 || n.Latest["HEALTH"].Mode != "stationary" {
				t.Fatal(n)
			}
		case "bench-a":
			if len(n.Latest) != 1 || n.Latest["ENV"].Basis != "measured_at" {
				t.Fatal(n)
			}
		}
	}
	conflicting, e := decode(prefix, prefix+"/handset-a/meta", []byte(`{"schema_version":1,"node_id":"handset-a","source":"other","capabilities":{"pressure":true}}`), now())
	if e != nil {
		t.Fatal(e)
	}
	if c := put(t, a.db, conflicting); c.conflicts != 1 || c.stored != 0 {
		t.Fatal(c)
	}
	get()
	for _, n := range list {
		if n.Node == "handset-a" && n.Source != "android" {
			t.Fatal(n)
		}
	}
	var digest []byte
	if e = a.db.reader.QueryRow("SELECT digest FROM conflicts WHERE node='handset-a'").Scan(&digest); e != nil || string(digest) != string(conflicting.hash[:]) {
		t.Fatal(e, digest)
	}
	next := fixture(t, "android_motion")
	next.key = "next"
	wrong := next
	wrong.source = "esp32"
	wrong.hash[0] ^= 1
	if c := put(t, a.db, wrong, next); c.conflicts != 1 || c.stored != 1 {
		t.Fatal(c)
	}
}

func TestSourceUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 3; i++ {
		script, e := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", i))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = old.Exec(string(script)); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = old.Exec(`INSERT INTO nodes(node,source,site,meta) VALUES('handset-a','ios','',null),('verified','ios','','{"source":"ios"}');
 INSERT INTO nodes(node,source,site,status) VALUES
 ('old-handset','ios','','{"online":true,"reason":"connected","source":"android"}'),
 ('old-invalid','ios','','{"online":true,"reason":"connected","source":"invalid/name"}');
 INSERT INTO readings(node,kind,session,stamp,basis,at,seen,suspect,data) VALUES('handset-a','ENV','s','','measured_at',1234,1234,0,'{"pressure_hpa":1010}');
 INSERT INTO deployments VALUES('handset-a','site','stationary','mount',1000,0);
 INSERT INTO baselines(node,site,installation,start,reference) VALUES('handset-a','site','mount',1000,'{"first_at":1000}');
 INSERT INTO maintenance(node,started_at,reason) VALUES('handset-a',1100,'bench test')`); e != nil {
		t.Fatal(e)
	}
	old.Close()
	db, e := openStore(path, 30)
	if e != nil {
		t.Fatal(e)
	}
	defer db.close()
	a := &app{db: db}
	body := request(t, a, "nodes", 200)
	if !strings.Contains(body, `"legacy_source":"ios"`) || !strings.Contains(body, `"source":""`) || !strings.Contains(body, `"pressure_hpa":1010`) {
		t.Fatal(body)
	}
	var identities []struct {
		Node, Source string
		Legacy       string `json:"legacy_source"`
	}
	if e = json.Unmarshal([]byte(body), &identities); e != nil || len(identities) != 4 {
		t.Fatal(e, body)
	}
	for _, n := range identities {
		switch n.Node {
		case "old-handset":
			if n.Source != "android" || n.Legacy != "" {
				t.Fatal(n)
			}
		case "verified":
			if n.Source != "ios" || n.Legacy != "" {
				t.Fatal(n)
			}
		default:
			if n.Source != "" || n.Legacy != "ios" {
				t.Fatal(n)
			}
		}
	}
	m := fixture(t, "android_metadata")
	if c := put(t, db, m); c.stored != 1 {
		t.Fatal(c)
	}
	m.node = "verified"
	if c := put(t, db, m); c.conflicts != 1 {
		t.Fatal(c)
	}
	var source string
	if e = db.reader.QueryRow("SELECT source FROM nodes WHERE node='handset-a'").Scan(&source); e != nil || source != "android" {
		t.Fatal(source, e)
	}
	var count int
	if e = db.reader.QueryRow(`SELECT count(*) FROM deployments d JOIN baselines b USING(node,site,installation)
 JOIN maintenance m USING(node) WHERE d.node='handset-a' AND d.role='stationary' AND b.stop IS NULL
 AND b.reference->>'first_at'=1000 AND m.reason='bench test' AND m.ended_at IS NULL`).Scan(&count); e != nil || count != 1 {
		t.Fatal(e, count)
	}
}

func TestMigratedGatewayRetry(t *testing.T) {
	// The pre-revision server may have committed this exact record before
	// the publisher could remove it from the durable outbox.
	db := testDB(t)
	raw, err := os.ReadFile("../common/fixtures/mqtt/gateway_motion_durable.json")
	if err != nil {
		t.Fatal(err)
	}
	var m object
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "source")
	s := fixture(t, "gateway_motion_durable")
	original := s
	original.hash = sha256.Sum256([]byte(encode(m)))
	if c := put(t, db, original, s); c.stored != 1 || c.duplicates != 1 || c.conflicts != 0 {
		t.Fatal(c)
	}
	m["source"] = "gateway"
	m["data"].(object)["peak_g"] = 0.22
	changed, err := decode(prefix, prefix+"/"+s.node+"/telemetry/motion", []byte(encode(m)), s.seen)
	if err != nil || put(t, db, changed).conflicts != 1 {
		t.Fatal("a changed measurement must conflict", err)
	}
}

func TestSourceRequiredOnEveryTopic(t *testing.T) {
	a := service(t)
	put(t, a.db, fixture(t, "ios_metadata"), fixture(t, "gateway_metadata"))
	files, err := filepath.Glob("../common/fixtures/mqtt/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal(err, files)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		var m object
		if err != nil || json.Unmarshal(raw, &m) != nil {
			t.Fatal(file, err)
		}
		s := fixture(t, strings.TrimSuffix(filepath.Base(file), ".json"))
		suffix := routes[s.kind]
		if suffix == "" {
			suffix = s.kind
		}
		delete(m, "source")
		a.ingest(prefix+"/"+s.node+"/"+suffix, []byte(encode(m)), nil)
	}
	bad, err := os.ReadFile("../common/fixtures/mqtt_missing_source.json")
	if err != nil {
		t.Fatal(err)
	}
	a.ingest(prefix+"/missing-source/telemetry/environment", bad, nil)
	a.ingest(prefix+"/a/meta", []byte(`{"node_id":"a","schema_version":1,"source":false}`), nil)
	var stats map[string]any
	if err = json.Unmarshal([]byte(request(t, a, "system", 200)), &stats); err != nil || len(a.queue) != 0 ||
		stats["missing_source"] != float64(len(files)+1) || stats["invalid_source"] != 1.0 || stats["malformed"] != float64(len(files)+2) {
		t.Fatal(err, stats)
	}
}

func TestRejectedPublisherInput(t *testing.T) {
	conflict, e := os.ReadFile("../common/fixtures/mqtt_source_conflict.json")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = decode(prefix, prefix+"/bench-a/meta", conflict, now()); e != invalidSource {
		t.Fatal("conflicting source", e)
	}
	bad, e := os.ReadFile("../common/fixtures/mqtt_env_rejected.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Name string
		Data json.RawMessage
	}
	if e = json.Unmarshal(bad, &cases); e != nil || len(cases) == 0 {
		t.Fatal(e)
	}
	for _, tc := range cases {
		_, e = decode(prefix, prefix+"/a/telemetry/environment", []byte(fmt.Sprintf(`{"schema_version":1,"node_id":"a","source":"future","session_id":"s","sequence":1,"deployment_mode":"stationary","source_uptime_ms":1,"measured_at":"2026-12-19T12:34:56Z","message_type":"ENV","data":%s}`, tc.Data)), now())
		if e != invalid {
			t.Fatal(tc.Name, e)
		}
	}
	for _, tail := range []string{`"source":null`, `"source":""`, `"source":123`, `"source":"a/b"`, `"source":"ios","gateway":"landslided"`} {
		if _, e = decode(prefix, prefix+"/a/meta", []byte(`{"node_id":"a","schema_version":1,`+tail+`}`), now()); e != invalidSource {
			t.Fatal(tail, e)
		}
	}
	if _, e = decode(prefix, prefix+"/a/meta", []byte(`{"node_id":"a","schema_version":1,"source":"x","capabilities":{"pressure":"true"}}`), now()); e != invalid {
		t.Fatal(e)
	}
	if _, e = decode(prefix, prefix+"/a/status", []byte(`{"node_id":"a","schema_version":1,"source":"esp32","online":false,"reason":"shutdown"}`), now()); e != nil {
		t.Fatal(e)
	}
}

func TestDirectEnvironment(t *testing.T) {
	a := lab(t)
	n := fixture(t, "esp32_environment_analog")
	a.inventory.Sites[0].Nodes = []member{{ID: n.node, Role: "stationary"}}
	a.profiles[n.node] = a.profiles["duo-s-01"]
	base := now() - 10000
	packet := func(i int, data string) sample {
		at := base + int64(i)*2000
		p := n
		p.at = at
		p.seen = at
		tick := int64(10000 + i*2000)
		p.tick = &tick
		p.key = fmt.Sprint(i)
		if data != "" {
			p.data = data
		}
		return p
	}
	// DHT only, with no metadata and even with profiles configured, supplies
	// neither movement nor plate or soil assessment.
	put(t, a.db, packet(0, `{"temperature_c":25,"humidity_percent":60}`))
	if s := readSummary(t, a); s.Eligible != 0 || s.State != "unavailable" {
		t.Fatal(s)
	}
	a.intervals = map[string]cadence{n.node: {Env: 2}}
	for i := -4; i < 0; i++ {
		put(t, a.db, packet(i, `{"soil_raw":2265}`))
	}
	first := packet(1, "")
	repeat := first
	repeat.key = "repeated"
	second := packet(3, `{"rain_raw":2500}`)
	extra := packet(4, `{"temperature_c":24,"light_lux":110,"light_lux_age_s":30}`)
	put(t, a.db, first, repeat, packet(2, `{"humidity_percent":40}`), second, extra)
	var lastLight int64
	if e := a.db.reader.QueryRow("SELECT at FROM last_valid WHERE node=? AND field='light_lux'", n.node).Scan(&lastLight); e != nil || lastLight != extra.at-30000 {
		t.Fatal(lastLight, e)
	}
	body := request(t, a, "nodes", 200)
	for _, key := range []string{`"value":"Wet"`, `"value":50`, `"light_lux":true`, `"source":"esp32"`} {
		if !strings.Contains(body, key) {
			t.Fatal(key, body)
		}
	}
	if body = request(t, a, "sites", 200); !strings.Contains(body, `"plate":"Wet"`) || !strings.Contains(body, `"percent":50`) || !strings.Contains(body, `"state":"unsupported"`) {
		t.Fatal(body)
	}
	q := fmt.Sprintf("?node=%s&from=%d&to=%d&times=1&field=", n.node, base, base+11000)
	for _, f := range []string{"rain_state", "soil_relative_percent", "light_lux", "humidity_percent", "rain_raw"} {
		if data := request(t, a, "history"+q+f, 200); !strings.Contains(data, `"low_at":`) || f != "rain_state" && strings.Contains(data, `"low":null`) {
			t.Fatal(f, data)
		}
	}
	rows, e := csv.NewReader(strings.NewReader(request(t, a, "export.csv"+q+"rain_state", 200))).ReadAll()
	if e != nil || len(rows) != 4 || rows[2][17] != "true" || rows[3][13] != "Wet" {
		t.Fatal(e, rows)
	}
	put(t, a.db, packet(5, `{"rain_raw":null}`))
	if body = request(t, a, "sites", 200); strings.Contains(body, `"plate":"Wet"`) || !strings.Contains(body, `"state":"invalid"`) {
		t.Fatal(body)
	}
	if _, e = a.maintenanceCommand([]string{"maintenance", "start", n.node}, now()); e != nil {
		t.Fatal(e)
	}
	if s := readSummary(t, a); s.State != "paused" {
		t.Fatal(s)
	}
}

func TestQuietSensorRemainsExpected(t *testing.T) {
	a := lab(t)
	p := fixture(t, "esp32_environment_analog")
	a.inventory.Sites[0].Nodes = []member{{ID: p.node, Role: "stationary"}}
	a.profiles[p.node] = a.profiles["duo-s-01"]
	p.at = now() - 21000
	p.seen = p.at
	dht := p
	dht.key = "dht"
	dht.data = `{"temperature_c":24}`
	dht.at += 20000
	dht.seen = dht.at
	tick := *p.tick + 20000
	dht.tick = &tick
	put(t, a.db, p, dht)
	s := readSummary(t, a)
	if s.Eligible != 1 || !s.MissingEnvironment || s.MissingMovement || s.LastValid != p.at || s.State != "unavailable" {
		t.Fatal(s)
	}
}

func TestSparseChannelsAndFreshness(t *testing.T) {
	a := service(t)
	p := fixture(t, "esp32_environment")
	p.at = now() - 4000
	p.seen = p.at
	failure := p
	failure.key = "new"
	failure.data = `{"temperature_c":null}`
	rain := p
	rain.key = "other"
	rain.data = `{"rain_raw":0}`
	put(t, a.db, p, failure, rain)
	body := request(t, a, "nodes", 200)
	var list []struct {
		Latest map[string]struct{ Fields fieldSet }
	}
	if e := json.Unmarshal([]byte(body), &list); e != nil {
		t.Fatal(e)
	}
	fields := list[0].Latest["ENV"].Fields
	if len(fields) != 3 || fields["temperature_c"].Value != nil || *fields["rain_raw"].Value != 0 || *fields["humidity_percent"].Value != 59 {
		t.Fatal(body)
	}
	health := fixture(t, "android_health_no_env")
	health.data = `{"temperature_c":35,"humidity_percent":80,"light_lux":50}`
	put(t, a.db, health)
	var count int
	if e := a.db.reader.QueryRow("SELECT count(*) FROM last_valid WHERE node=?", health.node).Scan(&count); e != nil || count != 0 {
		t.Fatal(e, count)
	}
}
