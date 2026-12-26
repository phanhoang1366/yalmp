package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestMonitoredMotionFlushesDrainedBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &app{queue: make(chan delivery, 8)}
		a.inventory.Sites = []site{{Nodes: []member{{ID: "mount", Role: "stationary"}}}}
		done := make(chan struct{})
		var order string
		send := func(kind, id string) {
			a.queue <- delivery{sample: sample{kind: kind, node: id}, ack: func() { order += id }}
		}
		send("ENV", "soil")
		send("MOT", "mount")
		send("HEALTH", "health")
		go a.write(context.Background(), done, func(batch []sample) (counts, error) {
			order += "commit/"
			return counts{stored: int64(len(batch))}, nil
		})
		defer func() { a.stopIngestion(); <-done }()
		// No timer has fired. Even the non-motion tail must be committed
		// and acknowledged in order, with the earlier motion observation.
		synctest.Wait()
		if order != "commit/soilmounthealth" || a.stored.Load() != 3 {
			t.Fatal(order)
		}
		send("MOT", "other")
		synctest.Wait()
		if a.stored.Load() != 3 {
			t.Fatal("unmonitored motion bypassed ordinary batching")
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if order != "commit/soilmounthealthcommit/other" {
			t.Fatal(order)
		}
	})
}

// Abort after reserving an identity, so a partial rollback would turn the
// retry into a false duplicate.
func holdWrites(t *testing.T, a *app) {
	t.Helper()
	if _, err := a.db.writer.Exec("CREATE TRIGGER hold BEFORE INSERT ON readings BEGIN SELECT RAISE(ABORT,'test write failure'); END"); err != nil {
		t.Fatal(err)
	}
}

func releaseWrites(t *testing.T, a *app) {
	t.Helper()
	if _, err := a.db.writer.Exec("DROP TRIGGER hold"); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryCommitOrder(t *testing.T) {
	a := service(t)
	holdWrites(t, a)
	m := packetFixture(t, "ios_motion")
	m["measured_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	b := []byte(encode(m))
	acks := make(chan int, 8)
	for i, data := range [][]byte{b, []byte("{"), make([]byte, 32769), b} {
		if !a.ingest(testMotionTopic, data, func() { acks <- i }) {
			t.Fatal("unexpected overload")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go a.write(ctx, done, a.db.batch)
	defer func() { cancel(); a.stopIngestion(); <-done }()
	waitForMQTT(t, "first write retry", a.retrying.Load)
	checkCommitted(t, a, 0)
	if len(acks) > 0 || a.stored.Load() != 0 || a.duplicates.Load() != 0 {
		t.Fatal("acknowledged a rolled-back batch")
	}
	releaseWrites(t, a)
	for i := 0; i < 4; i++ {
		select {
		case got := <-acks:
			if got != i {
				t.Fatalf("ack %d arrived instead of %d", got, i)
			}
			checkCommitted(t, a, 1)
		case <-time.After(3 * time.Second):
			t.Fatal("missing ack", i)
		}
	}
	if a.retrying.Load() || a.failures.Load() == 0 || a.stored.Load() != 1 || a.duplicates.Load() != 1 || a.malformed.Load() != 1 || a.rejected.Load() != 1 {
		t.Fatal("incorrect retry or validation counters")
	}
}

func TestDeliveryFailedShutdown(t *testing.T) {
	a := service(t)
	holdWrites(t, a)
	m := packetFixture(t, "ios_motion")
	m["measured_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	a.ingest(testMotionTopic, []byte(encode(m)), func() { t.Error("acknowledged failed shutdown write") })
	a.stopIngestion()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.write(ctx, make(chan struct{}), a.db.batch)
	checkCommitted(t, a, 0)
	if a.failures.Load() != 1 {
		t.Fatal("expected one failed attempt on shutdown")
	}
}

func TestDeliveryCommitFailure(t *testing.T) {
	a := service(t)
	// The constraint is checked only at COMMIT. SQLite can leave the
	// transaction open after the Go *sql.Tx has already been marked done.
	if _, err := a.db.writer.Exec(`
		CREATE TABLE parent(id INTEGER PRIMARY KEY);
		CREATE TABLE child(id INTEGER REFERENCES parent(id) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER delay_commit AFTER INSERT ON readings BEGIN INSERT INTO child VALUES(1); END;`); err != nil {
		t.Fatal(err)
	}
	m := packetFixture(t, "ios_motion")
	m["measured_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	acked := make(chan struct{}, 1)
	a.ingest(testMotionTopic, []byte(encode(m)), func() { acked <- struct{}{} })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go a.write(ctx, done, a.db.batch)
	defer func() { cancel(); a.stopIngestion(); <-done }()
	waitForMQTT(t, "failed COMMIT", a.retrying.Load)
	checkCommitted(t, a, 0)
	if len(acked) > 0 {
		t.Fatal("acknowledged a failed commit")
	}
	if _, err := a.db.writer.Exec("INSERT INTO parent VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-acked:
		checkCommitted(t, a, 1)
	case <-time.After(3 * time.Second):
		t.Fatal("subscriber did not recover after COMMIT failure")
	}
}

func TestDeliveryGatewayHealth(t *testing.T) {
	a := service(t)
	m := packetFixture(t, "gateway_health")
	at := now() - 2000
	for _, ts := range []int64{at, at, at + 1000} {
		m["reported_at"] = time.UnixMilli(ts).UTC().Format(time.RFC3339Nano)
		a.ingest(prefix+"/duo-s-01/diagnostics", []byte(encode(m)), func() {})
	}
	a.stopIngestion()
	a.write(context.Background(), make(chan struct{}), a.db.batch)
	checkCommitted(t, a, 2)
	if a.duplicates.Load() != 1 {
		t.Fatal("only identical timer snapshots should coalesce")
	}
}
