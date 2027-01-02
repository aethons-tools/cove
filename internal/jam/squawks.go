package jam

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// MaxSquawkBodyBytes caps a POST body to bound abuse (~16 KiB).
const MaxSquawkBodyBytes = 16 * 1024

// Squawk is one squawk in a session's inbox, as returned by GET /squawks.
// Channel and From are the channel model's (intercom slice 2); Author stays,
// holding From's label, for clients that predate them (a studio runs the
// jam-studio-agent baked into its image). A legacy entry (before the cutover) has
// no Channel. At is a pointer so an unset timestamp is omitted from the wire.
// A session reads Channel's and From's ids, and each part's ref, as short ids
// and ReplyTo by name (session_ids.go).
type Squawk struct {
	ID     string     `json:"id,omitempty"`
	Author string     `json:"author"`
	Body   string     `json:"body"`
	At     *time.Time `json:"at,omitempty"`
	// ContentType is how Body is meant to be read: text/markdown (default) or
	// text/plain (show literally).
	ContentType string `json:"content_type"`
	Channel     *Party `json:"channel,omitempty"`
	From        *Party `json:"from,omitempty"`
	// ReplyTo is the send address that replies in Channel (Intercom.ReplyTo).
	ReplyTo string `json:"reply_to,omitempty"`
	// Parts are the squawk's typed parts (an ask event: its data is the
	// intercom.AskEvent).
	Parts []intercom.Part `json:"parts,omitempty"`
	// Quiet is set on a delivery the session's assistant kept from waking it
	// (the help book's concepts/session-assistant.md#what-the-session-sees).
	Quiet *QuietNote `json:"quiet,omitempty"`
}

// QuietNote is a quiet delivery's note: the reply the session's assistant
// posted to it ("" for none).
type QuietNote struct {
	Reply string `json:"reply,omitempty"`
}

// QuietNotes says which of a session's deliveries its assistant's triage
// kept from waking it, and its reply (wakeon.Engine).
type QuietNotes interface {
	Quiet(actorID string, seq int64) (reply string, quiet bool)
}

// SquawksHandler is Jam's brokered messaging endpoint for sessions. Every
// request is self-scoped by construction: the session is the authenticated
// token's, resolved server-side. A send is planned by the intercom (address
// → channel, the role's addressing as the ceiling, the audience) and
// appended to the channel log; relays render it onto surfaces later. A read
// is the session's inbox (SessionInbox) as a durable queue with an explicit
// commit cursor. Implements http.Handler.
type SquawksHandler struct {
	store Store
	ic    *Intercom
	inbox SessionInbox
	log   *slog.Logger
	now   func() time.Time
	att   *Attachments // nil: attachments off
	brd   *Boards      // nil: whiteboards off
	quiet QuietNotes   // nil: no triage notes
	// books serves /squawks/books/ (SetBooks); nil: off.
	books *BooksRoutes
	// work serves /squawks/work (SetWork); nil: off.
	work SessionWork
	// events and totals serve the observe routes (SetObserve); nil: off.
	events sessionevents.Store
	totals *sessionevents.TotalsCache
}

// SetBoards turns on the board routes.
func (h *SquawksHandler) SetBoards(b *Boards) { h.brd = b }

// SetQuietNotes marks the deliveries a session's assistant kept from
// waking it in reads.
func (h *SquawksHandler) SetQuietNotes(q QuietNotes) { h.quiet = q }

// BooksRoutes are the handlers of /squawks/books/
// (the architecture book's books.md): the reading tools',
// map_edit's, and the editing tools'. A nil
// handler leaves its routes off: 404, or 503 for the reading and editing
// tools'. With Map nil, POST /squawks/books/map falls through to the
// reading route, which answers 405 (Allow: GET).
type BooksRoutes struct {
	Read     *BookReader
	Map      *BooksMap
	Requests *BookRequestWrites
	Book     *BooksBook
}

// SetBooks turns on the books' routes.
func (h *SquawksHandler) SetBooks(b *BooksRoutes) { h.books = b }

// SessionWork serves the unit tools' routes for a session
// (the architecture book's work-units.md, "Writes"): /squawks/work{rest} for
// inst, in its project p. userui.SessionWork implements it, answering a unit
// as the Jam app's work API does.
type SessionWork interface {
	ServeWork(w http.ResponseWriter, r *http.Request, inst Instance, p Project, rest string)
}

// SetWork turns on the unit tools' routes.
func (h *SquawksHandler) SetWork(wk SessionWork) { h.work = wk }

// SetAttachments turns on uploads, attachment sends and downloads.
func (h *SquawksHandler) SetAttachments(a *Attachments) { h.att = a }

// NewSquawksHandler constructs a SquawksHandler. A nil ic or lg leaves
// messaging unconfigured: sends, reads and commits answer 503.
func NewSquawksHandler(store Store, ic *Intercom, lg intercom.Store, legacy LegacyInbox, log *slog.Logger) *SquawksHandler {
	return &SquawksHandler{store: store, ic: ic, inbox: SessionInbox{Log: lg, Legacy: legacy}, log: log, now: time.Now}
}

func (h *SquawksHandler) configured(w http.ResponseWriter) bool {
	if h.ic == nil || h.inbox.Log == nil {
		http.Error(w, "messaging not configured", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (h *SquawksHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		http.Error(w, "missing identity", http.StatusUnauthorized)
		return
	}
	// Fail closed: an unrecognized token hash denies. This is the broker's
	// exact lookup primitive (internal/jam/proxy.go) — a hash-map lookup,
	// never a manual token comparison.
	actor, ok := h.store.Lookup(HashToken(tok))
	if !ok {
		http.Error(w, "unknown identity", http.StatusUnauthorized)
		return
	}
	inst, ok := h.store.GetInstance(actor.ID)
	if !ok {
		http.Error(w, "no instance", http.StatusForbidden)
		return
	}

	// The observe routes (GET /squawks/observe/...), for a role with
	// scope.observe: read-only views of other sessions.
	if rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/observe"); ok {
		h.observeRoute(w, r, inst, rest)
		return
	}

	// The books (/squawks/books/...: the reading, editing, map, import, and
	// export routes). Routed
	// ahead of the suffix routes below, so a request or page named targets,
	// commit, or uploads still reaches the books.
	if rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/books/"); ok {
		h.booksRoute(w, r, inst, "/"+rest)
		return
	}

	// The unit tools (/squawks/work and /squawks/work/{key}...), ahead of
	// the suffix routes below, so a key never reaches them.
	if rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/work"); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
		h.workRoute(w, r, inst, rest)
		return
	}

	// GET /squawks/blobs/{id}: an attachment. Ahead of the suffix routes, so
	// a path under it never reaches commit, uploads, or targets; an id has no
	// slash.
	if id, ok := strings.CutPrefix(r.URL.Path, "/squawks/blobs/"); ok {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		full, err := h.ic.resolveRef(r.Context(), id, ident.Blob)
		if err != nil {
			h.log.Error("attachments: resolving a short ref failed", "ref", id, "error", err.Error())
			http.Error(w, "could not look up the attachment", http.StatusInternalServerError)
			return
		}
		h.att.Serve(shortIDOnOK(w, h.ic.sessionIDs(r.Context()).of(ident.ID(full))), r, ident.ID(actor.ID), ident.ID(full))
		return
	}

	// GET /squawks/targets — the actor's addressable targets. Handled before
	// ticket resolution: targets needs no ticket, so a targets request must
	// never resolve one (and must never fail if the ticket is unavailable).
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/targets") {
		h.handleTargets(w, r, actor, inst)
		return
	}

	// POST /squawks/commit — advances the cove's durable commit cursor.
	// Handled before ticket resolution: commit needs no ticket. A non-POST
	// method on this path must never fall through to handleGet (a silent
	// read) — reject it explicitly instead.
	if strings.HasSuffix(r.URL.Path, "/commit") {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.handleCommit(w, r, actor)
		return
	}

	// Whiteboards: /squawks/boards (POST create, GET list) and
	// /squawks/boards/{id}/elements (GET, POST).
	if rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/boards"); ok {
		h.boardRoute(w, r, actor, inst, rest)
		return
	}

	// Attachments: POST /squawks/uploads (GET /squawks/blobs/{id} is above).
	if strings.HasSuffix(r.URL.Path, "/uploads") {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.att.HandleUpload(w, r, ident.ID(actor.ID))
		return
	}
	// The ask routes (POST /squawks/ask, /ask/amend, /ask/withdraw; GET
	// /squawks/asks). Like commit, a wrong method never falls through.
	if h.askRoute(w, r, actor, inst) {
		return
	}

	// POST /squawks/call-in and /squawks/leave — membership verbs. Like
	// commit, a non-POST never falls through to a read.
	for suffix, handle := range map[string]func(http.ResponseWriter, *http.Request, Actor, Instance){
		"/call-in": h.handleCallIn, "/leave": h.handleLeave,
	} {
		if strings.HasSuffix(r.URL.Path, suffix) {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if h.configured(w) {
				handle(w, r, actor, inst)
			}
			return
		}
	}

	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r, actor, inst)
	case http.MethodGet:
		h.handleGet(w, r, actor, inst)
	}
}

// workRoute serves /squawks/work{rest} for inst's project.
func (h *SquawksHandler) workRoute(w http.ResponseWriter, r *http.Request, inst Instance, rest string) {
	if h.work == nil {
		http.Error(w, "units of work aren't kept on this jam", http.StatusServiceUnavailable)
		return
	}
	p, ok := h.store.GetProject(orDefaultProject(inst.Project))
	if !ok {
		http.Error(w, "no such project", http.StatusNotFound)
		return
	}
	h.work.ServeWork(w, r, inst, p, rest)
}

// booksRoute serves /squawks/books{rest} for inst's project
// (the architecture book's books.md).
func (h *SquawksHandler) booksRoute(w http.ResponseWriter, r *http.Request, inst Instance, rest string) {
	if h.books == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return
	}
	p, ok := h.store.GetProject(orDefaultProject(inst.Project))
	if !ok || p.Status == StatusRemoved {
		http.Error(w, "no project", http.StatusNotFound)
		return
	}
	b := h.books
	switch {
	case rest == "/book" && b.Book != nil:
		b.Book.Handle(w, r, inst)
	case rest == "/map" && r.Method == http.MethodPost && b.Map != nil:
		b.Map.Handle(w, r, inst)
	case b.Read.ServeRead(w, r, string(p.ID), rest):
	case b.Requests.Serve(w, r, inst, p, rest):
	default:
		http.NotFound(w, r)
	}
}

func (h *SquawksHandler) handlePost(w http.ResponseWriter, r *http.Request, actor Actor, inst Instance) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxSquawkBodyBytes)
	var req struct {
		Body        string   `json:"body"`
		To          string   `json:"to"`
		ContentType string   `json:"content_type,omitempty"` // "" = text/markdown
		Attachments []string `json:"attachments,omitempty"`  // uploaded blob refs
		// Mentions are session:<label|id> targets naming session members of
		// the conversation (conversations.adoc#wake).
		Mentions []string `json:"mentions,omitempty"`
		// Auto marks the cove posting the session's turn-end text for it.
		Auto bool `json:"auto,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	parts, err := h.att.RefParts(req.Attachments)
	if err != nil {
		http.Error(w, "attachments are off", http.StatusBadRequest)
		return
	}
	if req.Body == "" && len(parts) > 0 {
		body, mark, err := h.att.FilesOnly(ident.ID(actor.ID), req.Attachments)
		if err != nil {
			http.Error(w, "invalid attachments", http.StatusBadRequest)
			return
		}
		req.Body, parts = body, append(parts, mark)
	}
	if req.Body == "" {
		http.Error(w, "empty body", http.StatusBadRequest)
		return
	}
	if !intercom.ValidContentType(req.ContentType) {
		http.Error(w, "unsupported content_type (want text/markdown or text/plain)", http.StatusBadRequest)
		return
	}
	if !h.configured(w) {
		return
	}
	// No `to`: the session's default conversation (defaultConversation), unless
	// it speaks the turn-end rule (400). A `to` is planned against the role's
	// addressing.
	pl, err := h.ic.PlanSend(Poster{ID: ident.ID(actor.ID), Session: &inst, Actor: &actor, ctx: r.Context()}, req.To, h.now())
	switch {
	case errors.Is(err, ErrSendNeedsTo):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, ErrNoWorker):
		writeNoWorker(w)
		return
	case errors.Is(err, ErrSendDenied):
		http.Error(w, "target not authorized", http.StatusForbidden)
		return
	case errors.Is(err, ticketkey.ErrGitHub): // the fixed refusal; never the key sent
		http.Error(w, "target not found: "+ticketkey.ErrGitHub.Error(), http.StatusNotFound)
		return
	case errors.Is(err, ticketkey.ErrGitLab):
		http.Error(w, "target not found: "+ticketkey.ErrGitLab.Error(), http.StatusNotFound)
		return
	case errors.Is(err, ErrSendUnresolved), errors.Is(err, ErrRemoved):
		http.Error(w, "target not found", http.StatusNotFound)
		return
	case err != nil:
		h.log.Error("intercom: plan failed", "actor", actor.ID, "error", err.Error())
		http.Error(w, "send failed", http.StatusInternalServerError)
		return
	}
	if len(req.Mentions) > 0 {
		named, err := h.ic.ResolveMentions(r.Context(), pl.Channel, req.Mentions)
		if err != nil {
			http.Error(w, "mention not found: each must be a session: target naming a session member of the conversation", http.StatusBadRequest)
			return
		}
		parts = append(parts, intercom.MentionsPart(named))
	}
	if req.Auto {
		if h.repeats(pl.Channel.ID, ident.ID(actor.ID), req.Body) {
			h.log.Info("intercom", "actor", actor.ID, "op", "send", "auto", true, "skipped", "duplicate", "channel", string(pl.Channel.ID))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"skipped":true}` + "\n"))
			return
		}
		parts = append(parts, intercom.Part{Type: intercom.TurnEndPartType})
	}
	body, linked := h.ic.linkOutbound(r.Context(), ident.ID(actor.ID), req.ContentType, req.Body)
	m, err := h.ic.Post(pl, intercom.Squawk{From: ident.ID(actor.ID), Body: body, ContentType: req.ContentType, Parts: append(parts, linked...)})
	if errors.Is(err, intercom.ErrInvalid) {
		http.Error(w, "invalid attachments: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		h.log.Error("intercom: append failed", "actor", actor.ID, "channel", string(pl.Channel.ID), "error", err.Error())
		http.Error(w, "send failed", http.StatusBadGateway)
		return
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "send", "to", req.To, "channel", string(pl.Channel.ID), "audience", len(pl.Audience), "bytes", len(req.Body))
	ch := h.ic.sessionIDs(r.Context()).party(h.ic.ChannelParty(pl.Channel.ID))
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		ID      string `json:"id"`
		Channel Party  `json:"channel"`
	}{ID: m.ID, Channel: ch}); err != nil {
		h.log.Error("intercom: encode send response failed", "actor", actor.ID, "error", err.Error())
	}
}

// writeNoWorker answers a worker:<key> send whose unit has no current
// worker: 409 {"error": "no-worker"}.
func writeNoWorker(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_, _ = w.Write([]byte(`{"error":"no-worker"}` + "\n"))
}

// writeNoDefault answers an ask, a whiteboard, or a call-in that names no
// conversation where it must (a session on the turn-end rule, or one with
// no default conversation): 400.
func writeNoDefault(w http.ResponseWriter) {
	http.Error(w, "needs a `to` (or `channel` for call_in): name the conversation", http.StatusBadRequest)
}

// autoDupWindow and autoDupScan bound the duplicate check on an auto post:
// the channel's last autoDupScan squawks, within autoDupWindow.
const (
	autoDupWindow = 10 * time.Minute
	autoDupScan   = 20
)

// repeats reports whether from already `send`s body (trimmed) in ch during
// this turn: an agent that sends its reply and then ends its turn with the
// same text would otherwise post it twice. Only sends since from's last auto
// post (its previous turn end) count, so the same short answer to two
// questions ("Done.") is never swallowed.
func (h *SquawksHandler) repeats(ch, from ident.ID, body string) bool {
	body = strings.TrimSpace(body)
	since := h.now().Add(-autoDupWindow)
	recent := h.inbox.Log.ChannelBefore(ch, 0, autoDupScan) // oldest first
	for i := len(recent) - 1; i >= 0; i-- {
		m := recent[i]
		if m.From != from {
			continue
		}
		if intercom.IsTurnEnd(m) || m.At.Before(since) {
			return false
		}
		if strings.TrimSpace(intercom.Unlinked(m)) == body {
			return true
		}
	}
	return false
}

// targetOut is one entry in the GET /squawks/targets response. Handles are
// deliberately omitted: they are roster config, not something the agent needs
// to address a target — the agent addresses by "user:<name>"/"channel:<name>".
type targetOut struct {
	Target string `json:"target"` // "user:alice"
	Kind   string `json:"kind"`
	Name   string `json:"name"`
}

// sessionTracker is the tracker connection of inst's project (ok=false:
// none, or no such project).
func (h *SquawksHandler) sessionTracker(inst Instance) (ident.ID, bool) {
	p, ok := h.store.GetProject(orDefaultProject(inst.Project))
	if !ok {
		return "", false
	}
	if h.ic != nil {
		return h.ic.TrackerOf(p.ID)
	}
	c, ok := ProjectTracker(h.store, p.ID)
	return c.ID, ok
}

// ownJamUnit is inst's unit when it is a unit of Jam's own (a cut-over
// project's).
func (h *SquawksHandler) ownJamUnit(inst Instance) (UnitState, bool) {
	if h.ic == nil {
		return UnitState{}, false
	}
	u, ok := h.ic.unitOf(inst)
	return u, ok && u.Own()
}

func (h *SquawksHandler) handleTargets(w http.ResponseWriter, r *http.Request, actor Actor, inst Instance) {
	targets := ListTargets(h.store, actor, h.now())
	out := make([]targetOut, 0, len(targets)+2)
	seen := map[string]bool{}
	add := func(kind, name string) {
		if t := kind + ":" + name; !seen[t] {
			seen[t] = true
			out = append(out, targetOut{Target: t, Kind: kind, Name: name})
		}
	}
	// What a session may always message: its own unit's log, by its key (a
	// unit of Jam's own's), else by its key on its project's tracker
	// (canonical on github; a Unit that is no github key has no log there),
	// and a personal session's starter.
	unit, onTicket := inst.Unit, inst.Unit != ""
	if u, ok := h.ownJamUnit(inst); ok {
		unit = u.Key()
	} else if id, ok := h.sessionTracker(inst); ok {
		unit, onTicket = TicketUnit(h.store, id, inst.Unit)
	}
	if onTicket {
		add("work", unit)
	}
	if h.ic != nil {
		p, ok := h.store.GetProject(orDefaultProject(inst.Project))
		if starter, isPersonal := h.ic.starter(inst); ok && isPersonal && h.ic.projectUser(p.ID, starter) {
			if u, ok := h.store.GetUser(starter); ok {
				add("user", u.Name)
			}
		}
	}
	for _, t := range targets {
		add(t.Kind, t.Name)
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "targets", "count", len(out))
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		Targets []targetOut `json:"targets"`
	}{Targets: out}); err != nil {
		h.log.Error("intercom: encode targets failed", "actor", actor.ID, "error", err.Error())
	}
}

// defaultReadLimit and maxReadLimit bound GET /squawks page size: the
// default page when the caller omits limit, and the hard cap a caller cannot
// exceed regardless of what they ask for.
const (
	defaultReadLimit = 50
	maxReadLimit     = 500
)

// handleGet serves a seekable page of the session's inbox. anchor selects
// where the page starts — "" or "cursor" (the durable CommitSeq, the
// default), "start"/"end", or "id" (?id=, resolved to its seq in either log)
// — and dir which way it reads: "" or "forward", or "backward". With
// ?channel= (ownWorkLog) the page is that work log's entries instead, from
// "start" by default: a unit's worker reads the history it joined after. A read never
// advances the commit cursor; only POST /squawks/commit does. The wire stays
// id-based (seq is internal, never returned). Each body is as the session
// sees it (intercom.DeliveredBody): this read is also how a wake batch is
// fetched.
func (h *SquawksHandler) handleGet(w http.ResponseWriter, r *http.Request, actor Actor, inst Instance) {
	if !h.configured(w) {
		return
	}
	q := r.URL.Query()
	anchor := q.Get("anchor") // "", cursor, start, end, id
	dir := q.Get("dir")       // "", forward, backward
	limit := defaultReadLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = n
	}
	limit = min(limit, maxReadLimit)
	self := ident.ID(actor.ID)
	since, before := func(seq int64) []intercom.Squawk { return h.inbox.Since(self, seq, limit) },
		func(seq int64) []intercom.Squawk { return h.inbox.Before(self, seq, limit) }
	if c := q.Get("channel"); c != "" {
		log, ok := h.ownWorkLog(r.Context(), inst, c)
		if !ok {
			http.Error(w, "channel: only your own unit's work log, as its current worker", http.StatusForbidden)
			return
		}
		if anchor == "" {
			anchor = "start"
		} else if anchor == "cursor" {
			http.Error(w, "anchor=cursor reads your inbox; a channel reads from start, end, or id", http.StatusBadRequest)
			return
		}
		since, before = func(seq int64) []intercom.Squawk { return h.inbox.Log.ChannelSince(log.ID, seq, limit) },
			func(seq int64) []intercom.Squawk { return h.inbox.Log.ChannelBefore(log.ID, seq, limit) }
	}
	page := func(seq int64) []intercom.Squawk {
		if dir == "backward" {
			return before(seq)
		}
		return since(seq)
	}

	var msgs []intercom.Squawk
	switch anchor {
	case "", "cursor":
		msgs = page(inst.CommitSeq)
	case "start":
		msgs = since(0)
	case "end":
		msgs = before(0)
	case "id":
		id := q.Get("id")
		if id == "" {
			http.Error(w, "anchor=id requires id", http.StatusBadRequest)
			return
		}
		seq, ok := h.inbox.Log.SeqOf(id)
		if !ok {
			http.Error(w, "unknown message id", http.StatusBadRequest)
			return
		}
		msgs = page(seq)
	default:
		http.Error(w, "invalid anchor", http.StatusBadRequest)
		return
	}

	out := make([]Squawk, 0, len(msgs))
	ids, froms, chans := h.ic.sessionEntries(r.Context(), msgs, &inst)
	for i, m := range msgs {
		at := m.At
		from := ids.party(froms[i])
		sq := Squawk{ID: m.ID, Author: from.Label, Body: intercom.DeliveredBody(m.Body), At: &at, ContentType: m.ContentType, From: &from, Parts: ids.parts(m.Parts)}
		if m.Channel != "" {
			ch := ids.party(chans[i])
			sq.Channel = &ch
			sq.ReplyTo = h.ic.replyTo(ids, inst, m.Channel)
		}
		if h.quiet != nil {
			if reply, ok := h.quiet.Quiet(actor.ID, m.Seq); ok {
				sq.Quiet = &QuietNote{Reply: reply}
			}
		}
		out = append(out, sq)
	}
	pageFirst, pageLast := "", ""
	if len(msgs) > 0 {
		pageFirst, pageLast = msgs[0].ID, msgs[len(msgs)-1].ID
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "read", "anchor", anchor, "dir", dir, "count", len(out))
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		Squawks         []Squawk `json:"squawks"`
		CommittedCursor string   `json:"committed_cursor"`
		PageFirst       string   `json:"page_first"`
		PageLast        string   `json:"page_last"`
	}{Squawks: out, CommittedCursor: inst.CommitCursor, PageFirst: pageFirst, PageLast: pageLast}); err != nil {
		h.log.Error("intercom: encode response failed", "actor", actor.ID, "error", err.Error())
	}
}

// ownWorkLog resolves read's channel — a channel id, or work:<key> — to the
// work log of inst's own unit, when inst is that log's current worker: the
// one channel a session may page beyond its inbox (its unit's history).
func (h *SquawksHandler) ownWorkLog(ctx context.Context, inst Instance, channel string) (Channel, bool) {
	log, ok := h.ic.TicketChannelOf(inst)
	if !ok || log.Worker != ident.ID(inst.ActorID) {
		return Channel{}, false
	}
	if h.ic.fullID(ctx, channel, ident.Channel) == string(log.ID) {
		return log, true
	}
	key, isWork := strings.CutPrefix(channel, "work:")
	if !isWork {
		return Channel{}, false
	}
	if u, ok := h.ic.jamUnit(log.ProjectID, key); ok {
		return log, u.Log == log.ID
	}
	conn, ok := h.ic.tracker(log.ProjectID)
	if !ok {
		return Channel{}, false
	}
	unit, ok := TicketUnit(h.store, conn, key)
	return log, ok && unit == log.Label
}

// handleCallIn calls someone into a channel the session is in (its home
// when channel is empty): 200 {channel, member}.
func (h *SquawksHandler) handleCallIn(w http.ResponseWriter, r *http.Request, actor Actor, inst Instance) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxSquawkBodyBytes)
	var req struct {
		Who     string `json:"who"`
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Who == "" {
		http.Error(w, "who required", http.StatusBadRequest)
		return
	}
	ch, who, err := h.ic.CallIn(Poster{ID: ident.ID(actor.ID), Session: &inst, Actor: &actor, ctx: r.Context()}, ident.ID(h.ic.fullID(r.Context(), req.Channel, ident.Channel)), req.Who)
	if !membershipError(w, err) {
		if err != nil {
			h.log.Error("intercom: call-in failed", "actor", actor.ID, "error", err.Error())
		}
		return
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "call-in", "channel", string(ch.ID), "member", string(who))
	ids := h.ic.sessionIDs(r.Context())
	chp, member := h.ic.ChannelParty(ch.ID), h.ic.PartyOf(who)
	ids.prefetch(append(partyIDs(chp), partyIDs(member)...))
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		Channel Party `json:"channel"`
		Member  Party `json:"member"`
	}{Channel: ids.party(chp), Member: ids.party(member)}); err != nil {
		h.log.Error("intercom: encode call-in response failed", "actor", actor.ID, "error", err.Error())
	}
}

// handleLeave takes the session out of a channel: 204.
func (h *SquawksHandler) handleLeave(w http.ResponseWriter, r *http.Request, actor Actor, _ Instance) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxSquawkBodyBytes)
	var req struct {
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Channel == "" {
		http.Error(w, "channel required", http.StatusBadRequest)
		return
	}
	err := h.ic.LeaveChannel(ident.ID(actor.ID), ident.ID(h.ic.fullID(r.Context(), req.Channel, ident.Channel)))
	if !membershipError(w, err) {
		if err != nil {
			h.log.Error("intercom: leave failed", "actor", actor.ID, "error", err.Error())
		}
		return
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "leave", "channel", req.Channel)
	w.WriteHeader(http.StatusNoContent)
}

// membershipError writes a membership verb's error as its status and
// reports whether there was none (true: carry on). An unexpected error is a
// 500, left to the caller to log.
func membershipError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrSendDenied):
		http.Error(w, "not allowed", http.StatusForbidden)
	case errors.Is(err, ErrSendUnresolved), errors.Is(err, ErrRemoved):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrFixedMembers):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, ErrSendNeedsTo):
		writeNoDefault(w)
	default:
		http.Error(w, "failed", http.StatusInternalServerError)
	}
	return false
}

// handleCommit advances the caller's durable commit cursor to up_to (POST
// /squawks/commit {"up_to": "<message id>"}). The session comes solely from
// the token, never the body. up_to resolves to its seq in either log first;
// an unknown id is a 400 and never advances anything.
func (h *SquawksHandler) handleCommit(w http.ResponseWriter, r *http.Request, actor Actor) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxSquawkBodyBytes)
	var req struct {
		UpTo string `json:"up_to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "up_to required", http.StatusBadRequest)
		return
	}
	if req.UpTo == "" {
		http.Error(w, "up_to required", http.StatusBadRequest)
		return
	}
	if !h.configured(w) {
		return
	}
	seq, ok := h.inbox.Log.SeqOf(req.UpTo)
	if !ok {
		http.Error(w, "unknown message id", http.StatusBadRequest)
		return
	}
	inst, err := h.store.AdvanceCommitCursor(actor.ID, req.UpTo, seq)
	if err != nil {
		http.Error(w, "no instance", http.StatusForbidden)
		return
	}
	h.log.Info("intercom", "actor", actor.ID, "op", "commit", "up_to", req.UpTo, "committed", inst.CommitCursor)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		CommittedCursor string `json:"committed_cursor"`
	}{CommittedCursor: inst.CommitCursor}); err != nil {
		h.log.Error("intercom: encode commit response failed", "actor", actor.ID, "error", err.Error())
	}
}
