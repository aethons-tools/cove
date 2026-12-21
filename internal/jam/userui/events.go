package userui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/notify"
	"github.com/aethons-tools/cove/internal/signal"
)

// Option configures Handler.
type Option func(*handler)

// WithSignals enables GET /app/user/events, the live-push stream, from the
// signal hub's bus (signal-hub.md#what-consumes-a-signal): each `intercom` signal (the
// log grew) and each `unit` signal (a unit of work changed) is sent as a
// payload-free `changed` event, each `studio` signal
// (what a session's status card shows changed) as `presence`, under the same
// throttle as a status change, and each `board` signal as `board` with the
// board's id, to a viewer who may read it. The app refetches what it shows
// through the API. Each `books` signal (an import changed a project's
// books) is sent as a payload-free `books`, to the project's members.
// Without a source the stream
// answers 204 and the app polls.
func WithSignals(bus signal.Bus) Option {
	return func(h *handler) { h.signals = bus }
}

// WithNotify streams the viewer's own notifications (hub) on GET
// /app/user/events as `event: notify`, and turns on push focus without Web Push.
func WithNotify(hub *notify.Hub) Option {
	return func(h *handler) { h.notify = hub }
}

// keepAlive is how often an idle stream sends an SSE comment, so proxies and
// browsers don't time the connection out.
const keepAlive = 25 * time.Second

// presenceGap is the least time between two `presence` events on one stream:
// a busy session can change status several times a second, and each event
// makes the app refetch its strip. A change inside the gap is sent when the
// gap ends, so the last status always arrives.
const presenceGap = 250 * time.Millisecond

// boardAccessTTL is how long a stream trusts its check that the viewer may
// read a board before checking again.
const boardAccessTTL = 30 * time.Second

// events streams `changed` (the log grew, a unit of work changed, or the
// participant's own scope did) and `presence` (a session status,
// or what its status card shows, changed) to the participant until they disconnect. No message content or
// status crosses this stream — only that something changed; the app refetches
// through the API, which checks access again. The one exception is `notify`:
// the viewer's own notification, with its title and body, sent to nobody else.
func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.signals == nil && h.presence == nil && h.notify == nil {
		w.WriteHeader(http.StatusNoContent) // EventSource stops retrying; the page polls
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var presence <-chan struct{} // nil channels never fire
	if h.presence != nil {
		ch, cancel := h.presence.Subscribe()
		defer cancel()
		presence = ch
	}
	var signals <-chan signal.Signal
	if h.signals != nil {
		ch, cancel := h.signals.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceIntercom, signal.SourceStudio, signal.SourceBoard, signal.SourceUnit, signal.SourceBooks}})
		defer cancel()
		signals = ch
	}
	mine, cancelMine := h.userChanges.subscribe(p.UserID)
	defer cancelMine()
	var notes <-chan notify.Event
	if h.notify != nil {
		ch, cancel := h.notify.Subscribe(p.UserID)
		defer cancel()
		notes = ch
	}
	type access struct {
		ok bool
		at time.Time
	}
	readable := map[ident.ID]access{}
	mayRead := func(id ident.ID) bool {
		if h.d.Boards == nil {
			return false
		}
		if a, hit := readable[id]; hit && time.Since(a.at) < boardAccessTTL {
			return a.ok
		}
		_, _, ok := h.d.Boards.CanRead(p.UserID, id)
		readable[id] = access{ok, time.Now()}
		return ok
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	var lastPresence time.Time
	var held <-chan time.Time // fires when a held-back presence may be sent
	sendPresence := func() {
		_, _ = fmt.Fprint(w, "event: presence\ndata: 1\n\n")
		lastPresence, held = time.Now(), nil
	}
	// presenceDue: a `presence` may go now; if not, one is held for the gap's end.
	presenceDue := func() bool {
		if wait := presenceGap - time.Since(lastPresence); wait > 0 {
			if held == nil {
				held = time.After(wait)
			}
			return false
		}
		return true
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case s, ok := <-signals:
			if !ok { // the bus closed: serve is stopping
				return
			}
			// A burst coalesces: one `changed`, one `presence`, and one
			// `board` per board.
			b := burstOf(s, signals)
			if b.changed {
				// An event needs a data line to be dispatched by EventSource.
				_, _ = fmt.Fprint(w, "event: changed\ndata: 1\n\n")
			}
			if b.presence && presenceDue() {
				sendPresence()
			}
			if slices.ContainsFunc(b.books, func(id string) bool {
				proj, ok := h.d.Store.GetProject(id)
				return ok && slices.Contains(p.Projects, proj.Name)
			}) {
				_, _ = fmt.Fprint(w, "event: books\ndata: 1\n\n")
			}
			for _, id := range b.boards {
				// Only boards this viewer may read (checked at most every
				// boardAccessTTL per board, not on every stroke); the editor
				// refetches by seq.
				if mayRead(id) {
					_, _ = fmt.Fprintf(w, "event: board\ndata: %s\n\n", id)
				}
			}
		case <-mine:
			_, _ = fmt.Fprint(w, "event: changed\ndata: 1\n\n")
		case <-presence:
			if !presenceDue() {
				continue
			}
			sendPresence()
		case <-held:
			sendPresence()
		case ev := <-notes:
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: notify\ndata: %s\n\n", b)
		case <-tick.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
		}
		fl.Flush()
	}
}

// burst is what a burst of signals asks the stream to send.
type burst struct {
	changed, presence bool
	boards            []ident.ID
	books             []string // the projects, by id, whose books changed
}

// burstOf folds first and every signal already waiting on more into one
// burst.
func burstOf(first signal.Signal, more <-chan signal.Signal) burst {
	var b burst
	add := func(s signal.Signal) {
		switch {
		case s.Intercom != nil, s.Unit != nil:
			b.changed = true
		case s.Studio != nil:
			b.presence = true
		case s.Books != nil:
			if !slices.Contains(b.books, s.Books.Project) {
				b.books = append(b.books, s.Books.Project)
			}
		case s.Board != nil:
			if id := ident.ID(s.Board.Board); !slices.Contains(b.boards, id) {
				b.boards = append(b.boards, id)
			}
		}
	}
	add(first)
	for {
		select {
		case s, ok := <-more:
			if !ok {
				return b
			}
			add(s)
		default:
			return b
		}
	}
}
