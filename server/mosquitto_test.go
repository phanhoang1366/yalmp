package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Always launch a private broker. Neither SW_BROKER nor system configuration
// is used. A one-packet window makes a missing PUBACK stall the next delivery.
func startMosquitto(t *testing.T, inflight int) (string, mqtt.Client) {
	t.Helper()
	bin := os.Getenv("SW_TEST_MOSQUITTO")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("mosquitto"); err != nil {
			t.Skip("set SW_TEST_MOSQUITTO to the mosquitto executable")
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	dir := t.TempDir()
	conf := filepath.Join(dir, "mosquitto.conf")
	settings := fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\nmax_inflight_messages %d\nmax_queued_messages 1000\n", port, inflight)
	if err := os.WriteFile(conf, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.Create(filepath.Join(dir, "broker.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-c", conf, "-v")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	err = cmd.Start()
	logFile.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			b, _ := os.ReadFile(logFile.Name())
			t.Logf("broker log:\n%s", b)
		}
	})
	waitForMQTT(t, "loopback listener", func() bool {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e != nil {
			return false
		}
		c.Close()
		return true
	})
	uri := "tcp://" + addr
	pub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(uri).SetClientID("test-publisher").SetAutoReconnect(false))
	waitToken(t, pub.Connect())
	t.Cleanup(func() { pub.Disconnect(100) })
	return uri, pub
}

func waitForMQTT(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitToken(t *testing.T, tok mqtt.Token) {
	t.Helper()
	if !tok.WaitTimeout(5 * time.Second) {
		t.Fatal("MQTT token timed out")
	}
	if err := tok.Error(); err != nil {
		t.Fatal(err)
	}
}

func subscriberDB(t *testing.T, path string) *app {
	t.Helper()
	db, err := openStore(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.close)
	return &app{db: db, prefix: prefix, queue: make(chan delivery, 512), scoring: scoringProfile(t)}
}

func startSubscriber(t *testing.T, a *app, addr, id string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	drained, disconnected := make(chan struct{}), make(chan struct{})
	go a.write(ctx, drained, a.db.batch)
	go func() {
		defer close(disconnected)
		a.broker(ctx, mqtt.NewClientOptions().AddBroker(addr).SetClientID(id))
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		<-disconnected
		a.stopIngestion()
		<-drained
		a.db.close()
	})
	t.Cleanup(stop)
	waitForMQTT(t, "subscriber SUBACK", a.online.Load)
	return stop
}

const testMotionTopic = prefix + "/iphone6s-01/telemetry/motion"

func publishMotion(t *testing.T, pub mqtt.Client, seq int, at int64) {
	t.Helper()
	m := packetFixture(t, "ios_motion")
	m["measured_at"] = time.UnixMilli(at).UTC().Format(time.RFC3339Nano)
	m["source_uptime_ms"], m["sequence"] = 200000+1000*seq, seq
	d := m["data"].(object)
	d["roll_deg"], d["pitch_deg"] = 7, 0
	waitToken(t, pub.Publish(testMotionTopic, 1, false, encode(m)))
}

func checkCommitted(t *testing.T, a *app, want int) {
	t.Helper()
	var rows, ids int
	if err := a.db.reader.QueryRow("SELECT (SELECT COUNT(*) FROM readings),(SELECT COUNT(*) FROM identities)").Scan(&rows, &ids); err != nil {
		t.Fatal(err)
	}
	if rows != want || ids != want {
		t.Fatalf("readings=%d identities=%d, want %d each", rows, ids, want)
	}
}

func TestMosquittoRestart(t *testing.T) {
	addr, pub := startMosquitto(t, 1)
	path := filepath.Join(t.TempDir(), "history.db")
	const id = "test-restart"
	a := subscriberDB(t, path)
	stop := startSubscriber(t, a, addr, id)
	if a.resumed.Load() {
		t.Fatal("unexpected preexisting session")
	}
	stop()

	// Non-retained observations sent while the server is completely down.
	// The malformed head must not block the valid history behind it.
	waitToken(t, pub.Publish(testMotionTopic, 1, false, "{"))
	base := now() - 25000
	for i := 1; i <= 16; i++ {
		publishMotion(t, pub, i, base+int64(i)*1000)
	}
	publishMotion(t, pub, 16, base+16000)
	a = subscriberDB(t, path)
	var err error
	a.inventory, err = loadSites("deploy/sites.example.json")
	if err != nil {
		t.Fatal(err)
	}
	a.inventory.Sites[0].Nodes = []member{{ID: "iphone6s-01", Role: "stationary", Installation: "board-1"}}
	laboratoryBaseline(t, a, "lab-01", base-600000)
	if err = a.initWarnings(context.Background(), warningLab(t)); err != nil {
		t.Fatal(err)
	}
	startSubscriber(t, a, addr, id)
	if !a.resumed.Load() {
		t.Fatal("session missing")
	}
	// Evaluate while the severe, delayed series drains, including its tail
	// within the feature window. It must never provide live evidence.
	var evaluated int64
	waitForMQTT(t, "historical motion", func() bool {
		stored := a.stored.Load()
		if stored == evaluated {
			return false
		}
		evaluated = stored
		if err := a.warnings.evaluate(context.Background(), a, time.Now()); err != nil {
			t.Fatal(err)
		}
		v := a.warnings.published.Load().sites["lab-01"]
		if v.State != "UNASSESSED" || v.Latest != 0 || len(v.Candidates) != 0 {
			t.Fatal(v.warningDecision)
		}
		return stored == 16
	})
	waitForMQTT(t, "duplicate", func() bool { return a.duplicates.Load() == 1 })
	if a.malformed.Load() != 1 || a.stored.Load() != 16 {
		t.Fatalf("malformed=%d stored=%d", a.malformed.Load(), a.stored.Load())
	}
	checkCommitted(t, a, 16)
	var transitions int
	if err := a.db.reader.QueryRow("SELECT count(*) FROM warning_events WHERE kind='transition'").Scan(&transitions); err != nil || transitions != 0 {
		t.Fatal("unexpected persisted transition", transitions, err)
	}
	var first, last int64
	if err := a.db.reader.QueryRow("SELECT min(at),max(at) FROM readings").Scan(&first, &last); err != nil || first != base+1000 || last != base+16000 {
		t.Fatal(first, last, err)
	}
}

func TestMosquittoBackpressure(t *testing.T) {
	addr, pub := startMosquitto(t, 20)
	a := subscriberDB(t, filepath.Join(t.TempDir(), "history.db"))
	a.queue = make(chan delivery, 2)
	holdWrites(t, a)
	startSubscriber(t, a, addr, "test-overload")
	base := now() - 30000
	// Stall the first batch before sending the burst. Otherwise the entire
	// burst can fit in a single transaction even with a two-slot queue.
	publishMotion(t, pub, 1, base+1000)
	waitForMQTT(t, "writer retry", a.retrying.Load)
	for i := 2; i <= 12; i++ {
		publishMotion(t, pub, i, base+1000*int64(i))
	}
	waitForMQTT(t, "storage failure and controlled disconnect", func() bool {
		return a.retrying.Load() && a.connectErrors.Load() > 0 && !a.online.Load()
	})
	if a.backpressure.Load() == 0 || len(a.queue) != cap(a.queue) || a.rejected.Load() != 0 {
		t.Fatal("expected a bounded full queue without QoS 1 drops")
	}
	checkCommitted(t, a, 0)
	releaseWrites(t, a)
	waitForMQTT(t, "resumption and catch-up", func() bool {
		return a.resumed.Load() && a.online.Load() && a.stored.Load() == 12
	})
	checkCommitted(t, a, 12)
	if a.retrying.Load() || a.duplicates.Load() == 0 {
		t.Fatal("expected recovery with redelivery of unacknowledged messages")
	}
}

func TestMosquittoCrash(t *testing.T) {
	addr, pub := startMosquitto(t, 1)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		exit, committed int
	}{
		{"before-commit", 71, 0}, {"after-commit", 72, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			startSubscriber(t, subscriberDB(t, path), addr, tc.name)()
			publishMotion(t, pub, 1, now()-30000)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMosquittoCrashWorker$", "-test.v")
			cmd.Env = append(os.Environ(), "SW_TEST_CRASH="+tc.name, "SW_TEST_ADDR="+addr, "SW_TEST_DB="+path)
			out, err := cmd.CombinedOutput()
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != tc.exit {
				t.Fatalf("worker: %v %s", err, out)
			}
			a := subscriberDB(t, path)
			checkCommitted(t, a, tc.committed)
			startSubscriber(t, a, addr, tc.name)
			waitForMQTT(t, "redelivery after process death", func() bool { return a.stored.Load()+a.duplicates.Load() > 0 })
			if !a.resumed.Load() || a.duplicates.Load() != int64(tc.committed) || a.stored.Load() != int64(1-tc.committed) {
				t.Fatal("unexpected session or deduplication outcome")
			}
			checkCommitted(t, a, 1)
		})
	}
}

// The parent requires a specific process exit. No defers, DISCONNECT,
// SQLite close or writer PUBACK can run between the boundary and exit.
func TestMosquittoCrashWorker(t *testing.T) {
	id := os.Getenv("SW_TEST_CRASH")
	if id == "" {
		t.Skip("subprocess only")
	}
	a := subscriberDB(t, os.Getenv("SW_TEST_DB"))
	ctx := context.Background()
	go a.write(ctx, make(chan struct{}), func(batch []sample) (counts, error) {
		if len(batch) != 1 {
			os.Exit(70)
		}
		if id == "before-commit" {
			tx, err := a.db.writer.Begin()
			var c counts
			if err != nil || a.db.save(tx, batch[0], &c) != nil || c.stored != 1 {
				os.Exit(70)
			}
			os.Exit(71)
		}
		c, err := a.db.batch(batch)
		if err != nil || c.stored != 1 {
			os.Exit(70)
		}
		os.Exit(72)
		return c, err
	})
	a.broker(ctx, mqtt.NewClientOptions().AddBroker(os.Getenv("SW_TEST_ADDR")).SetClientID(id))
}
