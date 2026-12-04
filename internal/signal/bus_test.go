package signal

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

var memTopics atomic.Int64

// openMem opens an in-memory bus on a topic of its own.
func openMem(t *testing.T) *PubSub {
	t.Helper()
	url := fmt.Sprintf("mem://signal-test-%d", memTopics.Add(1))
	b, err := Open(context.Background(), url, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func recv(t *testing.T, ch <-chan Signal) Signal {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
		return Signal{}
	}
}

func boardSignal(id string) Signal {
	return Signal{V: 1, ID: id, At: time.Unix(0, 0).UTC(), Source: SourceBoard, Board: &Board{Board: "brd_1"}}
}

func TestBusFansOutToTwoSubscribers(t *testing.T) {
	b := openMem(t)
	a, cancelA := b.Subscribe(Filter{})
	defer cancelA()
	c, cancelC := b.Subscribe(Filter{Sources: []Source{SourceGitHub}})
	defer cancelC()

	b.Publish(prSignal())
	if got := recv(t, a); got.ID != "github:3f1c" || got.GitHub.Number != 812 {
		t.Errorf("first subscriber got %+v", got)
	}
	if got := recv(t, c); got.ID != "github:3f1c" {
		t.Errorf("second subscriber got %+v", got)
	}
}

func TestBusFilters(t *testing.T) {
	b := openMem(t)
	gh, cancel := b.Subscribe(Filter{Sources: []Source{SourceGitHub}, Connection: "gh-other"})
	defer cancel()
	all, cancelAll := b.Subscribe(Filter{})
	defer cancelAll()

	b.Publish(prSignal())         // gh-acme: not gh-other
	b.Publish(boardSignal("b:1")) // not github
	other := prSignal()
	other.ID, other.Connection = "github:2", "gh-other"
	b.Publish(other)

	for range 3 {
		recv(t, all)
	}
	if got := recv(t, gh); got.ID != "github:2" {
		t.Errorf("filtered subscriber got %s, want github:2", got.ID)
	}
	select {
	case s := <-gh:
		t.Errorf("filtered subscriber also got %s", s.ID)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBusCancelIsIdempotent(t *testing.T) {
	b := openMem(t)
	ch, cancel := b.Subscribe(Filter{})
	cancel()
	cancel()
	if _, ok := <-ch; ok {
		t.Error("channel still open after cancel")
	}
	b.Publish(boardSignal("b:1")) // no subscriber left: no panic
}

func TestBusDropsInvalidPublish(t *testing.T) {
	b := openMem(t)
	ch, cancel := b.Subscribe(Filter{})
	defer cancel()
	bad := boardSignal("b:bad")
	bad.Board = nil
	b.Publish(bad)
	b.Publish(boardSignal("b:good"))
	if got := recv(t, ch); got.ID != "b:good" {
		t.Errorf("got %s, want b:good", got.ID)
	}
}

func TestBusClose(t *testing.T) {
	b := openMem(t)
	ch, cancel := b.Subscribe(Filter{})
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-ch; ok {
		t.Error("channel open after Close")
	}
	cancel()
	b.Publish(boardSignal("b:1")) // never blocks or panics
	late, _ := b.Subscribe(Filter{})
	if _, ok := <-late; ok {
		t.Error("Subscribe after Close returned an open channel")
	}
	if err := b.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
}

func TestPublishNeverBlocks(t *testing.T) {
	b := openMem(t)
	_, cancel := b.Subscribe(Filter{}) // never read
	defer cancel()
	done := make(chan struct{})
	go func() {
		for i := range 10 * (publishQueue + subscriberBuf) {
			b.Publish(boardSignal(fmt.Sprintf("b:%d", i)))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish blocked")
	}
}

// A delivery waiting on a subscriber that is behind holds up neither this
// Jam's own signals nor Subscribe and cancel.
func TestDeliverWaitsOutsideTheBusLock(t *testing.T) {
	b := openMem(t)
	_, cancelBehind := b.Subscribe(Filter{Sources: []Source{SourceGitHub}})
	defer cancelBehind()
	for range subscriberBuf {
		b.dispatch(prSignal())
	}
	done := make(chan bool)
	go func() { done <- b.deliver(context.Background(), prSignal(), 2*time.Second) }()
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	ch, cancel := b.Subscribe(Filter{Sources: []Source{SourceBoard}})
	b.Publish(boardSignal("board:1"))
	recv(t, ch)
	cancel()
	if d := time.Since(start); d > time.Second {
		t.Errorf("own signal and Subscribe waited %v on the delivery", d)
	}
	if <-done {
		t.Error("delivered to a subscriber that never took it")
	}
}
