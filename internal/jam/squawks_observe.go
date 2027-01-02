package jam

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/jam/sessionview"
)

// The observe endpoints (the architecture book's session-observe.md):
// a session whose role has scope.observe reads other sessions, read-only —
// the listing, a session's activity, its streams and their events, and its
// timeline. Every
// route is a GET; nothing here writes to the intercom or the session store.

// Observe limits.
const (
	observeWindow = 24 * time.Hour // sessions' default window
	// A session's activity pages as the session view's does.
	observeActivityDefault = 50
	observeActivityMax     = 500
	observeEventsDefault   = 500
	observeEventsMax       = 2000
	// observeScanMax bounds the events one filtered page reads.
	observeScanMax = 20000
)

// SetObserve turns on the observe routes over the session-event store; nil
// (no store) answers them 503.
func (h *SquawksHandler) SetObserve(events sessionevents.Store) {
	h.events = events
	h.totals = nil
	if events != nil {
		h.totals = sessionevents.NewTotalsCache(events)
	}
}

// ObservedTotals are a session's totals (sessionevents.Totals): over its
// lifetime, or over the listing's window.
type ObservedTotals struct {
	Turns        uint32  `json:"turns"`
	Episodes     uint32  `json:"episodes"`
	ToolCalls    int     `json:"tool_calls"`
	Errors       int     `json:"errors"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// ObservedSession is one GET /squawks/observe/sessions entry.
type ObservedSession struct {
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	Kind     string         `json:"kind"`
	Project  string         `json:"project"`
	Role     string         `json:"role"`
	Unit     string         `json:"unit,omitempty"`
	Owner    string         `json:"owner,omitempty"`
	RaisedAt time.Time      `json:"raised_at"`
	FirstAt  time.Time      `json:"first_at"`
	LastAt   time.Time      `json:"last_at"`
	Live     bool           `json:"live"`
	Totals   ObservedTotals `json:"totals"`
	// WindowTotals are over the events observed in the listing's window.
	WindowTotals ObservedTotals `json:"window_totals"`
}

type observedSessions struct {
	Sessions []ObservedSession `json:"sessions"`
}

// ObservedStream is one of a session's streams.
type ObservedStream struct {
	StreamID string    `json:"stream_id"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
	LastSeq  uint64    `json:"last_seq"`
	Events   int       `json:"events"`
}

type observedStreams struct {
	Streams []ObservedStream `json:"streams"`
}

// observedEvents is a page of one stream's events: NextAfterSeq is the
// after_seq that continues it, More whether the stream has more after it.
type observedEvents struct {
	StreamID     string            `json:"stream_id"`
	Events       []json.RawMessage `json:"events"`
	NextAfterSeq uint64            `json:"next_after_seq"`
	More         bool              `json:"more"`
}

// ObservedSquawk is one message of a session's activity; Out is whether the
// session sent it.
type ObservedSquawk struct {
	Squawk
	Out bool `json:"out"`
}

type observedActivity struct {
	Messages  []ObservedSquawk `json:"messages"`
	PageFirst string           `json:"page_first"`
	PageLast  string           `json:"page_last"`
	Earlier   bool             `json:"earlier"`
	Later     bool             `json:"later"`
}

// observeRoute serves /squawks/observe{rest} for actor's session inst: 403
// unless its role has scope.observe, then the listing or one session's view.
func (h *SquawksHandler) observeRoute(w http.ResponseWriter, r *http.Request, inst Instance, rest string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Read live, so a revoked grant stops the next request.
	role, ok := h.store.GetRole(orDefaultProject(inst.Project), inst.Role)
	if !ok || !role.Scope.Observes() {
		http.Error(w, "the role does not observe sessions (scope.observe)", http.StatusForbidden)
		return
	}
	if h.events == nil {
		http.Error(w, "session events aren't recorded on this jam", http.StatusServiceUnavailable)
		return
	}
	if rest == "/sessions" {
		h.observeSessions(w, r)
		return
	}
	id, view, ok := strings.Cut(strings.TrimPrefix(rest, "/sessions/"), "/")
	if !ok || id == "" || !strings.HasPrefix(rest, "/sessions/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if ident.IsShort(id) { // a session's short id, such as ses_aa0042 (ids.md)
		full, err := h.store.ResolveID(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
		if err != nil {
			h.log.Error("observe: resolving a short id failed", "id", id, "error", err.Error())
			http.Error(w, "resolving the session's id failed", http.StatusInternalServerError)
			return
		}
		id = string(full)
	}
	streams, err := h.events.Streams(id)
	if err != nil {
		h.observeFailed(w, "streams", id, err)
		return
	}
	if _, known := h.store.GetInstance(id); !known && len(streams) == 0 {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	switch view {
	case "activity":
		h.observeActivity(w, r, id)
	case "streams":
		out := observedStreams{Streams: []ObservedStream{}}
		for _, s := range slices.Backward(streams) { // the store's are newest first
			out.Streams = append(out.Streams, ObservedStream{StreamID: s.StreamID, FirstAt: s.FirstAt, LastAt: s.LastAt, LastSeq: s.LastSeq, Events: s.Events})
		}
		writeJSON(w, http.StatusOK, out)
	case "events":
		h.observeEvents(w, r, id, streams)
	case "timeline":
		h.observeTimeline(w, r, id)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func (h *SquawksHandler) observeFailed(w http.ResponseWriter, what, id string, err error) {
	h.log.Error("observe: reading session events failed", "what", what, "session", id, "error", err.Error())
	http.Error(w, "reading session events failed", http.StatusInternalServerError)
}

// observeTime is query parameter name as RFC 3339, or def when absent.
func observeTime(r *http.Request, name string, def time.Time) (time.Time, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	t, err := time.Parse(time.RFC3339, v)
	return t, err == nil
}

func (h *SquawksHandler) observeSessions(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	until, ok := observeTime(r, "until", now)
	if !ok {
		http.Error(w, "until: not an RFC 3339 time", http.StatusBadRequest)
		return
	}
	since, ok := observeTime(r, "since", until.Add(-observeWindow))
	if !ok {
		http.Error(w, "since: not an RFC 3339 time", http.StatusBadRequest)
		return
	}
	if since.After(until) {
		http.Error(w, "since is after until", http.StatusBadRequest)
		return
	}
	ids, err := h.events.ActiveActors(since, until)
	if err != nil {
		h.observeFailed(w, "sessions", "", err)
		return
	}
	out := observedSessions{Sessions: []ObservedSession{}}
	shorts := h.ic.sessionIDs(r.Context())
	want := make([]ident.ID, len(ids))
	for i, id := range ids {
		want[i] = ident.ID(id)
	}
	shorts.prefetch(want)
	for _, id := range ids {
		s, err := h.observedSession(shorts, id, since, until)
		if err != nil {
			h.observeFailed(w, "sessions", id, err)
			return
		}
		out.Sessions = append(out.Sessions, s)
	}
	// The most recently active first.
	slices.SortStableFunc(out.Sessions, func(a, b ObservedSession) int { return b.LastAt.Compare(a.LastAt) })
	writeJSON(w, http.StatusOK, out)
}

// observedSession is id's listing entry: its streams' span, its newest
// event's stamp, its intercom label, whether Jam runs it, and its totals over
// its life and over [since, until]. It names the session by its short id, as
// its label when it has none (ids.md#names-on-screen), looked up in shorts.
func (h *SquawksHandler) observedSession(shorts *sessionIDs, id string, since, until time.Time) (ObservedSession, error) {
	s := ObservedSession{ID: shorts.of(ident.ID(id))}
	streams, err := h.events.Streams(id)
	if err != nil {
		return s, err
	}
	for i, st := range streams {
		if i == 0 || st.FirstAt.Before(s.FirstAt) {
			s.FirstAt = st.FirstAt
		}
		if st.LastAt.After(s.LastAt) {
			s.LastAt = st.LastAt
		}
	}
	if len(streams) > 0 {
		evs, err := h.events.List(sessionevents.Filter{ActorID: id, StreamID: streams[0].StreamID, Newest: true, Limit: 1})
		if err != nil {
			return s, err
		}
		if len(evs) > 0 {
			st := evs[0].Stamp
			s.Kind, s.Project, s.Role, s.Unit, s.Owner, s.RaisedAt = st.SessionKind, st.Project, st.Role, st.Unit, st.Owner, st.RaisedAt
		}
	}
	if h.ic != nil {
		s.Label = shorts.label(h.ic.PartyOf(ident.ID(id)).Label)
	}
	if inst, ok := h.store.GetInstance(id); ok {
		s.Live = inst.Phase != PhaseGone
	}
	t, err := h.totals.Of(id)
	if err != nil {
		return s, err
	}
	wt, err := h.totals.Window(id, since, until)
	if err != nil {
		return s, err
	}
	s.Totals, s.WindowTotals = observedTotals(t), observedTotals(wt)
	return s, nil
}

func observedTotals(t sessionevents.Totals) ObservedTotals {
	return ObservedTotals{Turns: t.Turns, Episodes: t.Episodes, ToolCalls: t.ToolCalls, Errors: t.Errors,
		InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CostUSD: t.CostUSD}
}

// observeTimeline is id's timeline, live or ended, as the session view's
// Timeline tab serves it (session-view.md#timeline): sessionview.TimelineView
// for ?since=&until= (RFC 3339; until defaults to now, since to the hour
// before until), 204 when the window has nothing to draw, 400 for a bad
// parameter or a window over sessionview.TimelineMaxWindow.
func (h *SquawksHandler) observeTimeline(w http.ResponseWriter, r *http.Request, id string) {
	until, ok := observeTime(r, "until", h.now())
	if !ok {
		http.Error(w, "until: not an RFC 3339 time", http.StatusBadRequest)
		return
	}
	since, ok := observeTime(r, "since", until.Add(-time.Hour))
	switch {
	case !ok:
		http.Error(w, "since: not an RFC 3339 time", http.StatusBadRequest)
		return
	case !since.Before(until):
		http.Error(w, "since: not before until", http.StatusBadRequest)
		return
	case until.Sub(since) > sessionview.TimelineMaxWindow:
		http.Error(w, "the window is longer than 24 hours", http.StatusBadRequest)
		return
	}
	inst, running := h.store.GetInstance(id)
	running = running && inst.Phase != PhaseGone
	v, empty, err := sessionview.LoadTimeline(h.events, id, since, until, running)
	if err != nil {
		h.observeFailed(w, "timeline", id, err)
		return
	}
	if empty {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *SquawksHandler) observeEvents(w http.ResponseWriter, r *http.Request, id string, streams []sessionevents.StreamInfo) {
	q := r.URL.Query()
	var after uint64
	if v := q.Get("after_seq"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			http.Error(w, "after_seq: not a number", http.StatusBadRequest)
			return
		}
		after = n
	}
	limit := observeEventsDefault
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			http.Error(w, "limit: not a positive number", http.StatusBadRequest)
			return
		}
		limit = min(n, observeEventsMax)
	}
	var types []string
	if v := q.Get("types"); v != "" {
		types = strings.Split(v, ",")
	}
	slim := false
	if v := q.Get("slim"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			http.Error(w, "slim: not true or false", http.StatusBadRequest)
			return
		}
		slim = b
	}
	// since and until keep the events observed in that range; zero is
	// unbounded.
	since, ok := observeTime(r, "since", time.Time{})
	if !ok {
		http.Error(w, "since: not an RFC 3339 time", http.StatusBadRequest)
		return
	}
	until, ok := observeTime(r, "until", time.Time{})
	if !ok {
		http.Error(w, "until: not an RFC 3339 time", http.StatusBadRequest)
		return
	}
	if !since.IsZero() && !until.IsZero() && since.After(until) {
		http.Error(w, "since is after until", http.StatusBadRequest)
		return
	}
	keep := func(ev sessionevents.Event) bool {
		return (types == nil || slices.Contains(types, ev.Index.Type)) &&
			(since.IsZero() || !ev.ObservedAt.Before(since)) &&
			(until.IsZero() || !ev.ObservedAt.After(until))
	}
	stream := q.Get("stream")
	if stream != "" && !sessionevents.ValidStreamID(stream) {
		http.Error(w, "stream: not a stream id", http.StatusBadRequest)
		return
	}
	var info sessionevents.StreamInfo
	cove := sessionevents.CoveStreams(id, streams)
	switch i := slices.IndexFunc(streams, func(s sessionevents.StreamInfo) bool { return s.StreamID == stream }); {
	case stream == "" && len(cove) > 0:
		info = cove[0] // the newest; never the Jam stream
	case stream != "" && i >= 0:
		info = streams[i]
	default:
		http.Error(w, "unknown stream", http.StatusNotFound)
		return
	}
	out := observedEvents{StreamID: info.StreamID, Events: []json.RawMessage{}, NextAfterSeq: after}
	var page []sessionevents.Event
	for scanned := 0; len(page) < limit && out.NextAfterSeq < info.LastSeq && scanned < observeScanMax; {
		evs, err := h.events.List(sessionevents.Filter{ActorID: id, StreamID: info.StreamID, AfterSeq: out.NextAfterSeq, Limit: min(limit, observeScanMax-scanned)})
		if err != nil {
			h.observeFailed(w, "events", id, err)
			return
		}
		if len(evs) == 0 {
			break
		}
		scanned += len(evs)
		for _, ev := range evs {
			out.NextAfterSeq = ev.Seq
			if !keep(ev) {
				continue
			}
			page = append(page, ev)
			if len(page) == limit {
				break
			}
		}
	}
	events, err := h.observedEvents(id, page, slim)
	if err != nil {
		h.observeFailed(w, "events", id, err)
		return
	}
	out.Events = events
	out.More = out.NextAfterSeq < info.LastSeq
	writeJSON(w, http.StatusOK, out)
}

// observedEvents is page's wire form; slim leaves out each event's raw line,
// gives each result its turn (its own cost, taken against every one of id's
// streams, and its usage), and gives each cove event its raw line's own
// fields under "cove", its error cut to keep the event under 1 KiB
// (sessionevents.Slim).
func (h *SquawksHandler) observedEvents(id string, page []sessionevents.Event, slim bool) ([]json.RawMessage, error) {
	var costs []float64
	if slim {
		var err error
		if costs, err = h.totals.TurnCosts(id, page); err != nil {
			return nil, err
		}
	}
	out := make([]json.RawMessage, 0, len(page))
	for i, ev := range page {
		var v any = ev
		if slim {
			s := sessionevents.Slim{Event: ev}
			if ev.Kind == sessionevents.KindEvent && ev.Index.Type == "result" {
				t := sessionevents.TurnUsage(ev)
				t.CostUSD = costs[i]
				s.Turn = &t
			}
			v = s
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// observeActivity pages id's activity — every message it sent or was
// delivered, in every conversation — as the session view's activity does:
// anchor end (the default), start, or id; dir forward (the default) or
// backward, from an id; limit 50 by default, at most 500.
func (h *SquawksHandler) observeActivity(w http.ResponseWriter, r *http.Request, id string) {
	if !h.configured(w) {
		return
	}
	q := r.URL.Query()
	anchor, mid, dir := q.Get("anchor"), q.Get("id"), q.Get("dir")
	limit := observeActivityDefault
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			http.Error(w, "limit: not a positive number", http.StatusBadRequest)
			return
		}
		limit = min(n, observeActivityMax)
	}
	self, lg := ident.ID(id), h.inbox.Log
	var msgs []intercom.Squawk
	switch {
	case dir != "" && dir != "forward" && dir != "backward":
		http.Error(w, "dir: forward or backward", http.StatusBadRequest)
		return
	case anchor == "" || anchor == "end":
		msgs = lg.ActivityBefore(self, 0, limit)
	case anchor == "start":
		msgs = lg.ActivitySince(self, 0, limit)
	case anchor == "id":
		if mid == "" {
			http.Error(w, "anchor=id needs id", http.StatusBadRequest)
			return
		}
		seq, found := lg.SeqOf(mid)
		if !found {
			http.Error(w, "id: no such message", http.StatusBadRequest)
			return
		}
		if dir == "backward" {
			msgs = lg.ActivityBefore(self, seq, limit)
		} else {
			msgs = lg.ActivitySince(self, seq, limit)
		}
	default:
		http.Error(w, "anchor: start, end, or id", http.StatusBadRequest)
		return
	}
	out := observedActivity{Messages: []ObservedSquawk{}}
	ids, froms, chans := h.ic.sessionEntries(r.Context(), msgs, nil)
	for i, m := range msgs {
		at := m.At
		from := ids.party(froms[i])
		sq := Squawk{ID: m.ID, Author: from.Label, Body: m.Body, At: &at, ContentType: m.ContentType, From: &from, Parts: ids.parts(m.Parts)}
		if m.Channel != "" {
			ch := ids.party(chans[i])
			sq.Channel = &ch
		}
		out.Messages = append(out.Messages, ObservedSquawk{Squawk: sq, Out: m.From == self})
	}
	if len(msgs) > 0 {
		first, last := msgs[0], msgs[len(msgs)-1]
		out.PageFirst, out.PageLast = first.ID, last.ID
		out.Earlier = len(lg.ActivityBefore(self, first.Seq, 1)) > 0
		out.Later = len(lg.ActivitySince(self, last.Seq, 1)) > 0
	}
	writeJSON(w, http.StatusOK, out)
}
