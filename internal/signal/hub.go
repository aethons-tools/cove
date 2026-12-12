package signal

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"gocloud.dev/gcp"
	"gocloud.dev/pubsub"
	"gocloud.dev/pubsub/gcppubsub"
	"golang.org/x/oauth2/google"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// LocalOrigin is the origin of a signal a Jam with no hub publishes
// (signal-format.md#the-envelope).
const LocalOrigin = "local"

// FailingFor is how long the hub fails before it is down: consumers of
// webhook signals fall back to their backstops, and serve raises the
// signal-hub:bus condition (signal-hub.md#health).
const FailingFor = time.Minute

// Hub tuning: how long one publish to Pub/Sub may take, how long a signal
// read from the subscription waits for a subscriber that is behind before
// it is left for redelivery, and the receive loop's backoff after an error.
const (
	sendTimeout = 30 * time.Second
	takeWait    = 5 * time.Second
	minBackoff  = time.Second
	maxBackoff  = 30 * time.Second
)

// pubsubScope is the only OAuth scope a hub's credential is used for.
const pubsubScope = "https://www.googleapis.com/auth/pubsub"

var (
	topicPathRE        = regexp.MustCompile(`^projects/[^/]+/topics/[^/]+$`)
	subscriptionPathRE = regexp.MustCompile(`^projects/[^/]+/subscriptions/[^/]+$`)
)

// HubConfig is runtime.signal-hub (signal-hub.md#config-runtimesignal-hub). The zero value is
// the in-memory bus.
type HubConfig struct {
	// Topic and Subscription are gcppubsub:// URLs, both or neither.
	Topic        string
	Subscription string
	// Key is a Google service account key (JSON), resolved on the host and
	// never logged. Nil: Application Default Credentials.
	Key []byte
	// Conn, when set, is used instead of dialing Google: the pstest fake in
	// tests. PUBSUB_EMULATOR_HOST also skips the dial, for the emulator.
	Conn *grpc.ClientConn
	// Now is the health clock (nil: time.Now).
	Now func() time.Time
}

// Validate checks the topic and subscription: both or neither, each a
// gcppubsub:// URL of the full form.
func (c HubConfig) Validate() error {
	if (c.Topic == "") != (c.Subscription == "") {
		return errors.New("set topic and subscription")
	}
	if c.Topic == "" {
		return nil
	}
	if _, err := hubPath(c.Topic, topicPathRE, "topic", "projects/<project>/topics/<topic>"); err != nil {
		return err
	}
	_, err := hubPath(c.Subscription, subscriptionPathRE, "subscription", "projects/<project>/subscriptions/<subscription>")
	return err
}

// Origin is the origin of the signals this Jam publishes: the subscription's
// last segment, or LocalOrigin with no hub.
func (c HubConfig) Origin() string {
	if c.Subscription == "" {
		return LocalOrigin
	}
	return path.Base(c.Subscription)
}

// hubPath is u's Pub/Sub resource path, checked against re.
func hubPath(u string, re *regexp.Regexp, what, form string) (string, error) {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "gcppubsub" || p.RawQuery != "" {
		return "", fmt.Errorf("%s %q is not a gcppubsub://%s URL", what, u, form)
	}
	rp := path.Join(p.Host, p.Path)
	if !re.MatchString(rp) {
		return "", fmt.Errorf("%s %q is not a gcppubsub://%s URL", what, u, form)
	}
	return rp, nil
}

// BusState is what Jam's status shows for the bus.
type BusState string

const (
	BusMemory  BusState = "memory"
	BusHealthy BusState = "healthy"
	BusFailing BusState = "failing"
)

// BusStatus is the bus's health (signal-hub.md#health).
type BusStatus struct {
	State BusState `json:"state"`
	// Error is the last error while failing.
	Error string `json:"error,omitempty"`
	// Since is when it started failing.
	Since *time.Time `json:"since,omitempty"`
}

// Down reports whether the bus has been failing for longer than FailingFor
// at now.
func (s BusStatus) Down(now time.Time) bool {
	return s.State == BusFailing && s.Since != nil && now.Sub(*s.Since) > FailingFor
}

// Hub is the bus serve runs (signal-hub.md#the-bus): the in-memory bus,
// plus, with a Google Cloud hub, a Pub/Sub topic every publish also goes to
// and this Jam's subscription, whose signals reach the same subscribers.
// Open it with OpenHub.
type Hub struct {
	local  *PubSub
	origin string
	log    *slog.Logger
	now    func() time.Time

	// The Pub/Sub half; nil topic: memory only.
	topic *pubsub.Topic
	sub   *pubsub.Subscription // owned by the receive loop once it runs
	// openSub opens the subscription again: a gocloud subscription keeps
	// a receive error that isn't retryable (NotFound, PermissionDenied)
	// for good, so the receive loop reopens it after one.
	openSub func() (*pubsub.Subscription, error)
	conn    *grpc.ClientConn // owned: closed by Close
	queue   chan Signal
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	closed  atomic.Bool
	healthy health
	// takeWait is how long a signal read from the subscription waits for a
	// subscriber that is behind, in nanoseconds (tests shorten it).
	takeWait atomic.Int64
}

var _ Bus = (*Hub)(nil)

// localHubs names each hub's in-memory topic: a mem:// topic lives for the
// process, so each hub opens one of its own.
var localHubs atomic.Int64

// OpenHub opens the bus cfg describes. It resolves the credential (cfg.Key,
// or Application Default Credentials) and fails if it can't; it never logs
// the key. Close it when done.
func OpenHub(ctx context.Context, cfg HubConfig, log *slog.Logger) (*Hub, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("signal: %w", err)
	}
	if log == nil {
		log = slog.Default()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	mem := fmt.Sprintf("mem://signal-hub-%d", localHubs.Add(1))
	local, err := Open(ctx, mem, mem, log)
	if err != nil {
		return nil, err
	}
	h := &Hub{local: local, origin: cfg.Origin(), log: log, now: now}
	h.takeWait.Store(int64(takeWait))
	if cfg.Topic == "" {
		return h, nil
	}
	if err := h.openPubSub(ctx, cfg); err != nil {
		_ = local.Close()
		return nil, err
	}
	run, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.queue = make(chan Signal, publishQueue)
	h.wg.Add(2)
	go h.send(run)
	go h.receive(run)
	return h, nil
}

// openPubSub opens the topic and the subscription over cfg.Conn, the
// emulator, or a connection to Google with cfg's credential.
func (h *Hub) openPubSub(ctx context.Context, cfg HubConfig) error {
	conn := cfg.Conn
	if conn == nil {
		var err error
		if conn, err = dialPubSub(ctx, cfg.Key); err != nil {
			return err
		}
		h.conn = conn
	}
	fail := func(err error) error {
		if h.conn != nil {
			_ = h.conn.Close()
		}
		return err
	}
	topicPath, _ := hubPath(cfg.Topic, topicPathRE, "topic", "")
	subPath, _ := hubPath(cfg.Subscription, subscriptionPathRE, "subscription", "")
	pc, err := gcppubsub.PublisherClient(ctx, conn)
	if err != nil {
		return fail(fmt.Errorf("signal: pubsub publisher: %w", err))
	}
	sc, err := gcppubsub.SubscriberClient(ctx, conn)
	if err != nil {
		return fail(fmt.Errorf("signal: pubsub subscriber: %w", err))
	}
	if h.topic, err = gcppubsub.OpenTopicByPath(pc, topicPath, nil); err != nil {
		return fail(fmt.Errorf("signal: open topic: %w", err))
	}
	h.openSub = func() (*pubsub.Subscription, error) {
		return gcppubsub.OpenSubscriptionByPath(sc, subPath, nil)
	}
	if h.sub, err = h.openSub(); err != nil {
		_ = h.topic.Shutdown(ctx)
		return fail(fmt.Errorf("signal: open subscription: %w", err))
	}
	return nil
}

// dialPubSub connects to the emulator when PUBSUB_EMULATOR_HOST is set, and
// otherwise to Google with key (nil: Application Default Credentials).
// Errors never carry the key.
func dialPubSub(ctx context.Context, key []byte) (*grpc.ClientConn, error) {
	if e := os.Getenv("PUBSUB_EMULATOR_HOST"); e != "" {
		conn, err := grpc.NewClient(e, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return nil, fmt.Errorf("signal: dial the Pub/Sub emulator: %w", err)
		}
		return conn, nil
	}
	var creds *google.Credentials
	var err error
	if key != nil {
		if !isServiceAccountKey(key) {
			return nil, errors.New("signal: cred is not a Google service account key")
		}
		creds, err = google.CredentialsFromJSONWithType(ctx, key, google.ServiceAccount, pubsubScope)
		if err != nil {
			return nil, errors.New("signal: cred is not a Google service account key")
		}
	} else {
		creds, err = google.FindDefaultCredentials(ctx, pubsubScope)
		if err != nil {
			return nil, fmt.Errorf("signal: no Application Default Credentials (set runtime.signal-hub.cred): %w", err)
		}
	}
	conn, _, err := gcppubsub.Dial(ctx, gcp.CredentialsTokenSource(creds))
	if err != nil {
		return nil, fmt.Errorf("signal: dial Pub/Sub: %w", err)
	}
	return conn, nil
}

// isServiceAccountKey reports whether key is a service account key whose
// private key parses, so a bad key refuses serve at start rather than at the
// first token exchange.
func isServiceAccountKey(key []byte) bool {
	c, err := google.JWTConfigFromJSON(key, pubsubScope)
	if err != nil || c.Email == "" {
		return false
	}
	block, _ := pem.Decode(c.PrivateKey)
	if block == nil {
		return false
	}
	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return true
	}
	_, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	return err == nil
}

// Origin is the origin this Jam's signals carry.
func (h *Hub) Origin() string { return h.origin }

// Publish implements Bus: s, with this Jam's origin, reaches the local
// subscribers at once, and with a Google Cloud hub also goes to Pub/Sub.
// It never blocks or fails the writer.
func (h *Hub) Publish(s Signal) {
	s.Origin = h.origin
	h.local.Publish(s)
	if h.topic == nil || h.closed.Load() || s.Validate() != nil {
		return // Validate: local.Publish has logged it
	}
	select {
	case h.queue <- s:
	default:
		h.log.Warn("signal: not sent to the hub, queue full", "id", s.ID, "source", s.Source)
	}
}

// Subscribe implements Bus.
func (h *Hub) Subscribe(f Filter) (<-chan Signal, func()) { return h.local.Subscribe(f) }

// Status is the bus's health: memory, or the Google Cloud hub's.
func (h *Hub) Status() BusStatus {
	if h.topic == nil {
		return BusStatus{State: BusMemory}
	}
	return h.healthy.status()
}

// send moves the queue to the topic.
func (h *Hub) send(ctx context.Context) {
	defer h.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-h.queue:
			body, err := Encode(s)
			if err != nil {
				h.log.Warn("signal: not sent to the hub", "id", s.ID, "source", s.Source, "err", err)
				continue
			}
			sctx, cancel := context.WithTimeout(ctx, sendTimeout)
			err = h.topic.Send(sctx, &pubsub.Message{Body: body, Metadata: s.Attributes()})
			cancel()
			switch {
			case err == nil:
				h.healthy.published()
			case ctx.Err() == nil:
				h.log.Warn("signal: publish to the hub failed", "id", s.ID, "source", s.Source, "err", err)
				h.healthy.fail(h.now(), fmt.Errorf("publish: %w", err))
			}
		}
	}
}

// reopen replaces the subscription after a receive error, so the loop
// recovers once the fault is fixed. If it can't, the old one is kept and the
// next receive fails again.
func (h *Hub) reopen(ctx context.Context) {
	sub, err := h.openSub()
	if err != nil {
		h.log.Warn("signal: reopen the hub's subscription failed", "err", err)
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = h.sub.Shutdown(sctx) // it holds only the error
	h.sub = sub
}

// receive hands what the subscription receives to the local subscribers. It
// acknowledges a signal once every subscriber has taken it, and drops,
// unread, one this Jam published itself or one that isn't a signal it
// knows; a signal a subscriber didn't take in time is left for redelivery.
func (h *Hub) receive(ctx context.Context) {
	defer h.wg.Done()
	backoff := minBackoff
	for {
		m, err := h.sub.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			h.log.Warn("signal: receive from the hub failed", "err", err)
			h.healthy.fail(h.now(), fmt.Errorf("receive: %w", err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, maxBackoff)
			h.reopen(ctx)
			continue
		}
		backoff = minBackoff
		h.healthy.received()
		s, err := Decode(m.Body)
		if err != nil {
			if !errors.Is(err, ErrUnknownVersion) {
				h.log.Debug("signal: dropped from the hub", "err", err)
			}
			m.Ack()
			continue
		}
		if s.Origin == h.origin {
			m.Ack()
			continue
		}
		if h.local.deliver(ctx, s, time.Duration(h.takeWait.Load())) {
			m.Ack()
		} else if m.Nackable() {
			m.Nack()
		}
	}
}

// Close stops the bus: the Pub/Sub half (dropping what is still queued), then
// the in-memory bus, which closes every subscriber's channel. It is
// idempotent.
func (h *Hub) Close() error {
	if h.closed.Swap(true) {
		return nil
	}
	var errs []error
	if h.topic != nil {
		h.cancel()
		h.wg.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		errs = append(errs, h.sub.Shutdown(ctx), h.topic.Shutdown(ctx))
		if h.conn != nil {
			errs = append(errs, h.conn.Close())
		}
	}
	errs = append(errs, h.local.Close())
	return errors.Join(errs...)
}

// health is a Google Cloud hub's state: failing from its first error until
// both a publish and a receive have succeeded since.
type health struct {
	mu      sync.Mutex
	failing bool
	since   time.Time
	lastErr string
	sent    bool // a publish succeeded since the last error
	got     bool // a receive succeeded since the last error
}

func (h *health) fail(now time.Time, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.failing {
		h.failing, h.since = true, now
	}
	h.lastErr = err.Error()
	h.sent, h.got = false, false
}

func (h *health) published() { h.ok(func() { h.sent = true }) }

func (h *health) received() { h.ok(func() { h.got = true }) }

func (h *health) ok(mark func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.failing {
		return
	}
	mark()
	if h.sent && h.got {
		h.failing, h.lastErr = false, ""
	}
}

func (h *health) status() BusStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.failing {
		return BusStatus{State: BusHealthy}
	}
	since := h.since
	return BusStatus{State: BusFailing, Error: h.lastErr, Since: &since}
}
