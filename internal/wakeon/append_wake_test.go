package wakeon

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// syncWaker is a Waker safe to read while Run calls it.
type syncWaker struct {
	mu   sync.Mutex
	woke []string
}

func (w *syncWaker) Wake(a string, _ ...jam.WakeReason) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.woke = append(w.woke, a)
}

func (w *syncWaker) woken(a string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(w.woke, a)
}

// An append to the channel log publishes an intercom signal on the bus, and
// the engine, subscribed with KickOn, wakes the waiting session it reaches
// without waiting for the poll.
func TestAppendSignalWakesWaitingSession(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(st, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice, _ := st.LookupName(ident.User, "alice")
	tracker, err := st.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	inst := jam.Instance{
		ActorID: "a1", Project: "acme", Unit: "ACME-1",
		Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		WaitingSince: time.Now(), WaitSeq: 0,
	}
	if err := st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	bus := signaltest.Bus(t)
	mem := intercom.NewMemLog(nil)
	lg := intercom.NewNotifier(mem, bus, nil)
	ic := jam.NewIntercom(st, func(ident.ID) (ident.ID, bool) { return tracker.ID, true }, lg, nil, nil)
	if err := ic.SetUp(inst); err != nil {
		t.Fatal(err)
	}
	ticket, _ := ic.TicketChannelOf(inst)

	wake := &syncWaker{}
	e := New(&fakeReg{insts: []jam.Instance{inst}}, wake, &fakeReaper{}, &fakeIdler{}, jam.SessionInbox{Log: mem},
		Config{PollInterval: time.Hour, MaxWait: time.Hour, WarmTimeout: 10 * time.Minute}, nil)
	e.kickDelay = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.KickOn(ctx, bus)
	go e.Run(ctx)
	time.Sleep(20 * time.Millisecond) // the first tick: nothing to wake yet
	if wake.woken("a1") {
		t.Fatal("woken before the reply")
	}

	h := jam.NewParticipantSendHandler(st, ic, nil)
	r := httptest.NewRequest("POST", "/me/send", strings.NewReader(`{"to":"`+string(ticket.ID)+`","body":"go ahead"}`))
	r = jam.WithParticipant(r, jam.Participant{UserID: alice, Projects: []string{"acme"}, Name: "alice"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("send status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	waitFor(t, func() bool { return wake.woken("a1") }, "the reply's signal to wake the session")
}
