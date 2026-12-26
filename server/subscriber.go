package main

import (
	"context"
	"log"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// The callback belongs to exactly one Paho connection. Empty samples
// preserve the order of terminal rejections and disconnect after overload.
type delivery struct {
	sample
	ack func()
}

func (a *app) stopIngestion() {
	a.gate.Lock()
	defer a.gate.Unlock()
	a.stopped = true
	close(a.queue)
}

// Never block Paho's ordered router on storage, queue space or disconnect.
func (a *app) ingest(topic string, b []byte, ack func()) bool {
	a.gate.RLock()
	defer a.gate.RUnlock()
	if a.stopped {
		return false
	}
	a.received.Add(1)
	var d delivery
	d.ack = ack
	if len(b) > 32768 {
		a.rejected.Add(1)
	} else {
		s, err := decode(a.prefix, topic, b, now())
		switch err {
		case nil:
			d.sample = s
		case missingSource:
			a.missingSources.Add(1)
			a.malformed.Add(1)
		case invalidSource:
			a.invalidSources.Add(1)
			a.malformed.Add(1)
		case unsupported:
			a.unsupported.Add(1)
		case mismatch:
			a.mismatch.Add(1)
		default:
			if s.invalidStamp && (s.kind == "MOT" || s.kind == "ENV") {
				a.timing.record(timingInput{streamKey{s.node, s.kind}, timingPoint{seen: s.seen, invalid: true, gateway: s.gateway != ""}})
			}
			a.malformed.Add(1)
		}
	}
	if d.kind == "" && ack == nil {
		return true
	}
	select {
	case a.queue <- d:
		return true
	default:
		if ack == nil {
			a.rejected.Add(1)
			return true
		}
		a.backpressure.Add(1)
		return false
	}
}

// Retry the same ordered batch. A storage error, including an uncertain
// commit outcome, is never evidence that the payload was invalid.
func (a *app) commitDeliveries(ctx context.Context, batch []sample, save func([]sample) (counts, error)) bool {
	delay := 100 * time.Millisecond
	for {
		c, err := save(batch)
		if err == nil {
			committed := now()
			for _, input := range c.timing {
				input.point.commit = committed - input.point.seen
				a.timing.record(input)
			}
			a.retrying.Store(false)
			a.stored.Add(c.stored)
			a.duplicates.Add(c.duplicates)
			a.conflicts.Add(c.conflicts)
			a.expired.Add(c.expired)
			return true
		}
		a.failures.Add(1)
		a.retrying.Store(true)
		log.Printf("SQLite batch failed, withholding PUBACK: %v", err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
			delay = min(5*time.Second, 2*delay)
		}
	}
}

func (a *app) write(ctx context.Context, done chan struct{}, save func([]sample) (counts, error)) {
	defer close(done)
	cleanup := time.NewTicker(10 * time.Second)
	defer cleanup.Stop()
	flush := time.NewTicker(250 * time.Millisecond)
	defer flush.Stop()
	const limit = 64
	batch := make([]sample, 0, limit)
	acks := make([]func(), 0, limit)
	motionPending := false
	commit := func() bool {
		if len(batch) > 0 && !a.commitDeliveries(ctx, batch, save) {
			return false
		}
		// Includes committed duplicate, quarantine and expiry decisions.
		for _, ack := range acks {
			ack()
		}
		clear(batch)
		clear(acks)
		batch = batch[:0]
		acks = acks[:0]
		motionPending = false
		return true
	}
	for {
		select {
		case d, ok := <-a.queue:
			if !ok {
				commit()
				return
			}
			if d.kind != "" {
				batch = append(batch, d.sample)
				if d.kind == "MOT" && !motionPending {
					_, n := a.inventory.find(d.node)
					motionPending = n.Role == "stationary"
				}
			}
			if d.ack != nil {
				acks = append(acks, d.ack)
			}
			// The 250 ms flush and the 1 Hz evaluator can tick together.
			// Publish a drained burst containing monitored motion promptly
			// so a received sample needn't wait out another evaluation.
			if len(batch) == 0 || len(batch) == limit || len(acks) == limit || (motionPending && len(a.queue) == 0) {
				if !commit() {
					return
				}
			}
		case <-flush.C:
			if !commit() {
				return
			}
		case <-cleanup.C:
			if a.db.prune(now()) != nil {
				a.failures.Add(1)
			}
		}
	}
}

func completed(ctx context.Context, t mqtt.Token, timeout time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(timeout):
		return false
	case <-t.Done():
		return t.Error() == nil
	}
}

func (a *app) subscribe(ctx context.Context, opts mqtt.ClientOptions, topics map[string]byte) bool {
	session, disconnect := context.WithCancel(ctx)
	overflow := make(chan struct{})
	// A resumed broker can deliver queued PUBLISH immediately after CONNACK,
	// before Connect returns or SUBSCRIBE has completed.
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
		select {
		case <-session.Done():
			return
		case <-overflow:
			// Never acknowledge past the first unadmitted delivery.
			if m.Qos() == 0 {
				a.rejected.Add(1)
			}
			return
		default:
		}
		var ack func()
		if m.Qos() > 0 {
			ack = func() {
				if session.Err() == nil {
					m.Ack()
				}
			}
		}
		if !a.ingest(m.Topic(), m.Payload(), ack) {
			close(overflow) // ordered router, one sender
		}
	})
	opts.SetConnectionLostHandler(func(mqtt.Client, error) { disconnect() })
	client := mqtt.NewClient(&opts)
	defer client.Disconnect(250)
	defer disconnect()
	connect := client.Connect()
	if !completed(session, connect, 7*time.Second) {
		return false
	}
	a.resumed.Store(connect.(*mqtt.ConnectToken).SessionPresent())
	// A session can exist even if a previous process died before SUBACK.
	sub := client.SubscribeMultiple(topics, nil)
	if !completed(session, sub, 5*time.Second) || !granted(sub, len(topics)) {
		return false
	}
	a.online.Store(true)
	select {
	case <-session.Done():
	case <-overflow:
		// Let the writer ACK the admitted prefix before reconnecting. Without
		// this, a large in-flight window can replay the same prefix forever.
		// Bound the drain if SQLite is unavailable. The broker owns the rest.
		timer := time.AfterFunc(2*time.Second, disconnect)
		select {
		case <-session.Done():
		case a.queue <- delivery{ack: disconnect}:
			<-session.Done()
		}
		timer.Stop()
	}
	a.online.Store(false)
	return true
}

func (a *app) broker(ctx context.Context, opts *mqtt.ClientOptions) {
	topics := map[string]byte{}
	for _, suffix := range []string{"meta", "status", "diagnostics", "telemetry/+"} {
		topics[a.prefix+"/+/"+suffix] = 1
	}
	opts.SetAutoReconnect(false).SetCleanSession(false).SetOrderMatters(true).SetAutoAckDisabled(true).
		SetConnectTimeout(5 * time.Second).SetWriteTimeout(5 * time.Second).SetProtocolVersion(4)
	delay := time.Second
	for ctx.Err() == nil {
		if a.subscribe(ctx, *opts, topics) {
			delay = time.Second
		}
		if ctx.Err() != nil {
			return
		}
		a.connectErrors.Add(1)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if !a.retrying.Load() && len(a.queue) <= cap(a.queue)/2 {
				break
			}
		}
		delay = min(60*time.Second, delay*2)
	}
}

func granted(token mqtt.Token, n int) bool {
	result := token.(*mqtt.SubscribeToken).Result()
	for _, q := range result {
		if q != 1 {
			return false
		}
	}
	return len(result) == n
}
