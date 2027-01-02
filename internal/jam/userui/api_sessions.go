package userui

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

func (h *handler) sessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/user/api/sessions/{id}", h.apiSessionHead)
	mux.HandleFunc("GET /app/user/api/sessions/{id}/activity", h.apiSessionActivity)
	mux.HandleFunc("GET /app/user/api/sessions/{id}/pane/{tab}", h.apiSessionPane)
	mux.HandleFunc("POST /app/user/api/sessions/{id}/frame", h.apiFrame) // more specific than {action}
	mux.HandleFunc("POST /app/user/api/sessions/{id}/{action}", h.apiSessionAction)
	mux.HandleFunc("GET /app/user/api/sessions/{id}/thinking", h.apiThinkingPage)
	mux.HandleFunc("GET /app/user/api/sessions/{id}/thinking/raw", h.apiThinkingRaw)
	mux.HandleFunc("GET /app/user/api/sessions/{id}/timeline", h.apiTimeline)
}

// noSession is every "no such session": the same for one the viewer may
// not see.
func noSession(w http.ResponseWriter) {
	writeAPIError(w, http.StatusNotFound, "not_found", "no such session")
}

// openSession is the request's participant and the live session {id}, with
// its conversation for them, when they may open its view, or it has answered (403 /
// 404).
func (h *handler) openSession(w http.ResponseWriter, r *http.Request) (jam.Participant, jam.Instance, string, bool) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return p, jam.Instance{}, "", false
	}
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return p, jam.Instance{}, "", false
	}
	inst, conv, ok := h.sessionFor(r, p, id)
	if !ok {
		noSession(w)
		return p, jam.Instance{}, "", false
	}
	return p, inst, conv, true
}

func (h *handler) apiSessionHead(w http.ResponseWriter, r *http.Request) {
	p, inst, conv, ok := h.openSession(w, r)
	if !ok {
		return
	}
	h.writeJSON(w, r, http.StatusOK, h.sessionHead(r, p, inst, conv))
}

func (h *handler) apiSessionPane(w http.ResponseWriter, r *http.Request) {
	tab := r.PathValue("tab")
	p, inst, conv, ok := h.openSession(w, r)
	if !ok {
		return
	}
	if !slices.Contains(paneTabs, tab) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such tab")
		return
	}
	h.writeJSON(w, r, http.StatusOK, paneLists(h.buildPane(r, p, inst, conv, tab)))
}

// apiSessionAction runs a session action (see sessionOutcome); the app
// refetches the head, which 404s once the session is gone. A restart that
// moves the session to another manager, dropping its stored state, must
// say it accepts that ("move": true), else it answers 409 would_move with
// the warning, restarting nothing; done, it answers 200 with the warning
// (SessionActionResult). Any other success answers 204.
func (h *handler) apiSessionAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Move bool `json:"move"` // a restart: moving the session is accepted
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, inst, _, ok := h.openSession(w, r)
	if !ok {
		return
	}
	if h.d.Ops == nil {
		noSession(w)
		return
	}
	action := r.PathValue("action")
	var warning string
	if pr, _ := appui.PrincipalFrom(r); action == "restart" && pr.Admin {
		warning = h.d.Ops.RestartMove(inst) // before: a restart that moves clears it
		if warning != "" && !req.Move {
			writeAPIError(w, http.StatusConflict, "would_move", warning)
			return
		}
	}
	status, code, msg := h.sessionOutcome(r, p, inst, action)
	if status == http.StatusNoContent && warning != "" {
		h.writeJSON(w, r, http.StatusOK, SessionActionResult{Warning: warning})
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	writeAPIError(w, status, code, msg)
}

// openThinking resolves the session for the Thinking page and raw routes,
// live or ended (an ended session's activity still opens its turns): 404
// when the viewer may not open its view or this jam records no session
// events, else the session and the request's ?stream=.
func (h *handler) openThinking(w http.ResponseWriter, r *http.Request) (jam.Instance, string, bool) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return jam.Instance{}, "", false
	}
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return jam.Instance{}, "", false
	}
	inst, ok := h.viewedSession(r, p, id)
	if !ok {
		noSession(w)
		return inst, "", false
	}
	if h.d.Events == nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "session events aren't recorded on this jam")
		return inst, "", false
	}
	s := r.URL.Query().Get("stream")
	if !sessionevents.ValidStreamID(s) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "stream: not a stream id")
		return inst, "", false
	}
	return inst, s, true
}

// positive is the request's query parameter name as a positive integer.
func positive(w http.ResponseWriter, r *http.Request, name string) (uint64, bool) {
	n, err := strconv.ParseUint(r.URL.Query().Get(name), 10, 64)
	if err != nil || n == 0 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", name+": not a positive number")
		return 0, false
	}
	return n, true
}

// apiThinkingPage is a page of a session's events below ?before= (the
// Thinking tab's Load earlier), above ?after= when given (a turn's fold in
// the activity).
func (h *handler) apiThinkingPage(w http.ResponseWriter, r *http.Request) {
	inst, stream, ok := h.openThinking(w, r)
	if !ok {
		return
	}
	before, ok := positive(w, r, "before")
	if !ok {
		return
	}
	var after uint64
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "after: not a number")
			return
		}
		after = n
	}
	evs, below, err := h.thinkingPageOf(inst.ActorID, stream, after, before)
	if err != nil {
		h.lg.Error("api thinking page: listing events failed", "session", inst.ActorID, "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "internal", "listing events failed")
		return
	}
	page := ThinkingPage{Events: make([]ThinkingEvent, 0, len(evs)), Before: below}
	for _, v := range evs {
		page.Events = append(page.Events, thinkingEventOf(v))
	}
	h.writeJSON(w, r, http.StatusOK, page)
}

// apiThinkingRaw is one event's raw JSON (the Thinking tab's Raw format).
func (h *handler) apiThinkingRaw(w http.ResponseWriter, r *http.Request) {
	inst, stream, ok := h.openThinking(w, r)
	if !ok {
		return
	}
	seq, ok := positive(w, r, "seq")
	if !ok {
		return
	}
	raw, cut, found, err := h.thinkingRawOf(inst.ActorID, stream, seq)
	switch {
	case err != nil:
		h.lg.Error("api thinking raw: listing events failed", "session", inst.ActorID, "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "internal", "listing events failed")
	case !found:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such event")
	default:
		h.writeJSON(w, r, http.StatusOK, ThinkingRaw{Raw: raw, Truncated: cut})
	}
}

// apiFrame mints a frame URL for a preview's View here
// (see frameOutcome); a view the viewer can't have, like framing off,
// answers as a missing session.
func (h *handler) apiFrame(w http.ResponseWriter, r *http.Request) {
	var req FrameRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	p, inst, _, ok := h.openSession(w, r)
	if !ok {
		return
	}
	if h.d.Frames == nil {
		noSession(w)
		return
	}
	fu, status, code, msg := h.frameOutcome(r, p, inst, req.Name)
	if status != http.StatusOK {
		writeAPIError(w, status, code, msg)
		return
	}
	h.writeJSON(w, r, http.StatusOK, fu)
}
