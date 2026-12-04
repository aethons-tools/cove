package signal

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/pubsub/apiv1/pubsubpb"
	"cloud.google.com/go/pubsub/pstest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func TestHubConfigValidate(t *testing.T) {
	const (
		topic = "gcppubsub://projects/acme-jam/topics/jam-signals"
		sub   = "gcppubsub://projects/acme-jam/subscriptions/jam-main"
	)
	for _, tc := range []struct {
		name, topic, sub, want string
	}{
		{"neither", "", "", ""},
		{"both", topic, sub, ""},
		{"topic only", topic, "", "set topic and subscription"},
		{"subscription only", "", sub, "set topic and subscription"},
		{"other scheme", "mem://signals", sub, "is not a gcppubsub://"},
		{"short form", "gcppubsub://acme-jam/jam-signals", sub, "is not a gcppubsub://"},
		{"subscription as topic", sub, sub, "topic"},
		{"topic as subscription", topic, topic, "subscription"},
		{"query", topic + "?max_send_batch_size=1", sub, "is not a gcppubsub://"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := HubConfig{Topic: tc.topic, Subscription: tc.sub}.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Validate = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestHubConfigOrigin(t *testing.T) {
	if got := (HubConfig{}).Origin(); got != LocalOrigin {
		t.Errorf("no hub: origin %q", got)
	}
	c := HubConfig{Topic: "gcppubsub://projects/p/topics/t", Subscription: "gcppubsub://projects/p/subscriptions/jam-main"}
	if got := c.Origin(); got != "jam-main" {
		t.Errorf("origin %q, want jam-main", got)
	}
}

func TestHubWithoutPubSubIsMemory(t *testing.T) {
	h, err := OpenHub(context.Background(), HubConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ch, cancel := h.Subscribe(Filter{})
	defer cancel()
	h.Publish(boardSignal("board:1"))
	if got := recv(t, ch); got.ID != "board:1" || got.Origin != LocalOrigin {
		t.Errorf("got %+v", got)
	}
	if st := h.Status(); st.State != BusMemory {
		t.Errorf("status %+v, want memory", st)
	}
}

func TestOpenHubRefusesABadKey(t *testing.T) {
	t.Setenv("PUBSUB_EMULATOR_HOST", "")
	_, err := OpenHub(context.Background(), HubConfig{
		Topic:        "gcppubsub://projects/p/topics/t",
		Subscription: "gcppubsub://projects/p/subscriptions/s",
		Key:          []byte(`{"type":"service_account","private_key":"SECRET-KEY-MATERIAL"}`),
	}, nil)
	if err == nil {
		t.Fatal("opened with a bad key")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error carries the key: %v", err)
	}
}

func TestIsServiceAccountKey(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	good, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "jam-main@acme-jam.iam.gserviceaccount.com",
		"private_key": pemKey, "token_uri": "https://oauth2.googleapis.com/token",
	})
	if !isServiceAccountKey(good) {
		t.Error("a service account key refused")
	}
	for _, bad := range []string{
		``, `not json`, `{"type":"authorized_user"}`,
		`{"type":"service_account","client_email":"a@b","private_key":"SECRET"}`,
	} {
		if isServiceAccountKey([]byte(bad)) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// fakeHub is a pstest server with the topic and a subscription, and a hub
// on them.
type fakeHub struct {
	srv   *pstest.Server
	conn  *grpc.ClientConn
	topic string // the topic's path
	sub   string // the subscription's path
	now   *fakeClock
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

var fakeSubs atomic.Int64

func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()
	srv := pstest.NewServer()
	t.Cleanup(func() { _ = srv.Close() })
	conn, err := grpc.NewClient(srv.Addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f := &fakeHub{
		srv:   srv,
		conn:  conn,
		topic: "projects/acme-jam/topics/jam-signals",
		sub:   fmt.Sprintf("projects/acme-jam/subscriptions/jam-%d", fakeSubs.Add(1)),
		now:   &fakeClock{t: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)},
	}
	ctx := context.Background()
	if _, err := srv.GServer.CreateTopic(ctx, &pubsubpb.Topic{Name: f.topic}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GServer.CreateSubscription(ctx, &pubsubpb.Subscription{Name: f.sub, Topic: f.topic, AckDeadlineSeconds: 10}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakeHub) open(t *testing.T) *Hub {
	t.Helper()
	h, err := OpenHub(context.Background(), HubConfig{
		Topic:        "gcppubsub://" + f.topic,
		Subscription: "gcppubsub://" + f.sub,
		Conn:         f.conn,
		Now:          f.now.Now,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

// publishForeign publishes s to the topic as another Jam (or the receiver)
// would, and returns the message's id.
func (f *fakeHub) publishForeign(t *testing.T, s Signal) string {
	t.Helper()
	body, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	return f.srv.Publish(f.topic, body, s.Attributes())
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func noSignal(t *testing.T, ch <-chan Signal, within time.Duration) {
	t.Helper()
	select {
	case s := <-ch:
		t.Fatalf("unexpected signal %+v", s)
	case <-time.After(within):
	}
}

func TestHubPublishDeliversLocallyAndToPubSub(t *testing.T) {
	f := newFakeHub(t)
	h := f.open(t)
	ch, cancel := h.Subscribe(Filter{})
	defer cancel()

	h.Publish(boardSignal("board:1"))
	got := recv(t, ch)
	if got.ID != "board:1" || got.Origin != h.Origin() || !strings.HasPrefix(f.sub, "projects/acme-jam/subscriptions/") || h.Origin() != f.sub[strings.LastIndex(f.sub, "/")+1:] {
		t.Errorf("local subscriber got %+v (origin %q)", got, h.Origin())
	}
	eventually(t, "the publish on Pub/Sub", func() bool { return len(f.srv.Messages()) == 1 })
	m := f.srv.Messages()[0]
	s, err := Decode(m.Data)
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "board:1" || s.Origin != h.Origin() || m.Attributes["source"] != "board" {
		t.Errorf("Pub/Sub got %+v, attributes %v", s, m.Attributes)
	}
}

func TestHubDropsItsOwnSignalAndAcksIt(t *testing.T) {
	f := newFakeHub(t)
	h := f.open(t)
	ch, cancel := h.Subscribe(Filter{})
	defer cancel()

	h.Publish(boardSignal("board:1"))
	recv(t, ch) // in-process
	eventually(t, "own signal acknowledged", func() bool {
		ms := f.srv.Messages()
		return len(ms) == 1 && ms[0].Acks == 1
	})
	noSignal(t, ch, 100*time.Millisecond)
}

func TestHubDeliversAForeignSignal(t *testing.T) {
	f := newFakeHub(t)
	h := f.open(t)
	ch, cancel := h.Subscribe(Filter{Sources: []Source{SourceGitHub}})
	defer cancel()

	s := prSignal()
	s.Origin = "" // the receiver's
	id := f.publishForeign(t, s)
	if got := recv(t, ch); got.ID != s.ID || got.GitHub.Number != 812 {
		t.Errorf("got %+v", got)
	}
	eventually(t, "the signal acknowledged", func() bool { return f.srv.Message(id).Acks == 1 })

	other := boardSignal("board:other")
	other.Origin = "jam-other"
	all, cancelAll := h.Subscribe(Filter{})
	defer cancelAll()
	f.publishForeign(t, other)
	if got := recv(t, all); got.ID != "board:other" || got.Origin != "jam-other" {
		t.Errorf("another Jam's signal: got %+v", got)
	}
}

func TestHubAcksOnlyOnceEveryConsumerHasTakenIt(t *testing.T) {
	f := newFakeHub(t)
	h := f.open(t)
	h.takeWait.Store(int64(20 * time.Millisecond))
	ch, cancel := h.Subscribe(Filter{})
	defer cancel()
	// Fill the subscriber's buffer, so it is behind.
	for i := range subscriberBuf {
		h.local.dispatch(boardSignal(fmt.Sprintf("board:fill-%d", i)))
	}

	s := prSignal()
	s.Origin = ""
	id := f.publishForeign(t, s)
	eventually(t, "a delivery attempt", func() bool { return f.srv.Message(id).Deliveries >= 1 })
	time.Sleep(100 * time.Millisecond)
	if m := f.srv.Message(id); m.Acks != 0 {
		t.Fatalf("acknowledged before the subscriber took it: %+v", m)
	}

	// Drain: the redelivered signal reaches the subscriber, then is acked.
	for range subscriberBuf {
		<-ch
	}
	for {
		if got := recv(t, ch); got.ID == s.ID {
			break
		}
	}
	eventually(t, "the signal acknowledged", func() bool { return f.srv.Message(id).Acks >= 1 })
}

func TestHubHealth(t *testing.T) {
	f := newFakeHub(t)
	h := f.open(t)
	if st := h.Status(); st.State != BusHealthy {
		t.Fatalf("status %+v, want healthy", st)
	}

	// A failing publish: the writer carries on, the bus is failing.
	f.srv.SetAutoPublishResponse(false)
	f.srv.AddPublishResponse(nil, status.Error(codes.PermissionDenied, "permission denied on topic"))
	ch, cancel := h.Subscribe(Filter{})
	defer cancel()
	h.Publish(boardSignal("board:1"))
	recv(t, ch) // still delivered in-process
	eventually(t, "failing", func() bool { return h.Status().State == BusFailing })
	st := h.Status()
	if !strings.Contains(st.Error, "permission denied") || st.Since == nil || !st.Since.Equal(f.now.Now()) {
		t.Errorf("status %+v", st)
	}
	if st.Down(f.now.Now().Add(FailingFor)) {
		t.Error("down at exactly a minute")
	}
	if !st.Down(f.now.Now().Add(FailingFor + time.Second)) {
		t.Error("not down past a minute")
	}

	// Connections are unhealthy while the bus is down.
	hl := NewHealth(f.now.Now)
	hl.WatchBus(h.Status)
	hl.Observe(prSignal())
	if !hl.Healthy("gh-acme", time.Hour) {
		t.Error("connection unhealthy while the bus failed for under a minute")
	}
	f.now.Add(2 * time.Minute)
	if hl.Healthy("gh-acme", time.Hour) {
		t.Error("connection healthy while the bus is down")
	}

	// A publish and a receive succeed: healthy again.
	f.srv.SetAutoPublishResponse(true)
	h.Publish(boardSignal("board:2"))
	recv(t, ch)
	eventually(t, "healthy", func() bool { return h.Status().State == BusHealthy })
	if st := h.Status(); st.Error != "" || st.Since != nil {
		t.Errorf("healthy status %+v", st)
	}
	if !hl.Healthy("gh-acme", time.Hour) {
		t.Error("connection unhealthy once the bus recovered")
	}
}

func TestHubRecoversOnceTheSubscriptionIsBack(t *testing.T) {
	f := newFakeHub(t)
	ctx := context.Background()
	if _, err := f.srv.GServer.DeleteSubscription(ctx, &pubsubpb.DeleteSubscriptionRequest{Subscription: f.sub}); err != nil {
		t.Fatal(err)
	}
	h := f.open(t)
	eventually(t, "failing", func() bool { return h.Status().State == BusFailing })
	if st := h.Status(); !strings.Contains(st.Error, "receive") {
		t.Errorf("status %+v", st)
	}

	// The subscription comes back: a foreign signal is delivered, and a
	// publish and a receive make the bus healthy again.
	if _, err := f.srv.GServer.CreateSubscription(ctx, &pubsubpb.Subscription{Name: f.sub, Topic: f.topic, AckDeadlineSeconds: 10}); err != nil {
		t.Fatal(err)
	}
	ch, cancel := h.Subscribe(Filter{Sources: []Source{SourceGitHub}})
	defer cancel()
	s := prSignal()
	s.Origin = ""
	f.publishForeign(t, s)
	select { // the loop reopens after its backoff
	case got := <-ch:
		if got.ID != s.ID {
			t.Errorf("got %+v", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no signal once the subscription is back")
	}
	h.Publish(boardSignal("board:1"))
	eventually(t, "healthy", func() bool { return h.Status().State == BusHealthy })
}
