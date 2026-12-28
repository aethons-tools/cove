package userui

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/notify"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// eventsServer serves h with the participant injected, as the /app/user gate would.
func eventsServer(t *testing.T, h http.Handler, p jam.Participant) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, jam.WithParticipant(r, p))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// readUntil scans the SSE body for a line equal to want, failing on timeout.
func readUntil(t *testing.T, sc *bufio.Scanner, want string) {
	t.Helper()
	found := make(chan bool, 1)
	go func() {
		for sc.Scan() {
			if sc.Text() == want {
				found <- true
				return
			}
		}
		found <- false
	}()
	select {
	case ok := <-found:
		if !ok {
			t.Fatalf("stream ended before %q", want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}

// An append to the channel log publishes an intercom signal on the bus,
// which refreshes an open stream with `changed`.
func TestEventsStreamsChangedOnEachAppend(t *testing.T) {
	e, p := fixture()
	bus := signaltest.Bus(t)
	lg := intercom.NewNotifier(e.lg, bus, nil)
	srv := eventsServer(t, Handler(e.Deps, nil, WithSignals(bus)), p)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("events = %d %q, want 200 text/event-stream", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	appendHi := func() {
		t.Helper()
		if _, err := lg.Append(intercom.Squawk{Channel: e.room.ID, From: p.UserID, Body: "hi"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	appendHi()
	readUntil(t, sc, "event: changed")
	appendHi()
	readUntil(t, sc, "event: changed")
}

// A burst of signals coalesces: one `changed`, one `presence`, one `board`
// per board.
func TestBurstOfCoalesces(t *testing.T) {
	sig := func(id string, s signal.Signal) signal.Signal {
		s.V, s.ID = signal.Version, id
		return s
	}
	more := make(chan signal.Signal, 8)
	more <- sig("i2", signal.Signal{Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "c"}})
	more <- sig("b1", signal.Signal{Source: signal.SourceBoard, Board: &signal.Board{Board: "brd_1"}})
	more <- sig("b2", signal.Signal{Source: signal.SourceBoard, Board: &signal.Board{Board: "brd_1"}})
	more <- sig("b3", signal.Signal{Source: signal.SourceBoard, Board: &signal.Board{Board: "brd_2"}})
	b := burstOf(sig("i1", signal.Signal{Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "c"}}), more)
	if !b.changed || b.presence || len(b.boards) != 2 || b.boards[0] != "brd_1" || b.boards[1] != "brd_2" {
		t.Fatalf("burst = %+v", b)
	}
	if len(more) != 0 {
		t.Fatal("the burst should drain what was waiting")
	}
}

// An append to a unit's stream publishes a unit signal, which refreshes an
// open stream with `changed` (signal-hub.md#what-consumes-a-signal).
func TestEventsStreamsChangedOnAUnitAppend(t *testing.T) {
	e, p := fixture()
	bus := signaltest.Bus(t)
	units := jam.NewMemUnitStore(bus, nil)
	srv := eventsServer(t, Handler(e.Deps, nil, WithSignals(bus)), p)
	req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	readUntil(t, sc, "retry: 3000")
	if _, err := units.CreateRef(t.Context(), e.room.ProjectID, &jam.UnitRef{Connection: "con_lin", Key: "AET-1"}, false); err != nil {
		t.Fatal(err)
	}
	readUntil(t, sc, "event: changed")
}

// A unit signal (a unit of work changed) is a `changed`, as a log append is.
func TestBurstOfUnitIsChanged(t *testing.T) {
	s := signal.Signal{V: signal.Version, ID: "u1", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: "wrk_1", Projects: []string{"prj_1"}, Kind: "unit.reported", Seq: 3}}
	if b := burstOf(s, make(chan signal.Signal)); !b.changed || b.presence || len(b.boards) != 0 {
		t.Fatalf("burst = %+v, want changed", b)
	}
}

// A books signal (an import changed a project's books) is a `books`.
func TestBurstOfBooks(t *testing.T) {
	s := signal.Signal{V: signal.Version, ID: "k1", Source: signal.SourceBooks, Books: &signal.Books{Project: "prj_1", Commit: "abc"}}
	if b := burstOf(s, make(chan signal.Signal)); !slices.Equal(b.books, []string{"prj_1"}) || b.changed || b.presence {
		t.Fatalf("burst = %+v, want books", b)
	}
}

func TestEventsWithoutChangeSourceIs204(t *testing.T) {
	// 204 tells EventSource to stop reconnecting; the page falls back to polling.
	e, p := fixture()
	srv := eventsServer(t, Handler(e.Deps, nil), p)
	resp, err := http.Get(srv.URL + "/app/user/events")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("events without a change source = %d, want 204", resp.StatusCode)
	}
}

func TestEventsRequiresParticipant(t *testing.T) {
	e, _ := fixture()
	h := Handler(e.Deps, nil, WithSignals(signaltest.Bus(t)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/app/user/events", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("events without a participant = %d, want 403", rec.Code)
	}
}

func openStream(t *testing.T, url string) (*bufio.Scanner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events = %d, want 200", resp.StatusCode)
	}
	return bufio.NewScanner(resp.Body), cancel
}

func waitSubscribers(t *testing.T, hub *notify.Hub, u jam.Participant, want int) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if hub.Subscribers(u.UserID) == want {
			return
		}
	}
	t.Fatalf("subscribers = %d, want %d", hub.Subscribers(u.UserID), want)
}

func TestEventsStreamsNotifyToItsRecipient(t *testing.T) {
	e, p := fixture()
	hub := notify.NewHub(nil)
	srv := eventsServer(t, Handler(e.Deps, nil, WithNotify(hub)), p)
	sc, _ := openStream(t, srv.URL)
	waitSubscribers(t, hub, p, 1)
	ev := notify.Event{Payload: push.Payload{Title: "bob · eng", Body: "hi", Channel: engID, ID: "sq1", Unread: 2, Kind: "messages"}, Session: "ses_01j9q3ffffffffffffffffffff"}
	hub.Publish(p.UserID, ev)
	readUntil(t, sc, "event: notify")
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), "data: ") {
		t.Fatalf("no data line: %q", sc.Text())
	}
	var got notify.Event
	if err := json.Unmarshal([]byte(strings.TrimPrefix(sc.Text(), "data: ")), &got); err != nil || got != ev {
		t.Fatalf("data = %q (%v), want %+v", sc.Text(), err, ev)
	}
}

func TestEventsNotifyNeverReachesAnotherUser(t *testing.T) {
	e, alice := fixture()
	bob := jam.Participant{Issuer: "https://idp", Subject: "sub-bob", UserID: "usr_bob", Projects: alice.Projects, Name: "bob"}
	hub := notify.NewHub(nil)
	h := Handler(e.Deps, nil, WithNotify(hub)) // no change source: only notify frames
	srvA := eventsServer(t, h, alice)
	srvB := eventsServer(t, h, bob)
	scA, _ := openStream(t, srvA.URL)
	scB, _ := openStream(t, srvB.URL)
	waitSubscribers(t, hub, alice, 1)
	waitSubscribers(t, hub, bob, 1)
	hub.Publish(bob.UserID, notify.Event{Payload: push.Payload{Title: "secret", ID: "bobs"}})
	hub.Publish(alice.UserID, notify.Event{Payload: push.Payload{Title: "sentinel", ID: "sentinel"}})
	// A leak would be queued on alice's stream before her own sentinel.
	if got := readNotifyData(t, scA); !strings.Contains(got, `"sentinel"`) || strings.Contains(got, "secret") {
		t.Fatalf("alice's first notify = %q, want her sentinel", got)
	}
	if got := readNotifyData(t, scB); !strings.Contains(got, "secret") {
		t.Fatalf("bob's first notify = %q, want his event", got)
	}
}

// readNotifyData returns the data line of the next notify frame, failing
// after 2 s.
func readNotifyData(t *testing.T, sc *bufio.Scanner) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		inNotify := false
		for sc.Scan() {
			if inNotify && strings.HasPrefix(sc.Text(), "data: ") {
				got <- sc.Text()
				return
			}
			inNotify = sc.Text() == "event: notify"
		}
		got <- ""
	}()
	select {
	case line := <-got:
		if line == "" {
			t.Fatal("stream ended before a notify frame")
		}
		return line
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a notify frame")
		return ""
	}
}

func TestEventsWithOnlyNotifyIsAStream(t *testing.T) {
	e, p := fixture()
	srv := eventsServer(t, Handler(e.Deps, nil, WithNotify(notify.NewHub(nil))), p)
	resp, err := http.Get(srv.URL + "/app/user/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("events = %d %q, want 200 text/event-stream", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestEventsNotifyUnsubscribesOnDisconnect(t *testing.T) {
	e, p := fixture()
	hub := notify.NewHub(nil)
	srv := eventsServer(t, Handler(e.Deps, nil, WithNotify(hub)), p)
	_, cancel := openStream(t, srv.URL)
	waitSubscribers(t, hub, p, 1)
	cancel()
	waitSubscribers(t, hub, p, 0)
}

// An instance change a status card shows (mission, phase, focus…) publishes
// a studio signal, pushed as `presence`, so the rail and header refetch
// without waiting for the poll.
func TestEventsStreamsFocusChangeAsPresence(t *testing.T) {
	e, p := fixture()
	bus := signaltest.Bus(t)
	st := jam.NewInstanceChanges(jam.NewMemStore(), bus)
	inst := jam.Instance{ActorID: "ses_01j9q3ffffffffffffffffffff", Phase: jam.PhaseLive, Activity: jam.ActivityRunning}
	if err := st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	srv := eventsServer(t, Handler(e.Deps, nil, WithSignals(bus)), p)
	sc, _ := openStream(t, srv.URL)
	inst.Focus = "reviewing the PR"
	if err := st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	readUntil(t, sc, "event: presence")
}
