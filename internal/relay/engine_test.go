package relay

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

const (
	chOps   = ident.ID("chn_01j9q3aaaaaaaaaaaaaaaaaaaa")
	chOther = ident.ID("chn_01j9q3bbbbbbbbbbbbbbbbbbbb")
	ses     = ident.ID("ses_01j9q3aaaaaaaaaaaaaaaaaaaa")
	reader  = ident.ID("ses_01j9q3bbbbbbbbbbbbbbbbbbbb")
	alice   = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa")
)

func openLog(t *testing.T) *intercom.Log {
	t.Helper()
	return intercom.NewMemLog(nil)
}

func post(t *testing.T, lg intercom.Store, m intercom.Squawk) intercom.Squawk {
	t.Helper()
	if m.Channel == "" {
		m.Channel = chOps
	}
	if m.From == "" {
		m.From = ses
	}
	if m.Body == "" {
		m.Body = "hi"
	}
	got, err := lg.Append(m, nil)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	return got
}

func TestNewRebuildsSeenForItsService(t *testing.T) {
	lg := openLog(t)
	for _, id := range []string{"in:linear:c1", "in:linear:c2", "in:discord:c3", ""} {
		post(t, lg, intercom.Squawk{ID: id})
	}
	e := New(&fakeSurface{service: "linear"}, lg, &fakeMarkers{}, &fakeCursors{}, &fakeDirectory{}, Config{}, nil)
	if !e.seen["in:linear:c1"] || !e.seen["in:linear:c2"] || e.seen["in:discord:c3"] || len(e.seen) != 2 {
		t.Fatalf("seen = %v, want this Service's two inbound ids", e.seen)
	}
}

func TestRunEgressDisabledOnlyIngress(t *testing.T) {
	lg := openLog(t)
	post(t, lg, intercom.Squawk{})
	surf := &fakeSurface{service: "linear"}
	dir := &fakeDirectory{surfaces: map[ident.ID][]Delivery{chOps: {{Service: "linear", Address: "ACME-1"}}}}
	e := New(surf, lg, &fakeMarkers{}, &fakeCursors{}, dir, Config{EgressEnabled: false, EgressPoll: time.Millisecond, IngressPoll: time.Millisecond}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go e.Run(ctx)
	time.Sleep(30 * time.Millisecond) // a few ticks would fire if egress ran
	cancel()
	if surf.deliverCount() != 0 {
		t.Fatalf("EgressEnabled=false must not deliver; got %d", surf.deliverCount())
	}
}

func TestRunStopsOnContextCancel(t *testing.T) {
	e := New(&fakeSurface{service: "linear"}, openLog(t), &fakeMarkers{}, &fakeCursors{}, &fakeDirectory{}, Config{EgressPoll: time.Hour, IngressPoll: time.Hour}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}

func TestKickReadsIngressNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		surf := &fakeSurface{service: "linear"}
		dir := &fakeDirectory{projects: []string{"acme"}}
		e := New(surf, openLog(t), &fakeMarkers{}, &fakeCursors{}, dir, Config{IngressPoll: time.Hour}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go e.Run(ctx)
		synctest.Wait()
		e.Kick()
		synctest.Wait()
		if n := surf.pollCount(); n != 2 {
			t.Fatalf("ingress polls after a kick = %d, want 2", n)
		}
	})
}

func TestKickEgressDeliversNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		surf := &fakeSurface{service: "linear"}
		dir := &fakeDirectory{surfaces: map[ident.ID][]Delivery{chOps: {{Service: "linear", Address: "ACME-1"}}}}
		e := New(surf, openLog(t), &fakeMarkers{}, &fakeCursors{}, dir, Config{EgressEnabled: true, EgressPoll: time.Hour, IngressPoll: time.Hour}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go e.Run(ctx)
		synctest.Wait()
		post(t, e.lg, intercom.Squawk{})
		e.KickEgress()
		synctest.Wait()
		if n := surf.deliverCount(); n != 1 {
			t.Fatalf("deliveries after a kick = %d, want 1", n)
		}
	})
}

// IngressInterval sets the ingress poll's interval, asked after each read;
// a result <= 0 is IngressPoll.
func TestIngressFollowsIngressInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		surf := &fakeSurface{service: "linear"}
		dir := &fakeDirectory{projects: []string{"acme"}}
		every := 10 * time.Minute // a healthy connection's backstop
		e := New(surf, openLog(t), &fakeMarkers{}, &fakeCursors{}, dir, Config{IngressPoll: 15 * time.Second,
			IngressInterval: func() time.Duration { return every }}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go e.Run(ctx)
		synctest.Wait()
		time.Sleep(10*time.Minute - time.Second)
		synctest.Wait()
		if n := surf.pollCount(); n != 1 {
			t.Fatalf("polls before the backstop = %d, want the first only", n)
		}
		e.Kick() // a signal reads at once, and the backstop runs from there
		synctest.Wait()
		every = 0 // the connection's signals stop being healthy
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if n := surf.pollCount(); n != 3 {
			t.Fatalf("polls a backstop after the kick = %d, want 3", n)
		}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if n := surf.pollCount(); n != 4 {
			t.Fatalf("polls once unhealthy = %d, want every IngressPoll", n)
		}
	})
}

// A read that failed, appended short, or that a rate limit kept quiet is
// retried at IngressPoll, not an IngressInterval later: a kick it lost
// isn't lost for a backstop. The next good read goes back to the interval.
func TestIngressShortAfterAFailedOrLimitedRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		short func(*backoffSurface, *fakeDirectory) // makes the first read fall short
		clear func(*backoffSurface, *fakeDirectory) // undoes it, before the retry
	}{
		{"failed read",
			func(s *backoffSurface, _ *fakeDirectory) { s.pollErr = context.DeadlineExceeded },
			func(s *backoffSurface, _ *fakeDirectory) { s.mu.Lock(); s.pollErr = nil; s.mu.Unlock() }},
		{"short append",
			func(s *backoffSurface, d *fakeDirectory) {
				s.events = []Event{{ForeignID: "c1", Body: "hi"}} // an event that routes, so the failing append runs
				d.route = map[string]Routed{"c1": {Channel: chOps, From: alice}}
				d.postErr = true
			},
			func(_ *backoffSurface, d *fakeDirectory) { d.postErr = false }}, // the engine is parked on its timer
		{"rate limit",
			func(s *backoffSurface, _ *fakeDirectory) { s.until = time.Now().Add(10 * time.Second) },
			func(*backoffSurface, *fakeDirectory) {}}, // ends before the retry
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				surf := &backoffSurface{fakeSurface: fakeSurface{service: "linear"}}
				lg := openLog(t)
				dir := &fakeDirectory{projects: []string{"acme"}, lg: lg}
				tc.short(surf, dir)
				e := New(surf, lg, &fakeMarkers{}, &fakeCursors{}, dir, Config{IngressPoll: 15 * time.Second,
					IngressInterval: func() time.Duration { return 10 * time.Minute }}, nil)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go e.Run(ctx)
				synctest.Wait()
				tc.clear(surf, dir)
				time.Sleep(15 * time.Second)
				synctest.Wait()
				if n := surf.pollCount(); n != 2 {
					t.Fatalf("polls 15 s after the short read = %d, want a retry at IngressPoll", n)
				}
				time.Sleep(10*time.Minute - time.Second)
				synctest.Wait()
				if n := surf.pollCount(); n != 2 {
					t.Fatalf("polls after a good read = %d, want none before the interval", n)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if n := surf.pollCount(); n != 3 {
					t.Fatalf("polls at the interval = %d, want 3", n)
				}
			})
		})
	}
}
