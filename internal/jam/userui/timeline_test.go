package userui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/jam/sessionview"
)

// timelineEvent is line raw as event seq of the Thinking stream, at second
// 1000+seq.
func timelineEvent(actor string, seq uint64, raw string) sessionevents.Event {
	at := time.Unix(1000+int64(seq), 0).UTC()
	return sessionevents.Event{ActorID: actor, StreamID: thinkStream, Seq: seq, Turn: 1, Kind: sessionevents.KindEvent,
		ObservedAt: at, ReceivedAt: at, Raw: []byte(raw), Index: sessionevents.DeriveIndex([]byte(raw))}
}

func TestAPITimeline(t *testing.T) {
	e, p, personal, store, _ := thinkEnv(t)
	actor := personal.ActorID
	for i, raw := range []string{`{"type":"system","subtype":"init"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"a"}]}}`,
		`{"type":"result","subtype":"success"}`} {
		if err := store.Append(timelineEvent(actor, uint64(i+1), raw)); err != nil {
			t.Fatal(err)
		}
	}
	rfc := func(sec int64) string { return time.Unix(sec, 0).UTC().Format(time.RFC3339) }
	window := "?since=" + rfc(900) + "&until=" + rfc(1100)

	v := decodeAs[sessionview.TimelineView](t, sessAPI(t, e, p, "GET", actor+"/timeline"+window, "", false))
	if !v.Since.Equal(time.Unix(900, 0)) || !v.Until.Equal(time.Unix(1100, 0)) || len(v.Lanes) != 3 || v.Lanes[2].ID != "tool:Bash" || v.Truncated {
		t.Errorf("timeline = %+v", v)
	}
	var bash *sessionview.TimelineSpan
	for i, s := range v.Spans {
		if s.Lane == "tool:Bash" {
			bash = &v.Spans[i]
		}
	}
	if bash == nil || bash.Label != "ls" || bash.End == nil || bash.Stream != thinkStream || bash.Seq != 2 {
		t.Errorf("Bash span = %+v", bash)
	}

	for _, tc := range []struct {
		name, query string
		code        int
	}{
		{"no events in the window", "?since=" + rfc(100) + "&until=" + rfc(200), http.StatusNoContent},
		{"the default window: the hour before now, which the running session's idle reaches", "", http.StatusOK},
		{"until defaults to now", "?since=" + rfc(100), http.StatusBadRequest}, // over 24 hours
		{"since defaults to the hour before until", "?until=" + rfc(1100), http.StatusOK},
		{"a bad since", "?since=yesterday", http.StatusBadRequest},
		{"a bad until", "?until=1100", http.StatusBadRequest},
		{"since after until", "?since=" + rfc(1100) + "&until=" + rfc(900), http.StatusBadRequest},
		{"since at until", "?since=" + rfc(1100) + "&until=" + rfc(1100), http.StatusBadRequest},
		{"a window over 24 hours", "?since=" + rfc(1100-25*3600) + "&until=" + rfc(1100), http.StatusBadRequest},
		{"a window of 24 hours", "?since=" + rfc(1100-24*3600) + "&until=" + rfc(1100), http.StatusOK},
	} {
		rec := sessAPI(t, e, p, "GET", actor+"/timeline"+tc.query, "", false)
		if rec.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, rec.Code, rec.Body, tc.code)
		}
		if tc.code == http.StatusBadRequest && !strings.Contains(rec.Body.String(), `"code":"bad_request"`) {
			t.Errorf("%s: body %s", tc.name, rec.Body)
		}
	}

	// Someone who may not open the session's view gets 404, as for no session.
	bob := jam.Participant{UserID: ident.New(ident.User), Name: "bob", Projects: []string{"proj"}}
	if rec := sessAPI(t, e, bob, "GET", actor+"/timeline"+window, "", false); rec.Code != http.StatusNotFound {
		t.Errorf("outsider: %d %s", rec.Code, rec.Body)
	}

	// An ended session still has its timeline, its last span closed.
	if err := e.st.EndInstance(actor); err != nil {
		t.Fatal(err)
	}
	ended := decodeAs[sessionview.TimelineView](t, sessAPI(t, e, p, "GET", actor+"/timeline"+window, "", false))
	for _, s := range ended.Spans {
		if s.End == nil {
			t.Errorf("ended session: open span %+v", s)
		}
	}

	// No events store: nothing to draw.
	e.Deps.Events, e.Deps.Hub = nil, nil
	if rec := sessAPI(t, e, p, "GET", actor+"/timeline"+window, "", false); rec.Code != http.StatusNoContent {
		t.Errorf("events off: %d %s", rec.Code, rec.Body)
	}
}
