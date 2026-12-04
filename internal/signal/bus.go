package signal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gocloud.dev/pubsub"
	_ "gocloud.dev/pubsub/mempubsub" // mem:// topics and subscriptions
)

// Filter picks the signals a subscriber takes. The zero Filter takes every
// signal.
type Filter struct {
	// Sources, when set, are the only sources taken.
	Sources []Source
	// Connection, when set, is the only connection taken: a signal without
	// one (intercom, studio, board) never matches.
	Connection string
}

// Match reports whether f takes s.
func (f Filter) Match(s Signal) bool {
	if len(f.Sources) > 0 && !slices.Contains(f.Sources, s.Source) {
		return false
	}
	return f.Connection == "" || f.Connection == s.Connection
}

// Bus carries signals from the writers that publish them to the consumers
// that subscribe (signal-hub.adoc#the-bus).
type Bus interface {
	// Publish sends s to every subscriber whose filter matches it. It never
	// blocks or fails the writer: a signal it can't send is logged and
	// dropped.
	Publish(s Signal)
	// Subscribe returns the signals f matches, and a cancel that stops them
	// and closes the channel. Cancel is idempotent. A subscriber that falls
	// behind misses signals rather than slowing the others, so a consumer
	// should drain its channel promptly, for example through Coalesce.
	Subscribe(f Filter) (<-chan Signal, func())
}

// Buffers: the writers' queue to the topic, and each subscriber's channel.
const (
	publishQueue  = 256
	subscriberBuf = 64
)

// PubSub is the Bus over a gocloud.dev/pubsub topic and one subscription to
// it: Publish sends to the topic, and what the subscription receives goes to
// the subscribers. Open it with Open.
type PubSub struct {
	topic *pubsub.Topic
	sub   *pubsub.Subscription
	log   *slog.Logger
	queue chan Signal

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// closed is read without mu, so a consumer that publishes while a
	// delivery blocks on its own channel (deliver) never waits on it.
	closed atomic.Bool

	mu   sync.Mutex
	subs map[int]*subscriber
	next int
}

type subscriber struct {
	f  Filter
	ch chan Signal
	// mu guards closing ch against deliver, which waits on ch without
	// holding the bus's lock; closed is set once ch is closed.
	mu     sync.Mutex
	closed bool
}

// close closes the subscriber's channel once, after any deliver waiting on it.
func (sub *subscriber) close() {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
}

var _ Bus = (*PubSub)(nil)

// Open opens the bus on the topic and subscription at the given
// gocloud.dev/pubsub URLs. The in-memory bus is a mem:// topic and a
// subscription to it at the same URL, such as mem://signals: a mem:// topic
// lives for the process, so a name is opened once. Close it when done.
func Open(ctx context.Context, topicURL, subscriptionURL string, log *slog.Logger) (*PubSub, error) {
	if log == nil {
		log = slog.Default()
	}
	topic, err := pubsub.OpenTopic(ctx, topicURL)
	if err != nil {
		return nil, fmt.Errorf("signal: open topic: %w", err)
	}
	sub, err := pubsub.OpenSubscription(ctx, subscriptionURL)
	if err != nil {
		_ = topic.Shutdown(ctx)
		return nil, fmt.Errorf("signal: open subscription: %w", err)
	}
	run, cancel := context.WithCancel(context.Background())
	b := &PubSub{
		topic:  topic,
		sub:    sub,
		log:    log,
		queue:  make(chan Signal, publishQueue),
		cancel: cancel,
		subs:   map[int]*subscriber{},
	}
	b.wg.Add(2)
	go b.send(run)
	go b.receive(run)
	return b, nil
}

// Publish implements Bus.
func (b *PubSub) Publish(s Signal) {
	if err := s.Validate(); err != nil {
		b.log.Warn("signal: not published", "id", s.ID, "source", s.Source, "err", err)
		return
	}
	if b.closed.Load() {
		return
	}
	select {
	case b.queue <- s:
	default:
		b.log.Warn("signal: dropped, publish queue full", "id", s.ID, "source", s.Source)
	}
}

// send moves the publish queue to the topic.
func (b *PubSub) send(ctx context.Context) {
	defer b.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-b.queue:
			body, err := Encode(s)
			if err != nil {
				b.log.Warn("signal: not published", "id", s.ID, "source", s.Source, "err", err)
				continue
			}
			err = b.topic.Send(ctx, &pubsub.Message{Body: body, Metadata: s.Attributes()})
			if err != nil && ctx.Err() == nil {
				b.log.Warn("signal: publish failed", "id", s.ID, "source", s.Source, "err", err)
			}
		}
	}
}

// receive hands what the subscription receives to the subscribers, and
// acknowledges each message once they have it. A message that isn't a
// signal this Jam knows is acknowledged and dropped.
func (b *PubSub) receive(ctx context.Context) {
	defer b.wg.Done()
	for {
		m, err := b.sub.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.log.Warn("signal: receive failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		s, err := Decode(m.Body)
		if err != nil {
			if !errors.Is(err, ErrUnknownVersion) {
				b.log.Debug("signal: dropped", "err", err)
			}
			m.Ack()
			continue
		}
		b.dispatch(s)
		m.Ack()
	}
}

func (b *PubSub) dispatch(s Signal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, sub := range b.subs {
		if !sub.f.Match(s) {
			continue
		}
		select {
		case sub.ch <- s:
		default:
			b.log.Debug("signal: subscriber behind, dropped", "id", s.ID, "source", s.Source)
		}
	}
}

// deliver hands s to every subscriber whose filter matches it, waiting up to
// wait for one that is behind, and reports whether every one took it: a
// signal read from a durable subscription is acknowledged only then
// (signal-hub.adoc#delivery).
func (b *PubSub) deliver(ctx context.Context, s Signal, wait time.Duration) bool {
	// Wait for a subscriber that is behind outside the bus's lock, so this
	// Jam's own signals, Subscribe and cancel never wait on it.
	b.mu.Lock()
	var subs []*subscriber
	for _, sub := range b.subs {
		if sub.f.Match(s) {
			subs = append(subs, sub)
		}
	}
	b.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for _, sub := range subs {
		if !sub.take(ctx, s, timer.C) {
			return false
		}
	}
	return true
}

// take hands s to sub, waiting until timeout or ctx ends. A subscriber that
// has been cancelled takes nothing and doesn't hold the signal back.
func (sub *subscriber) take(ctx context.Context, s Signal, timeout <-chan time.Time) bool {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.closed {
		return true
	}
	select {
	case sub.ch <- s:
		return true
	case <-timeout:
	case <-ctx.Done():
	}
	return false
}

// Subscribe implements Bus. After Close, the channel is already closed.
func (b *PubSub) Subscribe(f Filter) (<-chan Signal, func()) {
	ch := make(chan Signal, subscriberBuf)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		close(ch)
		return ch, func() {}
	}
	id := b.next
	b.next++
	b.subs[id] = &subscriber{f: f, ch: ch}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			sub, ok := b.subs[id]
			delete(b.subs, id)
			b.mu.Unlock()
			if ok {
				sub.close()
			}
		})
	}
}

// Close stops the bus: it drops what is still queued, shuts the topic and
// subscription down, and closes every subscriber's channel. It is
// idempotent.
func (b *PubSub) Close() error {
	b.mu.Lock()
	if b.closed.Load() {
		b.mu.Unlock()
		return nil
	}
	b.closed.Store(true)
	b.mu.Unlock()

	b.cancel()
	b.wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := errors.Join(b.sub.Shutdown(ctx), b.topic.Shutdown(ctx))

	b.mu.Lock()
	defer b.mu.Unlock()
	for id, sub := range b.subs {
		delete(b.subs, id)
		sub.close()
	}
	return err
}
