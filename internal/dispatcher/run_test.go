package dispatcher

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
)

// pollCounter is a Tracker with no ready tickets that counts its polls.
type pollCounter struct {
	mu    sync.Mutex
	polls int
}

func (p *pollCounter) ListReady(context.Context) ([]scheduler.Issue, error) {
	p.mu.Lock()
	p.polls++
	p.mu.Unlock()
	return nil, nil
}
func (*pollCounter) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }
func (*pollCounter) Transition(context.Context, string, scheduler.Role) error      { return nil }
func (*pollCounter) PostComment(context.Context, string, string) error             { return nil }

func (p *pollCounter) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.polls
}

func TestRunPollsEachIntervalInUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &pollCounter{}
		var mu sync.Mutex
		interval := time.Minute
		d := New(tr, &fakeRaiser{}, &fakeRegistry{}, &fakeAdmitter{}, Config{PollInterval: time.Minute, Interval: func() time.Duration {
			mu.Lock()
			defer mu.Unlock()
			return interval
		}}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.Run(ctx)
		synctest.Wait()
		if n := tr.count(); n != 1 {
			t.Fatalf("polls at start = %d, want 1", n)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := tr.count(); n != 2 {
			t.Fatalf("polls after a minute = %d, want 2", n)
		}
		mu.Lock()
		interval = 10 * time.Minute // the backstop: webhooks are healthy
		mu.Unlock()
		time.Sleep(time.Minute) // the wait armed before the switch
		synctest.Wait()
		time.Sleep(9 * time.Minute)
		synctest.Wait()
		if n := tr.count(); n != 3 {
			t.Fatalf("polls 9m into the backstop = %d, want 3", n)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := tr.count(); n != 4 {
			t.Fatalf("polls after the backstop = %d, want 4", n)
		}
	})
}

func TestKickPollsNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &pollCounter{}
		d := New(tr, &fakeRaiser{}, &fakeRegistry{}, &fakeAdmitter{}, Config{PollInterval: time.Hour}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.Run(ctx)
		synctest.Wait()
		d.Kick()
		synctest.Wait()
		if n := tr.count(); n != 2 {
			t.Fatalf("polls after a kick = %d, want 2", n)
		}
		// A kick resets the wait: the next poll is an interval after it.
		time.Sleep(59 * time.Minute)
		synctest.Wait()
		if n := tr.count(); n != 2 {
			t.Fatalf("polls 59m after the kick = %d, want 2", n)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := tr.count(); n != 3 {
			t.Fatalf("polls an hour after the kick = %d, want 3", n)
		}
	})
}
