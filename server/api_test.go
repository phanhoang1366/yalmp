package main

import (
	"context"
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func service(t *testing.T) *app {
	p, err := loadSAI("")
	if err != nil {
		t.Fatal(err)
	}
	return &app{scoring: p, db: testDB(t), queue: make(chan sample, 8), prefix: prefix, stats: stats{start: time.Now()}}
}
func request(t *testing.T, a *app, path string, code int) string {
	t.Helper()
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/"+path, nil))
	if w.Code != code {
		t.Fatalf("%s got %d %s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}
func TestAPI(t *testing.T) {
	a := service(t)
	for _, path := range []string{"nodes", "events", "history?node=a&field=rms_g&from=1&to=5"} {
		if strings.TrimSpace(request(t, a, path, 200)) != "[]" {
			t.Fatal(path)
		}
	}
	for _, params := range []string{"", "from=0&to=0", "from=0&to=604800001", "from=1&to=2&width=0"} {
		request(t, a, "history?node=a&field=rms_g&"+params, 400)
	}
	request(t, a, "history?node=a&field=nope&from=0&to=1", 400)
	b := fixture(t, "gateway_motion_durable")
	b.at = now() - 10
	b.seen = b.at
	older := fixture(t, "gateway_motion")
	older.at = b.at - 1000
	older.seen = b.at
	d := fixture(t, "gateway_health")
	d.at = b.at
	d.seen = d.at
	put(t, a.db, b, d, older)
	body := request(t, a, "nodes", 200)
	if !strings.Contains(body, `"state":"Reporting"`) || !strings.Contains(body, `"seq":"15"`) {
		t.Fatal(body)
	}
	if !strings.Contains(request(t, a, "events", 200), `"impacts":1`) {
		t.Fatal("event")
	}
	q := fmt.Sprintf("?node=%s&field=peak_g&from=%d&to=%d", b.node, b.at-2000, b.at+1)
	body = request(t, a, "history"+q, 200)
	if !strings.Contains(body, `"high":0.155`) || !strings.Contains(body, `"vibrations":1`) {
		t.Fatal(body)
	}
	if !strings.Contains(request(t, a, "export.csv"+q, 200), b.record) {
		t.Fatal("csv")
	}
	d.session = "restart"
	d.at++
	put(t, a.db, d, b)
	if !strings.Contains(request(t, a, "nodes", 200), `"stale":true`) {
		t.Fatal("session not stale")
	}
}
func TestValidation(t *testing.T) {
	a := service(t)
	topic := prefix + "/iphone6s-01/telemetry/motion"
	b, _ := os.ReadFile("../common/fixtures/mqtt/ios_motion.json")
	var m object
	json.Unmarshal(b, &m)
	m["measured_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	b = []byte(encode(m))
	data := m["data"].(object)
	m["sequence"] = json.Number("18446744073709551615")
	a.ingest(topic, []byte(encode(m)))
	if s := <-a.queue; s.seq != "18446744073709551615" {
		t.Fatal(s.seq)
	}
	a.ingest(topic+"x", b)
	delete(data, "peak_g")
	a.ingest(topic, []byte(encode(m)))
	data["peak_g"] = false
	a.ingest(topic, []byte(encode(m)))
	m["message_type"] = "unknown"
	a.ingest(topic, []byte(encode(m)))
	a.ingest(topic, []byte("{"))
	if a.malformed.Load() != 3 || a.unsupported.Load() != 1 || a.mismatch.Load() != 1 {
		t.Fatal("counters")
	}
	for i := 0; i < 9; i++ {
		a.ingest(topic, b)
	}
	if a.rejected.Load() != 1 {
		t.Fatal("capacity")
	}
	done := make(chan struct{})
	close(a.queue)
	a.write(done)
	if a.stored.Load() != 1 || a.duplicates.Load() != 7 {
		t.Fatal("shutdown drain")
	}
}
func TestRepeatedAndClock(t *testing.T) {
	a := service(t)
	s := fixture(t, "gateway_motion")
	dup := s
	dup.key = "next"
	dup.at += 1000
	put(t, a.db, s, dup)
	var at int64
	if e := a.db.reader.QueryRow("SELECT at FROM last_valid WHERE field='peak_g'").Scan(&at); e != nil || at != s.at {
		t.Fatal(e, at)
	}
	b, _ := os.ReadFile("../common/fixtures/mqtt/gateway_motion.json")
	future, e := decode(prefix, prefix+"/duo-s-01/telemetry/motion", b, s.at-60000)
	if e != nil || !future.suspect || future.at != future.seen {
		t.Fatal(e)
	}
}
func TestBrokerReconnect(t *testing.T) {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	a := service(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.broker(ctx, mqtt.NewClientOptions().AddBroker("tcp://"+listener.Addr().String()).SetClientID("local-test"))
	}()
	defer func() { cancel(); <-done }()
	b, _ := os.ReadFile("../common/fixtures/mqtt/gateway_status.json")
	for i := 0; i < 2; i++ {
		listener.(*net.TCPListener).SetDeadline(time.Now().Add(6 * time.Second))
		c, e := listener.Accept()
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		read := func() packets.ControlPacket {
			pkt, e := packets.ReadPacket(c)
			if e != nil {
				t.Fatal(e)
			}
			return pkt
		}
		read()
		ack := packets.NewControlPacket(packets.Connack)
		ack.Write(c)
		sub := read().(*packets.SubscribePacket)
		if len(sub.Topics) != 4 {
			t.Fatal(sub)
		}
		ok := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
		ok.MessageID = sub.MessageID
		ok.ReturnCodes = []byte{1, 1, 1, 1}
		ok.Write(c)
		msg := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
		msg.TopicName = prefix + "/duo-s-01/status"
		msg.Qos = 1
		msg.MessageID = 1
		msg.Payload = b
		msg.Write(c)
		if _, ok := read().(*packets.PubackPacket); !ok {
			t.Fatal("no PUBACK")
		}
		c.Close()
		select {
		case sample := <-a.queue:
			put(t, a.db, sample)
		case <-time.After(time.Second):
			t.Fatal("no delivery")
		}
		if !strings.Contains(request(t, a, "nodes", 200), "duo-s-01") {
			t.Fatal("history unavailable")
		}
	}
}
