package userui

import (
	"net/http"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionview"
)

// apiTimeline is a session's Timeline tab (the architecture book's
// session-view.md#timeline): sessionview.TimelineView for ?since=&until=
// (RFC 3339; until defaults to now, since to the hour before until), live or
// ended. 404 when the viewer may not open its view, 204 when the window has
// nothing to draw or events aren't recorded, 400 for a bad parameter or a
// window over sessionview.TimelineMaxWindow.
func (h *handler) apiTimeline(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	inst, ok := h.viewedSession(r, p, id)
	if !ok {
		noSession(w)
		return
	}
	since, until, ok := timelineWindow(w, r, time.Now())
	if !ok {
		return
	}
	if h.d.Events == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	live, running := h.d.Store.GetInstance(inst.ActorID)
	running = running && live.Phase != jam.PhaseGone
	v, empty, err := sessionview.LoadTimeline(h.d.Events, inst.ActorID, since, until, running)
	if err != nil {
		h.lg.Error("api timeline: listing events failed", "session", inst.ActorID, "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "internal", "listing events failed")
		return
	}
	if empty {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// timelineWindow is the request's ?since=&until= window, or it has answered
// 400.
func timelineWindow(w http.ResponseWriter, r *http.Request, now time.Time) (since, until time.Time, ok bool) {
	q := r.URL.Query()
	parse := func(name string, def time.Time) (time.Time, bool) {
		v := q.Get(name)
		if v == "" {
			return def, true
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", name+": not an RFC 3339 time")
			return t, false
		}
		return t, true
	}
	if until, ok = parse("until", now); !ok {
		return
	}
	if since, ok = parse("since", until.Add(-time.Hour)); !ok {
		return
	}
	switch {
	case !since.Before(until):
		writeAPIError(w, http.StatusBadRequest, "bad_request", "since: not before until")
		return since, until, false
	case until.Sub(since) > sessionview.TimelineMaxWindow:
		writeAPIError(w, http.StatusBadRequest, "bad_request", "the window is longer than 24 hours")
		return since, until, false
	}
	return since, until, true
}
