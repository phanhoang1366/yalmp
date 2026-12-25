package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slopewatch/internal/calibration"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type stats struct {
	missingSources, invalidSources                                                                                        atomic.Int64
	received, stored, duplicates, conflicts, expired, malformed, unsupported, mismatch, rejected, failures, connectErrors atomic.Int64
	online                                                                                                                atomic.Bool
	start                                                                                                                 time.Time
}
type app struct {
	admin     adminAccess
	inventory inventory
	scoring   saiProfile
	warnings  *warningService
	assessMu  sync.Mutex
	envCache  map[string]*envSeries
	profiles  calibration.Catalog
	locations mapSettings
	intervals map[string]cadence
	db        *store
	stats
	prefix  string
	queue   chan sample
	gate    sync.RWMutex
	stopped bool
}

func (a *app) ingest(topic string, b []byte) {
	a.gate.RLock()
	defer a.gate.RUnlock()
	a.received.Add(1)
	if a.stopped || len(b) > 32768 {
		a.rejected.Add(1)
		return
	}
	s, e := decode(a.prefix, topic, b, now())
	switch e {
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
	case nil:
		select {
		case a.queue <- s:
		default:
			a.rejected.Add(1)
		}
	default:
		a.malformed.Add(1)
	}
}
func (a *app) write(done chan struct{}) {
	defer close(done)
	cleanup := time.NewTicker(10 * time.Second)
	defer cleanup.Stop()
	flush := time.NewTicker(250 * time.Millisecond)
	defer flush.Stop()
	batch := make([]sample, 0, 64)
	commit := func() {
		if len(batch) == 0 {
			return
		}
		c, e := a.db.batch(batch)
		if e != nil {
			a.failures.Add(1)
			a.rejected.Add(int64(len(batch)))
			log.Print("SQLite batch failed")
		} else {
			a.stored.Add(c.stored)
			a.duplicates.Add(c.duplicates)
			a.conflicts.Add(c.conflicts)
			a.expired.Add(c.expired)
		}
		batch = batch[:0]
	}
	for {
		select {
		case s, ok := <-a.queue:
			if !ok {
				commit()
				return
			}
			batch = append(batch, s)
			if len(batch) == cap(batch) {
				commit()
			}
		case <-flush.C:
			commit()
		case <-cleanup.C:
			if a.db.prune(now()) != nil {
				a.failures.Add(1)
			}
		}
	}
}
func (a *app) broker(ctx context.Context, opts *mqtt.ClientOptions) {
	topics := map[string]byte{}
	for _, suffix := range []string{"meta", "status", "diagnostics", "telemetry/+"} {
		topics[a.prefix+"/+/"+suffix] = 1
	}
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) { a.ingest(m.Topic(), m.Payload()) })
	opts.SetAutoReconnect(false).SetCleanSession(true).SetConnectTimeout(5 * time.Second).SetWriteTimeout(5 * time.Second).SetProtocolVersion(4)
	delay := time.Second
	for ctx.Err() == nil {
		lost := make(chan struct{}, 1)
		opts.SetConnectionLostHandler(func(mqtt.Client, error) { lost <- struct{}{} })
		client := mqtt.NewClient(opts)
		token := client.Connect()
		if token.WaitTimeout(7*time.Second) && token.Error() == nil {
			token = client.SubscribeMultiple(topics, nil)
			if token.WaitTimeout(5*time.Second) && token.Error() == nil && granted(token, len(topics)) {
				delay = time.Second
				a.online.Store(true)
				select {
				case <-ctx.Done():
				case <-lost:
				}
				a.online.Store(false)
			}
		}
		client.Disconnect(250)
		if ctx.Err() != nil {
			return
		}
		a.connectErrors.Add(1)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(60*time.Second, delay*2)
	}
}
func granted(token mqtt.Token, n int) bool {
	result := token.(*mqtt.SubscribeToken).Result()
	for _, q := range result {
		if q == 128 {
			return false
		}
	}
	return len(result) == n
}
func env(k, fallback string) string {
	if s := os.Getenv("SW_" + k); s != "" {
		return s
	}
	return fallback
}
func options() *mqtt.ClientOptions {
	addr := env("BROKER", "ssl://localhost:8883")
	u, e := url.Parse(addr)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "ssl" && u.Scheme != "tcp" {
		log.Fatal("invalid SW_BROKER")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if path := env("CA", ""); path != "" {
		pem, e := os.ReadFile(path)
		cfg.RootCAs = x509.NewCertPool()
		if e != nil || !cfg.RootCAs.AppendCertsFromPEM(pem) {
			log.Fatal("invalid SW_CA")
		}
	}
	return mqtt.NewClientOptions().AddBroker(addr).SetTLSConfig(cfg).SetClientID(env("CLIENT_ID", "slopewatch-history")).SetUsername(env("USER", "")).SetPassword(env("PASSWORD", ""))
}
func main() {
	days, e := strconv.Atoi(env("DAYS", "30"))
	if e != nil || days < 1 || days > 3650 {
		log.Fatal("invalid SW_DAYS")
	}
	prefix := env("PREFIX", "slopewatch/v1/nodes")
	if strings.ContainsAny(prefix, "+#") || strings.HasSuffix(prefix, "/") {
		log.Fatal("invalid SW_PREFIX")
	}
	db, e := openStore(env("DB", "slopewatch.db"), days)
	if e != nil {
		log.Fatal(e)
	}
	defer db.close()
	a := &app{db: db, prefix: prefix, queue: make(chan sample, 512), stats: stats{start: time.Now()}}
	a.inventory, e = loadSites(env("SITES", ""))
	if e != nil {
		log.Fatalf("SW_SITES: %v", e)
	}
	if len(os.Args) > 1 {
		command := a.baselineCommand
		if os.Args[1] == "maintenance" {
			command = a.maintenanceCommand
		}
		result, err := command(os.Args[1:], now())
		if err != nil {
			log.Fatal(err)
		}
		if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
			log.Fatal(err)
		}
		return
	}
	a.admin, e = readAdmin()
	if e != nil {
		log.Fatal(e)
	}
	opts := options()
	a.scoring, e = loadSAI(env("SAI_PROFILE", ""))
	if e != nil {
		log.Fatalf("SW_SAI_PROFILE: %v", e)
	}
	policy, e := loadWarning(env("WARNING_PROFILE", ""), a.scoring)
	if e != nil {
		log.Fatalf("SW_WARNING_PROFILE: %v", e)
	}
	a.profiles, e = calibration.Load(env("CALIBRATION", ""))
	if e != nil {
		log.Fatalf("SW_CALIBRATION: %v", e)
	}
	if json.Unmarshal([]byte(env("INTERVALS", "{}")), &a.intervals) != nil {
		log.Fatal("invalid SW_INTERVALS")
	}
	for node, c := range a.intervals {
		if !nodeID.MatchString(node) || c.Env < 0 || c.Env > 86400 || c.Health < 0 || c.Health > 86400 || c.Position != nil && (*c.Position < 0 || *c.Position > 86400) {
			log.Fatal("invalid SW_INTERVALS")
		}
	}
	a.locations, e = readMaps()
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: env("LISTEN", "127.0.0.1:8080"), Handler: a.handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	listener, e := net.Listen("tcp", srv.Addr)
	if e != nil {
		log.Fatal(e)
	}
	done := make(chan struct{})
	if env("SITES", "") != "" {
		if e = a.reconcile(now()); e != nil {
			log.Fatal(e)
		}
	}
	if e = a.initWarnings(ctx, policy); e != nil {
		log.Fatalf("load shadow state: %v", e)
	}
	warningsDone := make(chan struct{})
	go a.runWarnings(ctx, warningsDone)
	go a.write(done)
	disconnected := make(chan struct{})
	go func() { defer close(disconnected); a.broker(ctx, opts) }()
	go func() {
		if e := srv.Serve(listener); e != http.ErrServerClosed {
			log.Print(e)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
	<-disconnected
	<-warningsDone
	a.gate.Lock()
	a.stopped = true
	close(a.queue)
	a.gate.Unlock()
	<-done
}
