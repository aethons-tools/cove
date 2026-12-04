// Package signaltest helps tests publish and consume signals on the
// in-memory bus.
package signaltest

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

// Bus opens an in-memory bus of its own, closed when the test ends.
func Bus(t testing.TB) *signal.Hub {
	t.Helper()
	b, err := signal.OpenHub(context.Background(), signal.HubConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// Recv is the next signal on ch, failing the test after 5 s.
func Recv(t testing.TB, ch <-chan signal.Signal) signal.Signal {
	t.Helper()
	select {
	case s, ok := <-ch:
		if !ok {
			t.Fatal("signal channel closed")
		}
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
		return signal.Signal{}
	}
}

// None fails the test if ch delivers a signal within wait.
func None(t testing.TB, ch <-chan signal.Signal, wait time.Duration) {
	t.Helper()
	select {
	case s := <-ch:
		t.Fatalf("unexpected signal %+v", s)
	case <-time.After(wait):
	}
}
