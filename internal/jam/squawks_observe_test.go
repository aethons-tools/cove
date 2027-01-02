package jam

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/blobstore"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/jam/sessionview"
)

const (
	obsStreamOld = "11111111111111111111111111111111"
	obsStreamNew = "22222222222222222222222222222222"
)

// obsFixture is the /squawks fixture with the standing session granted
// scope.observe (role optimizer) and the ticket session's events recorded:
// an old stream (three events, one a result) and a newer one (two).
type obsFixture struct {
	*sqFixture
	events *sessionevents.MemStore
	t0     time.Time
}

func newObsFixture(t *testing.T) *obsFixture {
	t.Helper()
	f := &obsFixture{sqFixture: newSqFixture(t, "user:*"), events: sessionevents.NewMemStore(), t0: time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)}
	if err := f.store.PutRole("acme", Role{Name: "optimizer", Scope: Scope{Observe: ObserveAll}}); err != nil {
		t.Fatal(err)
	}
	f.standing.Role = "optimizer"
	if err := f.store.PutInstance(f.standing); err != nil {
		t.Fatal(err)
	}
	f.h.SetObserve(f.events)
	stamp := sessionevents.Stamp{Project: "acme", Role: "impl", Unit: "ACME-7", SessionKind: "ephemeral", RaisedAt: f.t0}
	add := func(stream string, seq uint64, at time.Duration, raw string) {
		t.Helper()
		ev := sessionevents.Event{ActorID: f.ticket.ActorID, StreamID: stream, Seq: seq, Kind: sessionevents.KindEvent, Turn: 1,
			ObservedAt: f.t0.Add(at), ReceivedAt: f.t0.Add(at), Raw: []byte(raw), Stamp: stamp, Index: sessionevents.DeriveIndex([]byte(raw))}
		if err := f.events.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	add(obsStreamOld, 1, 0, `{"type":"system"}`)
	add(obsStreamOld, 2, time.Minute, `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`)
	add(obsStreamOld, 3, 2*time.Minute, `{"type":"result","total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":20}}`)
	add(obsStreamNew, 1, time.Hour, `{"type":"system"}`)
	add(obsStreamNew, 2, time.Hour+time.Minute, `{"type":"result","total_cost_usd":0.25,"is_error":true}`)
	return f
}

func (f *obsFixture) get(inst Instance, path string, out any) int {
	f.t.Helper()
	rec := f.do(http.MethodGet, path, inst, "")
	if rec.Code == http.StatusOK && out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			f.t.Fatalf("decode %s: %v (%s)", path, err, rec.Body)
		}
	}
	return rec.Code
}

// A role without scope.observe gets 403 from every endpoint, whether or not
// the session exists; only GET is served.
func TestObserveNeedsTheGrant(t *testing.T) {
	f := newObsFixture(t)
	id := f.ticket.ActorID
	paths := []string{
		"/squawks/observe/sessions",
		"/squawks/observe/sessions/" + id + "/activity",
		"/squawks/observe/sessions/" + id + "/streams",
		"/squawks/observe/sessions/" + id + "/events",
		"/squawks/observe/sessions/" + id + "/timeline",
		"/squawks/observe/sessions/nobody/events",
		"/squawks/observe/sessions?since=junk",
	}
	for _, p := range paths {
		if code := f.get(f.ticket, p, nil); code != http.StatusForbidden {
			t.Errorf("GET %s without the grant = %d, want 403", p, code)
		}
		if code := f.get(f.standing, p, nil); code == http.StatusForbidden {
			t.Errorf("GET %s with the grant = 403", p)
		}
	}
	if rec := f.do(http.MethodPost, "/squawks/observe/sessions", f.standing, "{}"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}
	if code := f.get(Instance{}, "/squawks/observe/sessions", nil); code != http.StatusUnauthorized {
		t.Errorf("no token = %d, want 401", code)
	}
	// Taking the grant away takes effect at once.
	if err := f.store.PutRole("acme", Role{Name: "optimizer"}); err != nil {
		t.Fatal(err)
	}
	if code := f.get(f.standing, "/squawks/observe/sessions", nil); code != http.StatusForbidden {
		t.Errorf("after revoking = %d, want 403", code)
	}
}

func TestObserveSessions(t *testing.T) {
	f := newObsFixture(t)
	var out observedSessions
	if code := f.get(f.standing, "/squawks/observe/sessions", &out); code != http.StatusOK {
		t.Fatalf("sessions = %d", code)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("sessions = %+v", out.Sessions)
	}
	// The unlabelled ticket session by its short id, as its label too.
	s := out.Sessions[0]
	if short := f.shortOf(f.ticket.ActorID); s.ID != short || s.Label != short || !ident.IsShort(short) {
		t.Errorf("id/label = %q %q, want %q", s.ID, s.Label, short)
	}
	if s.Kind != "ephemeral" || s.Project != "acme" || s.Role != "impl" || s.Unit != "ACME-7" || !s.RaisedAt.Equal(f.t0) {
		t.Errorf("stamp = %+v", s)
	}
	if !s.FirstAt.Equal(f.t0) || !s.LastAt.Equal(f.t0.Add(time.Hour+time.Minute)) || !s.Live {
		t.Errorf("times/live = %+v", s)
	}
	tot := s.Totals
	if tot.Turns != 2 || tot.Episodes != 2 || tot.ToolCalls != 1 || tot.Errors != 1 || tot.InputTokens != 10 || tot.OutputTokens != 20 || tot.CostUSD != 0.75 {
		t.Errorf("totals = %+v", tot)
	}
	// The default window holds every event, so the window's totals are the
	// lifetime's.
	if s.WindowTotals != tot {
		t.Errorf("window totals = %+v, want %+v", s.WindowTotals, tot)
	}
	// A window from after the old stream: only the newer stream's turn.
	q := "?since=" + f.t0.Add(30*time.Minute).Format(time.RFC3339)
	f.get(f.standing, "/squawks/observe/sessions"+q, &out)
	if len(out.Sessions) != 1 || out.Sessions[0].Totals != tot {
		t.Fatalf("since %s = %+v", q, out.Sessions)
	}
	if w := out.Sessions[0].WindowTotals; w != (ObservedTotals{Turns: 1, Episodes: 1, Errors: 1, CostUSD: 0.25}) {
		t.Errorf("window totals since %s = %+v", q, w)
	}

	// An ended session is still listed, not live.
	gone := f.ticket
	gone.Phase = PhaseGone
	if err := f.store.PutInstance(gone); err != nil {
		t.Fatal(err)
	}
	f.get(f.standing, "/squawks/observe/sessions", &out)
	if len(out.Sessions) != 1 || out.Sessions[0].Live {
		t.Errorf("ended = %+v", out.Sessions)
	}

	// The window: a session whose streams lie outside it isn't listed.
	q = "?since=" + f.t0.Add(-48*time.Hour).Format(time.RFC3339) + "&until=" + f.t0.Add(-47*time.Hour).Format(time.RFC3339)
	f.get(f.standing, "/squawks/observe/sessions"+q, &out)
	if len(out.Sessions) != 0 {
		t.Errorf("outside the window = %+v", out.Sessions)
	}
	// The default window is the last 24 hours.
	if err := f.events.Append(sessionevents.Event{ActorID: "old-session", StreamID: obsStreamOld, Seq: 1, Kind: sessionevents.KindEvent,
		ObservedAt: f.t0.Add(-30 * time.Hour), ReceivedAt: f.t0.Add(-30 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	f.get(f.standing, "/squawks/observe/sessions", &out)
	if len(out.Sessions) != 1 {
		t.Errorf("default window = %+v", out.Sessions)
	}
	for _, bad := range []string{"?since=yesterday", "?until=1", "?since=" + f.t0.Format(time.RFC3339) + "&until=" + f.t0.Add(-time.Hour).Format(time.RFC3339)} {
		if code := f.get(f.standing, "/squawks/observe/sessions"+bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", bad, code)
		}
	}
}

// A resumed claude session spans the window's start: the window counts each
// of its turns once, at its own growth.
func TestObserveSessionsWindowAcrossResume(t *testing.T) {
	f := newObsFixture(t)
	const resumedOld, resumedNew = "33333333333333333333333333333333", "44444444444444444444444444444444"
	add := func(stream string, seq uint64, at time.Duration, cost string) {
		t.Helper()
		raw := `{"type":"result","session_id":"cs","total_cost_usd":` + cost + `}`
		ev := sessionevents.Event{ActorID: f.ticket.ActorID, StreamID: stream, Seq: seq, Kind: sessionevents.KindEvent, Turn: 1,
			ObservedAt: f.t0.Add(at), ReceivedAt: f.t0.Add(at), Raw: []byte(raw), Index: sessionevents.DeriveIndex([]byte(raw))}
		if err := f.events.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	add(resumedOld, 1, 90*time.Minute, "1.0")
	add(resumedOld, 2, 91*time.Minute, "1.75")
	add(resumedNew, 1, 101*time.Minute, "2.0")
	add(resumedNew, 2, 102*time.Minute, "2.5")
	var out observedSessions
	q := "?since=" + f.t0.Add(91*time.Minute).Format(time.RFC3339)
	if code := f.get(f.standing, "/squawks/observe/sessions"+q, &out); code != http.StatusOK || len(out.Sessions) != 1 {
		t.Fatalf("sessions%s = %d %+v", q, code, out.Sessions)
	}
	s := out.Sessions[0]
	// 0.75 + 0.25 + 0.5: the window's first turn costs only its growth from
	// the result before it.
	if w := s.WindowTotals; w.Turns != 3 || w.Episodes != 2 || w.CostUSD < 1.5-1e-9 || w.CostUSD > 1.5+1e-9 {
		t.Errorf("window totals = %+v, want 3 turns, 2 episodes, $1.5", w)
	}
	// 0.5 + 0.25 from the fixture, and 2.5 from the resumed session.
	if tot := s.Totals; tot.Turns != 6 || tot.CostUSD < 3.25-1e-9 || tot.CostUSD > 3.25+1e-9 {
		t.Errorf("lifetime totals = %+v, want 6 turns, $3.25", tot)
	}
}

func TestObserveStreams(t *testing.T) {
	f := newObsFixture(t)
	var out observedStreams
	if code := f.get(f.standing, "/squawks/observe/sessions/"+f.ticket.ActorID+"/streams", &out); code != http.StatusOK {
		t.Fatalf("streams = %d", code)
	}
	if len(out.Streams) != 2 || out.Streams[0].StreamID != obsStreamOld || out.Streams[1].StreamID != obsStreamNew {
		t.Fatalf("streams (oldest first) = %+v", out.Streams)
	}
	if s := out.Streams[0]; s.Events != 3 || s.LastSeq != 3 || !s.FirstAt.Equal(f.t0) || !s.LastAt.Equal(f.t0.Add(2*time.Minute)) {
		t.Errorf("old stream = %+v", s)
	}
	if code := f.get(f.standing, "/squawks/observe/sessions/nobody/streams", nil); code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", code)
	}
	// A session's short id, in any case, names it as its full id does.
	short := f.shortOf(f.ticket.ActorID)
	for _, id := range []string{short, strings.ToUpper(short)} {
		out = observedStreams{}
		if code := f.get(f.standing, "/squawks/observe/sessions/"+id+"/streams", &out); code != http.StatusOK || len(out.Streams) != 2 {
			t.Errorf("streams by %s = %d %+v", id, code, out.Streams)
		}
	}
	if code := f.get(f.standing, "/squawks/observe/sessions/ses_zz9999/streams", nil); code != http.StatusNotFound {
		t.Errorf("a short id no session has = %d, want 404", code)
	}
	// A lookup that fails, not for want of a session with the short id, is
	// 500.
	f.h.store = shortIDFailStore{f.store}
	if code := f.get(f.standing, "/squawks/observe/sessions/"+short+"/streams", nil); code != http.StatusInternalServerError {
		t.Errorf("streams with the lookup failing = %d, want 500", code)
	}
}

func TestObserveEvents(t *testing.T) {
	f := newObsFixture(t)
	base := "/squawks/observe/sessions/" + f.ticket.ActorID + "/events"
	seqs := func(q string) observedEvents {
		t.Helper()
		var out observedEvents
		if code := f.get(f.standing, base+q, &out); code != http.StatusOK {
			t.Fatalf("events%s = %d", q, code)
		}
		return out
	}
	// The newest stream by default, never the Jam stream (newer still).
	jam := sessionevents.JamStreamID(f.ticket.ActorID)
	if err := f.events.Append(sessionevents.Event{ActorID: f.ticket.ActorID, StreamID: jam, Seq: 1, Kind: sessionevents.KindEvent,
		ObservedAt: f.t0.Add(90 * time.Minute), ReceivedAt: f.t0.Add(90 * time.Minute), Raw: []byte(`{"type":"cove","subtype":"assistant"}`)}); err != nil {
		t.Fatal(err)
	}
	if out := seqs(""); out.StreamID != obsStreamNew || len(out.Events) != 2 || out.More {
		t.Fatalf("default = %+v", out)
	}
	out := seqs("?stream=" + obsStreamOld + "&after_seq=1&limit=1")
	if out.StreamID != obsStreamOld || len(out.Events) != 1 || !out.More || out.NextAfterSeq != 2 {
		t.Fatalf("paged = %+v", out)
	}
	var ev struct {
		StreamID string `json:"stream_id"`
		Seq      uint64 `json:"seq"`
		Type     string `json:"type"`
		ToolName string `json:"tool_name"`
		Raw      json.RawMessage
	}
	if err := json.Unmarshal(out.Events[0], &ev); err != nil || ev.StreamID != obsStreamOld || ev.Seq != 2 || ev.ToolName != "Bash" || len(ev.Raw) == 0 {
		t.Fatalf("event = %+v %v", ev, err)
	}
	// types filters by the event's type.
	out = seqs("?stream=" + obsStreamOld + "&types=result,assistant")
	var types []string
	for _, raw := range out.Events {
		var e struct{ Type string }
		_ = json.Unmarshal(raw, &e)
		types = append(types, e.Type)
	}
	if !slices.Equal(types, []string{"assistant", "result"}) || out.More || out.NextAfterSeq != 3 {
		t.Fatalf("types = %v %+v", types, out)
	}
	if out = seqs("?stream=" + obsStreamOld + "&types=result&limit=1"); len(out.Events) != 1 || out.NextAfterSeq != 3 {
		t.Fatalf("one result = %+v", out)
	}
	for q, want := range map[string]int{
		"?stream=nope":                       http.StatusBadRequest,
		"?after_seq=-1":                      http.StatusBadRequest,
		"?limit=0":                           http.StatusBadRequest,
		"?limit=x":                           http.StatusBadRequest,
		"?stream=" + strings.Repeat("3", 32): http.StatusNotFound,
	} {
		if code := f.get(f.standing, base+q, nil); code != want {
			t.Errorf("events%s = %d, want %d", q, code, want)
		}
	}
	if code := f.get(f.standing, "/squawks/observe/sessions/nobody/events", nil); code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", code)
	}
}

// since and until keep the events observed in that range (both ends in),
// alone, with types, and with after_seq paging to the stream's end; a bad
// time is 400.
func TestObserveEventsTimeRange(t *testing.T) {
	f := newObsFixture(t)
	base := "/squawks/observe/sessions/" + f.ticket.ActorID + "/events?stream=" + obsStreamOld
	at := func(d time.Duration) string { return url.QueryEscape(f.t0.Add(d).Format(time.RFC3339)) }
	seqs := func(q string) ([]uint64, observedEvents) {
		t.Helper()
		var out observedEvents
		if code := f.get(f.standing, base+q, &out); code != http.StatusOK {
			t.Fatalf("events%s = %d", q, code)
		}
		var got []uint64
		for _, raw := range out.Events {
			var e struct{ Seq uint64 }
			_ = json.Unmarshal(raw, &e)
			got = append(got, e.Seq)
		}
		return got, out
	}
	// The old stream's events are at t0, t0+1m and t0+2m.
	for q, want := range map[string][]uint64{
		"&since=" + at(time.Minute):                                     {2, 3},
		"&until=" + at(time.Minute):                                     {1, 2},
		"&since=" + at(time.Minute) + "&until=" + at(time.Minute):       {2},
		"&since=" + at(30*time.Second) + "&until=" + at(90*time.Second): {2},
		"&since=" + at(time.Hour):                                       nil,
		"&since=" + at(0) + "&types=result":                             {3},
		"&until=" + at(time.Minute) + "&types=result":                   nil,
	} {
		if got, out := seqs(q); !slices.Equal(got, want) || out.More || out.NextAfterSeq != 3 {
			t.Errorf("events%s = %v %+v, want %v", q, got, out, want)
		}
	}
	// after_seq still pages within the range, to the end.
	var all []uint64
	for after, n := uint64(0), 0; ; n++ {
		got, out := seqs("&since=" + at(0) + "&until=" + at(time.Hour) + "&limit=1&after_seq=" + strconv.FormatUint(after, 10))
		all = append(all, got...)
		after = out.NextAfterSeq
		if !out.More {
			break
		}
		if n > 5 {
			t.Fatal("paging doesn't end")
		}
	}
	if !slices.Equal(all, []uint64{1, 2, 3}) {
		t.Errorf("paged = %v", all)
	}
	if got, _ := seqs("&since=" + at(time.Minute) + "&after_seq=2"); !slices.Equal(got, []uint64{3}) {
		t.Errorf("since with after_seq = %v", got)
	}
	for _, q := range []string{"&since=yesterday", "&until=2026-11-30", "&since=" + at(time.Minute) + "&until=" + at(0)} {
		if code := f.get(f.standing, base+q, nil); code != http.StatusBadRequest {
			t.Errorf("events%s = %d, want 400", q, code)
		}
	}
}

// slim=true drops the raw lines and gives each result its own turn cost:
// the growth of its claude session's running total since the result before
// it, even when that one is in an earlier stream or page.
func TestObserveEventsSlim(t *testing.T) {
	f := newObsFixture(t)
	const resumedOld, resumedNew = "33333333333333333333333333333333", "44444444444444444444444444444444"
	add := func(stream string, seq uint64, at time.Duration, raw string) {
		t.Helper()
		ev := sessionevents.Event{ActorID: f.ticket.ActorID, StreamID: stream, Seq: seq, Kind: sessionevents.KindEvent, Turn: 1,
			ObservedAt: f.t0.Add(at), ReceivedAt: f.t0.Add(at), Raw: []byte(raw), Index: sessionevents.DeriveIndex([]byte(raw))}
		if err := f.events.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	result := func(cost string) string {
		return `{"type":"result","session_id":"cs","total_cost_usd":` + cost +
			`,"usage":{"input_tokens":4,"cache_creation_input_tokens":30,"cache_read_input_tokens":500,"output_tokens":60,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}}}`
	}
	add(resumedOld, 1, 90*time.Minute, result("1.0"))
	add(resumedOld, 2, 91*time.Minute, result("1.75"))
	add(resumedNew, 1, 100*time.Minute, `{"type":"system","session_id":"cs"}`)
	add(resumedNew, 2, 101*time.Minute, result("2.0"))
	add(resumedNew, 3, 102*time.Minute, result("2.5"))

	base := "/squawks/observe/sessions/" + f.ticket.ActorID + "/events?stream=" + resumedNew
	type turn struct {
		CostUSD   float64 `json:"cost_usd"`
		Input     int64   `json:"input_tokens"`
		Output    int64   `json:"output_tokens"`
		CacheRead int64   `json:"cache_read_tokens"`
		Cache5m   int64   `json:"cache_creation_5m_tokens"`
		Cache1h   int64   `json:"cache_creation_1h_tokens"`
	}
	type slimEv struct {
		Seq     uint64          `json:"seq"`
		Type    string          `json:"type"`
		Raw     json.RawMessage `json:"raw"`
		RawText *string         `json:"raw_text"`
		Turn    *turn           `json:"turn"`
	}
	page := func(q string) []slimEv {
		t.Helper()
		var out observedEvents
		if code := f.get(f.standing, base+q, &out); code != http.StatusOK {
			t.Fatalf("events%s = %d", q, code)
		}
		evs := make([]slimEv, len(out.Events))
		for i, raw := range out.Events {
			if err := json.Unmarshal(raw, &evs[i]); err != nil {
				t.Fatal(err)
			}
		}
		return evs
	}
	// The first result's previous one is in the older stream; the second's
	// is on the page before.
	for q, want := range map[string]float64{"&slim=true&types=result&limit=1": 0.25, "&slim=true&types=result&after_seq=2": 0.5} {
		evs := page(q)
		if len(evs) != 1 || evs[0].Turn == nil || evs[0].Raw != nil || evs[0].RawText != nil {
			t.Fatalf("events%s = %+v", q, evs)
		}
		if d := evs[0].Turn.CostUSD - want; d > 1e-9 || d < -1e-9 {
			t.Errorf("events%s: turn cost = %v, want %v", q, evs[0].Turn.CostUSD, want)
		}
		if got := *evs[0].Turn; got.Input != 4 || got.Output != 60 || got.CacheRead != 500 || got.Cache5m != 10 || got.Cache1h != 20 {
			t.Errorf("events%s: turn = %+v", q, got)
		}
	}
	// Other events keep their turn number.
	var out observedEvents
	f.get(f.standing, base+"&slim=true&limit=1", &out)
	var sys struct {
		Type string          `json:"type"`
		Turn uint32          `json:"turn"`
		Raw  json.RawMessage `json:"raw"`
	}
	if len(out.Events) != 1 || json.Unmarshal(out.Events[0], &sys) != nil || sys.Type != "system" || sys.Turn != 1 || sys.Raw != nil {
		t.Errorf("slim system event = %s", out.Events)
	}
	// Without slim, the full events, unchanged.
	for _, q := range []string{"", "&slim=false"} {
		f.get(f.standing, base+q, &out)
		for _, raw := range out.Events {
			var ev sessionevents.Event
			if err := json.Unmarshal(raw, &ev); err != nil || len(ev.Raw) == 0 || ev.Turn != 1 {
				t.Errorf("events%s: %s %v", q, raw, err)
			}
		}
	}
	if code := f.get(f.standing, base+"&slim=maybe", nil); code != http.StatusBadRequest {
		t.Errorf("slim=maybe = %d, want 400", code)
	}
}

func TestObserveEventsLimit(t *testing.T) {
	f := newObsFixture(t)
	for i := uint64(3); i <= 2100; i++ {
		if err := f.events.Append(sessionevents.Event{ActorID: f.ticket.ActorID, StreamID: obsStreamNew, Seq: i, Kind: sessionevents.KindEvent,
			ObservedAt: f.t0.Add(time.Hour + 2*time.Minute), ReceivedAt: f.t0.Add(time.Hour + 2*time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	base := "/squawks/observe/sessions/" + f.ticket.ActorID + "/events"
	var out observedEvents
	if f.get(f.standing, base, &out); len(out.Events) != 500 || !out.More {
		t.Errorf("default limit = %d", len(out.Events))
	}
	if f.get(f.standing, base+"?limit=5000", &out); len(out.Events) != 2000 || !out.More || out.NextAfterSeq != 2000 {
		t.Errorf("max limit = %d next %d", len(out.Events), out.NextAfterSeq)
	}
}

// activity pages the observed session's messages as the session view does.
func TestObserveActivity(t *testing.T) {
	f := newObsFixture(t)
	var sent []intercom.Squawk
	for _, body := range []string{"one", "two", "three"} {
		sent = append(sent, f.reply(f.ticket, f.alice.ID, body))
	}
	base := "/squawks/observe/sessions/" + f.ticket.ActorID + "/activity"
	page := func(q string) observedActivity {
		t.Helper()
		var out observedActivity
		if code := f.get(f.standing, base+q, &out); code != http.StatusOK {
			t.Fatalf("activity%s = %d", q, code)
		}
		return out
	}
	bodies := func(a observedActivity) []string {
		var out []string
		for _, m := range a.Messages {
			out = append(out, m.Body)
		}
		return out
	}
	if a := page("?limit=2"); !slices.Equal(bodies(a), []string{"two", "three"}) || !a.Earlier || a.Later || a.PageFirst != sent[1].ID {
		t.Fatalf("end = %+v", a)
	}
	a := page("?anchor=start&limit=1")
	if !slices.Equal(bodies(a), []string{"one"}) || a.Earlier || !a.Later {
		t.Fatalf("start = %+v", a)
	}
	m := a.Messages[0]
	if m.Out || m.From == nil || m.From.Label != "alice" || m.Channel == nil || m.Channel.Kind != "dm" {
		t.Errorf("message = %+v", m)
	}
	// As read shows them: the channel's short id, and the unlabelled ticket
	// session by its short id in the dm's member list.
	ticketShort := f.shortOf(f.ticket.ActorID)
	if m.Channel != nil && (!ident.IsShort(string(m.Channel.ID)) || strings.Contains(m.Channel.Label, f.ticket.ActorID) || !strings.Contains(m.Channel.Label, ticketShort)) {
		t.Errorf("channel = %+v, want short ids", m.Channel)
	}
	if a := page("?anchor=id&id=" + sent[1].ID + "&dir=backward"); !slices.Equal(bodies(a), []string{"one"}) {
		t.Errorf("backward = %v", bodies(a))
	}
	if a := page("?anchor=id&id=" + sent[0].ID); !slices.Equal(bodies(a), []string{"two", "three"}) {
		t.Errorf("forward = %v", bodies(a))
	}
	for _, q := range []string{"?anchor=cursor", "?anchor=id", "?anchor=id&id=nope", "?dir=sideways", "?limit=0"} {
		if code := f.get(f.standing, base+q, nil); code != http.StatusBadRequest {
			t.Errorf("activity%s = %d, want 400", q, code)
		}
	}
	if code := f.get(f.standing, "/squawks/observe/sessions/nobody/activity", nil); code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", code)
	}
	if code := f.get(f.standing, "/squawks/observe/sessions/"+f.ticket.ActorID+"/nothing", nil); code != http.StatusNotFound {
		t.Errorf("unknown view = %d, want 404", code)
	}
}

// A message the observed session sent shows as read shows it: from by the
// unlabelled session's short id, and an attachment's ref by its short id.
func TestObserveActivityShowsSessionSentShortIDs(t *testing.T) {
	f := newObsFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	ref := f.upload(f.ticket, "hello")
	if code, _ := f.send(f.ticket, `{"to":"user:alice","body":"see this","attachments":["`+ref+`"]}`); code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	var a observedActivity
	if code := f.get(f.standing, "/squawks/observe/sessions/"+f.ticket.ActorID+"/activity", &a); code != http.StatusOK || len(a.Messages) == 0 {
		t.Fatalf("activity = %d, %+v", code, a)
	}
	m := a.Messages[len(a.Messages)-1]
	short := f.shortOf(f.ticket.ActorID)
	switch {
	case !m.Out || m.Body != "see this":
		t.Errorf("message = %+v, want the session's own send", m)
	case m.From == nil || m.From.ID != ident.ID(short) || m.From.Label != short || m.Author != short:
		t.Errorf("from = %+v, author %q; want id and label %s", m.From, m.Author, short)
	case len(m.Parts) != 1 || m.Parts[0].Ref != f.shortOf(ref):
		t.Errorf("parts = %+v, want ref %s", m.Parts, f.shortOf(ref))
	}
}

// Observing reads nothing into the observed session: its inbox cursor and
// messages are unchanged.
func TestObserveIsReadOnly(t *testing.T) {
	f := newObsFixture(t)
	f.reply(f.ticket, f.alice.ID, "hello")
	before, _ := f.store.GetInstance(f.ticket.ActorID)
	for _, p := range []string{"sessions", "sessions/" + f.ticket.ActorID + "/activity", "sessions/" + f.ticket.ActorID + "/streams", "sessions/" + f.ticket.ActorID + "/events", "sessions/" + f.ticket.ActorID + "/timeline?since=" + url.QueryEscape(f.t0.Format(time.RFC3339)) + "&until=" + url.QueryEscape(f.t0.Add(2*time.Hour).Format(time.RFC3339))} {
		if code := f.get(f.standing, "/squawks/observe/"+p, nil); code != http.StatusOK {
			t.Fatalf("%s = %d", p, code)
		}
	}
	after, _ := f.store.GetInstance(f.ticket.ActorID)
	if after.CommitSeq != before.CommitSeq || after.CommitCursor != before.CommitCursor {
		t.Errorf("cursor moved: %+v → %+v", before, after)
	}
	if r := f.read(f.ticket, "anchor=start"); len(r.Squawks) != 1 {
		t.Errorf("observed inbox = %+v", r.Squawks)
	}
}

// A session's timeline is the session view's (sessionview.LoadTimeline),
// with its window rules and status codes, by full or short id.
func TestObserveTimeline(t *testing.T) {
	f := newObsFixture(t)
	rfc := func(d time.Duration) string { return url.QueryEscape(f.t0.Add(d).Format(time.RFC3339)) }
	path := func(id, q string) string { return "/squawks/observe/sessions/" + id + "/timeline" + q }
	window := "?since=" + rfc(-time.Minute) + "&until=" + rfc(2*time.Hour)
	want, _, err := sessionview.LoadTimeline(f.events, f.ticket.ActorID, f.t0.Add(-time.Minute), f.t0.Add(2*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(want)
	for _, id := range []string{f.ticket.ActorID, f.shortOf(f.ticket.ActorID), strings.ToUpper(f.shortOf(f.ticket.ActorID))} {
		rec := f.do(http.MethodGet, path(id, window), f.standing, "")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != string(wantJSON) {
			t.Errorf("timeline by %s = %d %s, want %s", id, rec.Code, rec.Body, wantJSON)
		}
	}
	var v sessionview.TimelineView
	if code := f.get(f.standing, path(f.ticket.ActorID, window), &v); code != http.StatusOK ||
		len(v.Spans) != 4 || v.Spans[3].Stream != obsStreamNew || v.Spans[3].End != nil || // the running session's idle stays open
		!slices.ContainsFunc(v.Marks, func(m sessionview.TimelineMark) bool { return m.Kind == sessionview.MarkRestart }) {
		t.Errorf("timeline = %d %+v", code, v)
	}
	for _, tc := range []struct {
		name, id, query string
		code            int
	}{
		{"no events in the window", f.ticket.ActorID, "?since=" + rfc(-3*time.Hour) + "&until=" + rfc(-2*time.Hour), http.StatusNoContent},
		{"since defaults to the hour before until", f.ticket.ActorID, "?until=" + rfc(30*time.Minute), http.StatusOK},
		{"until defaults to now", f.ticket.ActorID, "?since=" + rfc(-time.Minute), http.StatusOK},
		{"until defaults to now, over 24 hours after since", f.ticket.ActorID, "?since=" + rfc(-24*time.Hour), http.StatusBadRequest},
		{"a window over 24 hours", f.ticket.ActorID, "?since=" + rfc(-23*time.Hour) + "&until=" + rfc(2*time.Hour), http.StatusBadRequest},
		{"since not before until", f.ticket.ActorID, "?since=" + rfc(time.Hour) + "&until=" + rfc(time.Hour), http.StatusBadRequest},
		{"a bad since", f.ticket.ActorID, "?since=yesterday", http.StatusBadRequest},
		{"a bad until", f.ticket.ActorID, "?until=1100", http.StatusBadRequest},
		{"an unknown session", "nobody", window, http.StatusNotFound},
		{"a short id no session has", "ses_zz9999", window, http.StatusNotFound},
	} {
		if code := f.get(f.standing, path(tc.id, tc.query), nil); code != tc.code {
			t.Errorf("%s: %s = %d, want %d", tc.name, tc.query, code, tc.code)
		}
	}
	if code := f.get(f.ticket, path(f.ticket.ActorID, window), nil); code != http.StatusForbidden {
		t.Errorf("without the grant = %d, want 403", code)
	}

	// An ended session's last span is closed.
	gone := f.ticket
	gone.Phase = PhaseGone
	if err := f.store.PutInstance(gone); err != nil {
		t.Fatal(err)
	}
	v = sessionview.TimelineView{}
	if code := f.get(f.standing, path(f.ticket.ActorID, window), &v); code != http.StatusOK ||
		len(v.Spans) == 0 || v.Spans[len(v.Spans)-1].End == nil {
		t.Errorf("ended timeline = %d %+v", code, v)
	}
}
