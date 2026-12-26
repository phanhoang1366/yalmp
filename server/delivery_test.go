package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func TestDeliveryEnvelope(t *testing.T) {
	a := service(t)
	a.start = time.UnixMilli(saiTime - 60000)
	a.scoring.Delay = 1750
	a.intervals = map[string]cadence{"duo-s-01": {Env: 7}}
	var batch []sample
	appendPacket := func(name string, seq, delay int64) {
		t.Helper()
		raw, err := os.ReadFile("../common/fixtures/mqtt/" + name + ".json")
		var m object
		if err != nil || json.Unmarshal(raw, &m) != nil {
			t.Fatal(name, err)
		}
		stamp, tick := "measured_at", "source_uptime_ms"
		if m["gateway_session_id"] != nil {
			stamp, tick = "received_at", "mcu_uptime_ms"
		}
		at := saiTime + seq*1000
		m[stamp], m[tick], m["sequence"] = time.UnixMilli(at).UTC().Format(time.RFC3339Nano), seq*1000, seq
		s, err := decode(prefix, prefix+"/"+str(m["node_id"])+"/"+routes[str(m["message_type"])], []byte(encode(m)), at+delay)
		if err != nil {
			t.Fatal(err)
		}
		batch = append(batch, s)
	}
	appendPacket("gateway_motion", 1, 100)
	appendPacket("gateway_motion", 2, 1750)
	appendPacket("gateway_motion", 3, 1751)
	appendPacket("gateway_motion", 3, 1751)
	appendPacket("gateway_environment_valid", 10, 7000)
	appendPacket("gateway_environment_valid", 11, 7001)
	appendPacket("ios_motion", 1, -5000)
	appendPacket("ios_motion", 2, -5001)
	if !batch[7].suspect || batch[7].at != batch[7].seen {
		t.Fatal("expected normalized history time")
	}
	if !a.commitDeliveries(context.Background(), batch, a.db.batch) {
		t.Fatal("save")
	}
	r := a.deliveryReport(saiTime + 19000)
	if len(r.Streams) != 3 || r.From != a.start.UnixMilli() || a.deliveryReport(r.At+200) != r {
		t.Fatal(r)
	}
	m, e, i := r.Streams[0], r.Streams[1], r.Streams[2]
	if m.Node != "duo-s-01" || m.Stream != "MOT" || m.Basis != "received_at" || m.Limit != 1750 || m.Count != 3 || m.Duplicates != 1 || m.Late != 1 ||
		m.LastEligible != saiTime+3750 || m.Status != "delayed" || *m.Median != 1750 || *m.Latest != 1751 || m.P95 != nil {
		t.Fatal(m)
	}
	if e.Stream != "ENV" || e.Limit != 7000 || e.Late != 1 || *e.Median != 7000.5 || *e.Eligible != 50 {
		t.Fatal(e)
	}
	if i.Basis != "measured_at" || i.Future != 1 || *i.Min != -5001 || *i.Max != -5000 || *i.Latest != -5001 || i.Status != "future_skew" || *i.Eligible != 50 {
		t.Fatal(i)
	}
}

func TestDeliveryWindow(t *testing.T) {
	a := service(t)
	a.start = time.UnixMilli(saiTime)
	k := streamKey{"lab", "MOT"}
	for i := int64(1); i <= 20; i++ {
		a.timing.record(timingInput{k, timingPoint{seen: saiTime + i, delay: i, commit: 30}})
	}
	r := a.deliveryReport(saiTime + 20)
	s := r.Streams[0]
	if *s.P95 != 19 || *s.Min != 1 || *s.Max != 20 || *s.Median != 10.5 || *s.Commit != 30 || *s.Latest != 20 {
		t.Fatal(s)
	}
	if len(a.deliveryReport(saiTime+20+timingWindow).Streams) != 0 {
		t.Fatal("not expired")
	}
	for i := int64(1); i <= pointLimit+5; i++ {
		a.timing.record(timingInput{k, timingPoint{seen: saiTime + timingWindow + 1100 + i, delay: i}})
	}
	s = a.deliveryReport(saiTime + timingWindow + 2000).Streams[0]
	if !s.Truncated || s.Count != pointLimit || *s.Min != 6 || *s.Max != pointLimit+5 {
		t.Fatal(s)
	}
	restart := &app{db: a.db, stats: stats{start: time.UnixMilli(saiTime + timingWindow + 2001)}}
	if got := restart.deliveryReport(saiTime + timingWindow + 2002); len(got.Streams) > 0 || got.From != restart.start.UnixMilli() {
		t.Fatal(got)
	}
}

func TestDeliveryMissingStampAndFailure(t *testing.T) {
	a := service(t)
	raw, err := os.ReadFile("../common/fixtures/mqtt/gateway_motion.json")
	var m object
	if err != nil || json.Unmarshal(raw, &m) != nil {
		t.Fatal(err)
	}
	delete(m, "received_at")
	for range 2 {
		a.ingest(prefix+"/duo-s-01/telemetry/motion", []byte(encode(m)), nil)
		m["received_at"] = "bad"
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if a.commitDeliveries(ctx, nil, func([]sample) (counts, error) {
		var c counts
		s := fixture(t, "gateway_motion")
		s.seen, s.at = a.start.UnixMilli(), a.start.UnixMilli()
		c.observe(s, timingPoint{})
		return c, errors.New("rollback")
	}) {
		t.Fatal("failed commit accepted")
	}
	var system struct{ Delivery deliveryReport }
	if err := json.Unmarshal([]byte(request(t, a, "system", 200)), &system); err != nil {
		t.Fatal(err)
	}
	s := system.Delivery.Streams[0]
	if len(system.Delivery.Streams) != 1 || s.Invalid != 2 || s.Count != 0 || s.Latest != nil || s.Eligible != nil || a.malformed.Load() != 2 || len(a.queue) != 0 {
		t.Fatal(s)
	}
}

func TestDeliveryReportingButLate(t *testing.T) {
	r := buildRig(t, "gateway_motion", saiTime)
	a := r.a
	a.start = time.UnixMilli(saiTime - 80000)
	health := fixture(t, "gateway_health")
	health.at, health.seen = saiTime, saiTime+120
	put(t, a.db, health)
	var batch []sample
	for i := -70; i <= 0; i++ {
		x := r.sample(i, 5.1)
		x.seen += 2200
		batch = append(batch, x)
	}
	backfill := r.sample(-600, 7)
	backfill.seen = saiTime + 2210
	batch = append(batch, backfill)
	if !a.commitDeliveries(context.Background(), batch, a.db.batch) {
		t.Fatal("batch")
	}
	s := a.deliveryReport(saiTime + 2250).Streams[0]
	if s.Count != 72 || s.Older != 1 || s.Late != 72 || s.LastEligible != 0 || *s.Eligible != 0 || *s.Max != 602210 {
		t.Fatal(s)
	}
	v := r.at(2250)
	n := v.Result.Nodes[0]
	if n.Connectivity != "Reporting" || n.Features["T"].Quality != "delayed" || len(v.Motion) != 0 || len(v.Candidates) != 0 {
		t.Fatal(n.Connectivity, n.Features["T"], v.warningDecision)
	}
}
