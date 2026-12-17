package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// sqFixture is the /squawks handler over the intercom fixture: each session
// is enrolled as an actor whose bearer is "tok-" + its id.
type sqFixture struct {
	*icFixture
	h      *SquawksHandler
	legacy *intercom.LegacyLog
	logbuf *bytes.Buffer
}

func newSqFixture(t *testing.T, addressing ...string) *sqFixture {
	t.Helper()
	f := &sqFixture{icFixture: newICFixture(t, addressing...), legacy: intercom.NewLegacyMemLog(), logbuf: &bytes.Buffer{}}
	for _, inst := range []Instance{f.ticket, f.personal, f.standing} {
		a := f.actor
		a.ID, a.TokenHash = inst.ActorID, HashToken("tok-"+inst.ActorID)
		if err := f.store.AddActor(a); err != nil {
			t.Fatal(err)
		}
	}
	f.h = NewSquawksHandler(f.store, f.ic, f.log, f.legacy, slog.New(slog.NewTextHandler(f.logbuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return f
}

func (f *sqFixture) do(method, path string, inst Instance, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if inst.ActorID != "" {
		req.Header.Set("Authorization", "Bearer tok-"+inst.ActorID)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

type sendResp struct {
	ID      string `json:"id"`
	Channel Party  `json:"channel"`
}

func (f *sqFixture) send(inst Instance, body string) (int, sendResp) {
	f.t.Helper()
	rec := f.do(http.MethodPost, "/squawks", inst, body)
	var r sendResp
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			f.t.Fatalf("decode send: %v", err)
		}
		// The wire's channel id is its short id (TestSquawksReadShowsShortIDs);
		// the tests compare full ids.
		if r.Channel.ID != "" {
			full, err := ResolveID(context.Background(), f.store, f.log, string(r.Channel.ID))
			if err != nil {
				f.t.Fatalf("send's channel %q: %v", r.Channel.ID, err)
			}
			r.Channel.ID = full
		}
	}
	return rec.Code, r
}

type readResp struct {
	Squawks         []Squawk `json:"squawks"`
	CommittedCursor string   `json:"committed_cursor"`
	PageFirst       string   `json:"page_first"`
	PageLast        string   `json:"page_last"`
}

func (f *sqFixture) read(inst Instance, query string) readResp {
	f.t.Helper()
	rec := f.do(http.MethodGet, "/squawks?"+query, inst, "")
	if rec.Code != http.StatusOK {
		f.t.Fatalf("read %q = %d %s", query, rec.Code, rec.Body)
	}
	var r readResp
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		f.t.Fatalf("decode read: %v", err)
	}
	return r
}

func bodiesOf(sq []Squawk) []string {
	out := make([]string, len(sq))
	for i, s := range sq {
		out[i] = s.Body
	}
	return out
}

// dmWith is the dm between a person and the session.
func (f *sqFixture) dmWith(inst Instance, from ident.ID) Channel {
	f.t.Helper()
	p, _ := f.ic.store.GetProject(inst.Project)
	ch, err := f.ic.chat(p, []ident.ID{from, ident.ID(inst.ActorID)})
	if err != nil {
		f.t.Fatal(err)
	}
	return ch
}

// reply posts body from a person to the session, in the dm between them.
func (f *sqFixture) reply(inst Instance, from ident.ID, body string) intercom.Squawk {
	f.t.Helper()
	ch := f.dmWith(inst, from)
	m, err := f.ic.PostTrusted(ch, intercom.Squawk{From: from, Body: body})
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func TestSquawksAuth(t *testing.T) {
	f := newSqFixture(t)
	if rec := f.do(http.MethodGet, "/squawks", Instance{}, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/squawks", Instance{ActorID: "nobody"}, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token = %d", rec.Code)
	}
	if err := f.store.RemoveInstance(f.standing.ActorID); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(http.MethodGet, "/squawks", f.standing, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("no instance = %d", rec.Code)
	}
	if rec := f.do(http.MethodDelete, "/squawks", f.ticket, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE = %d", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/squawks/commit", f.ticket, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET commit = %d", rec.Code)
	}
}

func TestSquawksSendValidation(t *testing.T) {
	f := newSqFixture(t)
	for body, want := range map[string]int{
		`{"body":""}`: http.StatusBadRequest,
		`not json`:    http.StatusBadRequest,
		`{"body":"x","content_type":"text/html"}`:                    http.StatusBadRequest,
		`{"body":"` + strings.Repeat("x", MaxSquawkBodyBytes) + `"}`: http.StatusRequestEntityTooLarge,
	} {
		if code, _ := f.send(f.ticket, body); code != want {
			t.Errorf("send %.40q = %d, want %d", body, code, want)
		}
	}
	unconfigured := NewSquawksHandler(f.store, nil, nil, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	f.h = unconfigured
	if code, _ := f.send(f.ticket, `{"body":"x"}`); code != http.StatusServiceUnavailable {
		t.Fatalf("send with no log = %d", code)
	}
	if rec := f.do(http.MethodGet, "/squawks", f.ticket, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("read with no log = %d", rec.Code)
	}
}

func TestSquawksSendDefaults(t *testing.T) {
	f := newSqFixture(t)
	// An older studio's send with no `to` goes to its default conversation:
	// a ticket session's log, a personal session's dm with its starter.
	code, r := f.send(f.ticket, `{"body":"status: working"}`)
	if code != http.StatusOK || r.ID == "" || r.Channel.Kind != "work" {
		t.Fatalf("ticket default = %d %+v", code, r)
	}
	code, r = f.send(f.personal, `{"body":"done?"}`)
	if code != http.StatusOK || r.Channel.Kind != "dm" {
		t.Fatalf("personal default = %d %+v", code, r)
	}
	if got := f.log.InboxSince(f.alice.ID, 0, 0); len(got) != 1 || got[0].Body != "done?" {
		t.Fatalf("alice's inbox = %+v", got)
	}
	if code, r = f.send(f.standing, `{"body":"hello?"}`); code != http.StatusBadRequest {
		t.Fatalf("standing default = %d %+v, want 400: it has no default conversation", code, r)
	}
}

// Under the turn-end rule a send names its conversation: no `to` is a 400,
// and a `to` still goes through.
func TestSquawksSendTurnRuleNeedsTo(t *testing.T) {
	f := newSqFixture(t, "user:alice")
	inst, _ := f.store.GetInstance(f.standing.ActorID)
	inst.TurnProtocol = sessionctx.TurnProtocolTurnRule
	if err := f.store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	rec := f.do(http.MethodPost, "/squawks", f.standing, `{"body":"hello?"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "needs a `to`") {
		t.Fatalf("no to = %d %s", rec.Code, rec.Body)
	}
	if code, r := f.send(f.standing, `{"body":"hi alice","to":"user:alice"}`); code != http.StatusOK || r.Channel.Kind != "dm" {
		t.Fatalf("to user = %d %+v", code, r)
	}
}

func TestSquawksSendAddressed(t *testing.T) {
	f := newSqFixture(t, "user:alice", "channel:eng")
	code, r := f.send(f.standing, `{"body":"hi alice","to":"user:alice"}`)
	if code != http.StatusOK || r.Channel.Kind != "dm" {
		t.Fatalf("to user = %d %+v", code, r)
	}
	if code, r := f.send(f.standing, `{"body":"hi room","to":"channel:eng"}`); code != http.StatusOK || r.Channel.ID != f.room.ID {
		t.Fatalf("to room = %d %+v", code, r)
	}
	for to, want := range map[string]int{
		"user:bob":      http.StatusForbidden,
		"user:nobody":   http.StatusForbidden, // not allowed in form: never tells whether bob or nobody exists
		"channel:ops":   http.StatusForbidden,
		"ticket:ACME-7": http.StatusForbidden,
		"alice":         http.StatusForbidden,
	} {
		if code, _ := f.send(f.standing, `{"body":"x","to":"`+to+`"}`); code != want {
			t.Errorf("to %q = %d, want %d", to, code, want)
		}
	}
	wide := newSqFixture(t, "user:*", "channel:*")
	if code, _ := wide.send(wide.standing, `{"body":"x","to":"user:nobody"}`); code != http.StatusNotFound {
		t.Fatalf("allowed but unknown = %d, want 404", code)
	}
	if code, _ := wide.send(wide.standing, `{"body":"x","to":"channel:ops"}`); code != http.StatusNotFound {
		t.Fatalf("allowed but unknown room = %d, want 404", code)
	}
}

func TestSquawksSendCarriesContentTypeAndNeverLogsSecrets(t *testing.T) {
	f := newSqFixture(t, "user:*")
	if code, _ := f.send(f.standing, `{"body":"secret body 2 * 3","to":"user:alice","content_type":"text/plain"}`); code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	if got := f.log.InboxSince(f.alice.ID, 0, 0); len(got) != 1 || got[0].ContentType != intercom.ContentPlain {
		t.Fatalf("logged = %+v", got)
	}
	f.do(http.MethodGet, "/squawks", Instance{ActorID: "some-other-secret"}, "")
	logs := f.logbuf.String()
	for _, secret := range []string{"tok-" + f.standing.ActorID, "some-other-secret", "secret body"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("%q leaked into the logs: %s", secret, logs)
		}
	}
}

func TestSquawksReadIsTheInbox(t *testing.T) {
	f := newSqFixture(t, "user:*")
	if code, _ := f.send(f.personal, `{"body":"question"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	m1 := f.reply(f.personal, f.alice.ID, "answer 1")
	f.reply(f.personal, f.alice.ID, "answer 2")
	f.reply(f.ticket, f.bob.ID, "someone else's")

	r := f.read(f.personal, "")
	if got := bodiesOf(r.Squawks); len(got) != 2 || got[0] != "answer 1" || got[1] != "answer 2" {
		t.Fatalf("inbox = %q (own sends and others' inboxes excluded)", got)
	}
	s := r.Squawks[0]
	if s.ID != m1.ID || s.Author != "alice" || s.From == nil || *s.From != (Party{ID: f.alice.ID, Kind: "user", Label: "alice"}) ||
		s.Channel == nil || s.Channel.Kind != "dm" || s.At == nil || s.ContentType != intercom.ContentMarkdown {
		t.Fatalf("entry = %+v (from %+v, channel %+v)", s, s.From, s.Channel)
	}
	if s.ReplyTo != "chat:user:alice" {
		t.Fatalf("reply_to = %q, want the dm with alice", s.ReplyTo)
	}
	if r.PageFirst != m1.ID {
		t.Fatalf("page_first = %q", r.PageFirst)
	}
	// An old client decodes the entry it always knew.
	var old struct {
		Squawks []struct {
			ID, Author, Body string
		} `json:"squawks"`
	}
	raw, _ := json.Marshal(r)
	if err := json.Unmarshal(raw, &old); err != nil || old.Squawks[0].Author != "alice" {
		t.Fatalf("old client view = %+v, %v", old, err)
	}
}

func TestSquawksQueueAnchorsAndCommit(t *testing.T) {
	f := newSqFixture(t)
	var ids []string
	for _, b := range []string{"1", "2", "3", "4"} {
		ids = append(ids, f.reply(f.personal, f.alice.ID, b).ID)
	}
	if got := bodiesOf(f.read(f.personal, "limit=2").Squawks); strings.Join(got, ",") != "1,2" {
		t.Fatalf("default page = %q", got)
	}
	rec := f.do(http.MethodPost, "/squawks/commit", f.personal, `{"up_to":"`+ids[1]+`"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ids[1]) {
		t.Fatalf("commit = %d %s", rec.Code, rec.Body)
	}
	cases := map[string]string{
		"":                       "3,4",
		"dir=backward":           "1", // strictly before the cursor
		"anchor=start&limit=1":   "1",
		"anchor=end&limit=1":     "4",
		"anchor=id&id=" + ids[2]: "4",
		"anchor=id&id=" + ids[2] + "&dir=backward": "1,2",
	}
	for q, want := range cases {
		if got := strings.Join(bodiesOf(f.read(f.personal, q).Squawks), ","); got != want {
			t.Errorf("read %q = %q, want %q", q, got, want)
		}
	}
	for q, want := range map[string]int{"anchor=id": 400, "anchor=id&id=nope": 400, "anchor=sideways": 400, "limit=0": 400, "limit=x": 400} {
		if rec := f.do(http.MethodGet, "/squawks?"+q, f.personal, ""); rec.Code != want {
			t.Errorf("read %q = %d, want %d", q, rec.Code, want)
		}
	}
	// Commit is monotonic, self-scoped, and refuses unknown ids.
	f.do(http.MethodPost, "/squawks/commit", f.personal, `{"up_to":"`+ids[0]+`"}`)
	if inst, _ := f.store.GetInstance(f.personal.ActorID); inst.CommitCursor != ids[1] {
		t.Fatalf("commit went backwards: %q", inst.CommitCursor)
	}
	if inst, _ := f.store.GetInstance(f.ticket.ActorID); inst.CommitCursor != "" {
		t.Fatal("another session's cursor moved")
	}
	for body, want := range map[string]int{`{"up_to":"nope"}`: 400, `{}`: 400, `x`: 400} {
		if rec := f.do(http.MethodPost, "/squawks/commit", f.personal, body); rec.Code != want {
			t.Errorf("commit %q = %d, want %d", body, rec.Code, want)
		}
	}
}

func TestSquawksReadLimitIsCapped(t *testing.T) {
	f := newSqFixture(t)
	ch := f.dmWith(f.personal, f.alice.ID)
	for range maxReadLimit + 5 {
		if _, err := f.ic.PostTrusted(ch, intercom.Squawk{From: f.alice.ID, Body: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.read(f.personal, "anchor=start&limit=100000").Squawks; len(got) != maxReadLimit {
		t.Fatalf("page = %d, want %d", len(got), maxReadLimit)
	}
}

// A session from before the cutover still reads (and commits past) the
// legacy replies it hadn't processed, ahead of its new ones.
func TestSquawksReadUnionsTheLegacyInbox(t *testing.T) {
	f := newSqFixture(t)
	old, err := f.legacy.Append(intercom.LegacySquawk{From: intercom.Target{Kind: "human", Ref: "alice"},
		To: []intercom.Target{{Kind: "actor", Ref: f.personal.ActorID}}, Body: "before the upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	f.log = intercom.NewMemLog(f.legacy) // the channel log continues the legacy one
	f.ic.lg = f.log
	f.h = NewSquawksHandler(f.store, f.ic, f.log, f.legacy, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	f.reply(f.personal, f.alice.ID, "after the upgrade")

	r := f.read(f.personal, "anchor=start")
	if got := strings.Join(bodiesOf(r.Squawks), ","); got != "before the upgrade,after the upgrade" {
		t.Fatalf("inbox = %q", got)
	}
	if s := r.Squawks[0]; s.Channel != nil || s.Author != "alice" || s.From.Kind != "user" {
		t.Fatalf("legacy entry = %+v", s)
	}
	if rec := f.do(http.MethodPost, "/squawks/commit", f.personal, `{"up_to":"`+old.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("commit a legacy id = %d", rec.Code)
	}
	if got := bodiesOf(f.read(f.personal, "").Squawks); len(got) != 1 || got[0] != "after the upgrade" {
		t.Fatalf("after commit = %q", got)
	}
	if got := bodiesOf(f.read(f.personal, "anchor=end&dir=backward&limit=5").Squawks); len(got) != 2 {
		t.Fatalf("backward from the end = %q", got)
	}
}

func TestSquawksTargets(t *testing.T) {
	f := newSqFixture(t, "user:*", "channel:*")
	rec := f.do(http.MethodGet, "/squawks/targets", f.ticket, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("targets = %d", rec.Code)
	}
	var r struct {
		Targets []targetOut `json:"targets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, t := range r.Targets {
		got[t.Target] = true
	}
	for _, want := range []string{"work:ACME-7", "user:alice", "user:bob"} {
		if !got[want] {
			t.Errorf("targets lack %q: %+v", want, r.Targets)
		}
	}
	if got["user:carol"] {
		t.Error("a non-member is no target")
	}
}

// A personal session may always message the person who started it, so its
// targets list them whatever its addressing.
func TestSquawksTargetsListTheStarter(t *testing.T) {
	f := newSqFixture(t)
	rec := f.do(http.MethodGet, "/squawks/targets", f.personal, "")
	var r struct {
		Targets []targetOut `json:"targets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &r); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("targets = %d %v", rec.Code, err)
	}
	if len(r.Targets) != 1 || r.Targets[0] != (targetOut{Target: "user:alice", Kind: "user", Name: "alice"}) {
		t.Fatalf("targets = %+v, want only the starter", r.Targets)
	}
}

func TestSquawksCallInAndLeave(t *testing.T) {
	f := newSqFixture(t, "user:*", "session:*")
	rec := f.do(http.MethodPost, "/squawks/call-in", f.ticket, `{"who":"user:bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("call-in = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Channel Party `json:"channel"`
		Member  Party `json:"member"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Channel.Kind != "work" || out.Member.ID != f.bob.ID || out.Member.Kind != "user" {
		t.Fatalf("call-in response = %+v, %v", out, err)
	}
	chat, err := f.ic.chat(f.project, []ident.ID{ident.ID(f.ticket.ActorID), f.alice.ID})
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]int{
		`not json`:             http.StatusBadRequest,
		`{"who":""}`:           http.StatusBadRequest,
		`{"who":"user:carol"}`: http.StatusNotFound, // not a member of the project
		`{"who":"pigeon:x"}`:   http.StatusForbidden,
		`{"who":"user:bob","channel":"` + string(chat.ID) + `"}`:      http.StatusConflict,
		`{"who":"user:bob","channel":"chn_01j9q3zzzzzzzzzzzzzzzzzz"}`: http.StatusForbidden,
	} {
		if rec := f.do(http.MethodPost, "/squawks/call-in", f.ticket, body); rec.Code != want {
			t.Errorf("call-in %s = %d, want %d (%s)", body, rec.Code, want, rec.Body)
		}
	}
	if rec := f.do(http.MethodPost, "/squawks/call-in", f.personal, `{"who":"user:bob"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("call-in with no unit and no channel = %d, want 400", rec.Code)
	}
	// A session leaves a room it was called into, never its unit's log.
	if err := f.store.JoinChannel(f.room.ID, f.alice.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.ic.CallIn(Poster{ID: f.alice.ID}, f.room.ID, "session:"+f.ticket.ActorID); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(http.MethodPost, "/squawks/leave", f.ticket, `{"channel":"`+string(f.room.ID)+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("leave = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodPost, "/squawks/leave", f.ticket, `{"channel":"`+string(out.Channel.ID)+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("leave its own log = %d", rec.Code)
	}
	if rec := f.do(http.MethodPost, "/squawks/leave", f.ticket, `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("leave without channel = %d", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/squawks/call-in", f.ticket, ``); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET call-in = %d", rec.Code)
	}
}

// An auto post (a cove posting a session's turn-end text) carries exactly
// one turn-end part.
func TestSquawksAutoPostMarked(t *testing.T) {
	f := newSqFixture(t)
	code, r := f.send(f.personal, `{"body":"Done.","auto":true}`)
	if code != http.StatusOK || r.ID == "" {
		t.Fatalf("auto post = %d %+v", code, r)
	}
	got := f.log.ChannelBefore(r.Channel.ID, 0, 1)
	if len(got) != 1 || len(got[0].Parts) != 1 || got[0].Parts[0].Type != intercom.TurnEndPartType || !intercom.IsTurnEnd(got[0]) {
		t.Fatalf("stored = %+v", got)
	}
}

// An auto post repeating, trimmed, what the session posted in the same
// channel within ten minutes is skipped: the agent `send`s its reply and
// then ends its turn with it. Later, or elsewhere, it posts.
func TestSquawksAutoPostSkipsDuplicate(t *testing.T) {
	f := newSqFixture(t, "channel:eng")
	code, r := f.send(f.personal, `{"body":"Hi"}`)
	if code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	rec := f.do(http.MethodPost, "/squawks", f.personal, `{"body":"  Hi\n","auto":true}`)
	var skip struct {
		ID      string `json:"id"`
		Skipped bool   `json:"skipped"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &skip); rec.Code != http.StatusOK || err != nil || !skip.Skipped || skip.ID != "" {
		t.Fatalf("duplicate auto post = %d %s", rec.Code, rec.Body)
	}
	if got := f.log.ChannelBefore(r.Channel.ID, 0, 0); len(got) != 1 {
		t.Fatalf("channel holds %d squawks, want 1", len(got))
	}
	if code, r2 := f.send(f.personal, `{"body":"Hi","auto":true,"to":"channel:eng"}`); code != http.StatusOK || r2.ID == "" {
		t.Fatalf("auto post to another channel = %d %+v", code, r2)
	}
	f.h.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if code, r2 := f.send(f.personal, `{"body":"Hi","auto":true}`); code != http.StatusOK || r2.ID == "" {
		t.Fatalf("auto post after ten minutes = %d %+v", code, r2)
	}
}

func TestSquawksAutoPostRepeatedAnswerPosts(t *testing.T) {
	f := newSqFixture(t, "channel:eng")
	// The same short answer at two turn ends is two replies, not a duplicate.
	for i := range 2 {
		if code, r := f.send(f.personal, `{"body":"Done.","auto":true}`); code != http.StatusOK || r.ID == "" {
			t.Fatalf("auto post %d = %d %+v", i, code, r)
		}
	}
}

// worker:<key> with no current worker is a 409 no-worker; with one, a dm.
func TestSquawksSendToWorker(t *testing.T) {
	f := newSqFixture(t, "ticket:*", "session:*")
	rec := f.do(http.MethodPost, "/squawks", f.standing, `{"body":"hi","to":"worker:ACME-7"}`)
	if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != `{"error":"no-worker"}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("no worker = %d %q", rec.Code, rec.Body)
	}
	rec = f.do(http.MethodPost, "/squawks/ask", f.standing, `{"question":"q?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}],"to":"worker:ACME-7"}`)
	if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != `{"error":"no-worker"}` {
		t.Fatalf("ask with no worker = %d %q", rec.Code, rec.Body)
	}
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	code, r := f.send(f.standing, `{"body":"hi","to":"worker:ACME-7"}`)
	if code != http.StatusOK || r.Channel.Kind != "dm" {
		t.Fatalf("to the worker = %d %+v", code, r)
	}
	if code, r := f.send(f.standing, `{"body":"hi","to":"work:ACME-7"}`); code != http.StatusOK || r.Channel.Kind != "work" {
		t.Fatalf("to the log = %d %+v", code, r)
	}
}

// send's mentions name session members of the conversation; the post
// records them (and the body's @<label>s). One that names no session member
// is refused with 400.
func TestSquawksSendMentions(t *testing.T) {
	f := newSqFixture(t, "channel:eng")
	if err := f.store.JoinChannel(f.room.ID, ident.ID(f.ticket.ActorID), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.store.JoinChannel(f.room.ID, f.bob.ID, 0); err != nil {
		t.Fatal(err)
	}
	code, r := f.send(f.standing, `{"body":"over to you, @bob","to":"channel:eng","mentions":["session:`+f.ticket.ActorID+`"]}`)
	if code != http.StatusOK {
		t.Fatalf("send with mentions = %d", code)
	}
	var got []ident.ID
	for _, m := range f.log.ChannelBefore(f.room.ID, 0, 0) {
		if m.ID == r.ID {
			got = intercom.Mentions(m)
		}
	}
	if want := ids(f.bob, f.ticket); !slices.Equal(got, want) {
		t.Fatalf("mentions = %v, want %v", got, want)
	}
	for _, bad := range []string{`["session:nobody"]`, `["user:bob"]`, `["session:` + f.personal.ActorID + `"]`} {
		if code, _ := f.send(f.standing, `{"body":"x","to":"channel:eng","mentions":`+bad+`}`); code != http.StatusBadRequest {
			t.Errorf("mentions %s = %d, want 400", bad, code)
		}
	}
}

// A unit's new worker reads its work log from the start — entries posted
// before it joined — with read's channel; the old worker, and a session that
// is no worker, can't. The read wakes no one and moves no cursor.
func TestSquawksReadWorkLogHistory(t *testing.T) {
	f := newSqFixture(t)
	f.ticket.RaisedAt = time.Unix(1000, 0)
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.send(f.ticket, `{"body":"first try: in review","to":"work:ACME-7"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	log := f.workLog()
	if _, err := f.ic.PostTrusted(log, intercom.Squawk{From: f.alice.ID, Body: "please also fix the docs"}); err != nil {
		t.Fatal(err)
	}
	next := f.ticket
	next.ActorID = string(ident.New(ident.Session))
	next.RaisedAt = time.Unix(2000, 0)
	if err := f.store.PutInstance(next); err != nil {
		t.Fatal(err)
	}
	a := f.actor
	a.ID, a.TokenHash = next.ActorID, HashToken("tok-"+next.ActorID)
	if err := f.store.AddActor(a); err != nil {
		t.Fatal(err)
	}
	tail, _ := f.log.TailSeq()
	f.tail = tail
	if err := f.ic.SetUp(next); err != nil {
		t.Fatal(err)
	}
	if got := bodiesOf(f.read(next, "").Squawks); len(got) != 0 {
		t.Fatalf("new worker's inbox = %q, want empty (it joined at the tail)", got)
	}
	for q, want := range map[string]string{
		"channel=" + string(log.ID) + "&anchor=start": "first try: in review,please also fix the docs",
		"channel=work:ACME-7":                         "first try: in review,please also fix the docs", // from the start by default
		"channel=work:ACME-7&anchor=end&limit=1":      "please also fix the docs",
	} {
		r := f.read(next, q)
		if got := strings.Join(bodiesOf(r.Squawks), ","); got != want {
			t.Fatalf("read %q = %q, want %q", q, got, want)
		}
		if r.Squawks[0].Channel == nil || r.Squawks[0].Channel.ID != ident.ID(f.shortOf(string(log.ID))) {
			t.Fatalf("read %q entry channel = %+v", q, r.Squawks[0].Channel)
		}
	}
	first := f.read(next, "channel=work:ACME-7&anchor=start&limit=1").Squawks[0].ID
	if got := bodiesOf(f.read(next, "channel=work:ACME-7&anchor=id&id="+first).Squawks); len(got) != 1 || got[0] != "please also fix the docs" {
		t.Fatalf("paging by id = %q", got)
	}
	// Reading appended nothing (no wake) and moved no cursor.
	if after, _ := f.log.TailSeq(); after != tail {
		t.Fatalf("log tail moved %d → %d", tail, after)
	}
	for _, inst := range []Instance{f.ticket, next} {
		if got, _ := f.store.GetInstance(inst.ActorID); got.CommitCursor != "" || got.CommitSeq != inst.CommitSeq {
			t.Fatalf("%s's cursor moved: %q/%d", inst.ActorID, got.CommitCursor, got.CommitSeq)
		}
	}
	// Only the unit's current worker may; other channels keep today's rules.
	for _, c := range []struct {
		inst Instance
		q    string
		want int
	}{
		{f.ticket, "channel=" + string(log.ID), http.StatusForbidden},   // the old worker
		{f.standing, "channel=" + string(log.ID), http.StatusForbidden}, // no worker at all
		{f.standing, "channel=work:ACME-7", http.StatusForbidden},
		{next, "channel=" + string(f.room.ID) + "&anchor=start", http.StatusForbidden},
		{next, "channel=work:ACME-8", http.StatusForbidden},
		{next, "channel=work:ACME-7&anchor=cursor", http.StatusBadRequest},
	} {
		if rec := f.do(http.MethodGet, "/squawks?"+c.q, c.inst, ""); rec.Code != c.want {
			t.Errorf("%s read %q = %d, want %d", c.inst.ActorID, c.q, rec.Code, c.want)
		}
	}
}

// A leading !! is stripped from what a session reads (the wake batch is fetched
// the same way), never from the stored message.
func TestSquawksReadStripsBypass(t *testing.T) {
	f := newSqFixture(t)
	ch := f.dmWith(f.personal, f.alice.ID)
	bodies := []struct{ stored, ct, want string }{
		{"!! look now", "", "look now"},
		{" \n\t!! indented", "", " \n\tindented"},
		{"!! plain *text*", intercom.ContentPlain, "plain *text*"},
		{"!!", "", ""},
		{"no !! bypass", "", "no !! bypass"},
	}
	var ids []string
	for _, b := range bodies {
		m, err := f.ic.PostTrusted(ch, intercom.Squawk{From: f.alice.ID, Body: b.stored, ContentType: b.ct})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	want := make([]string, len(bodies))
	for i, b := range bodies {
		want[i] = b.want
	}
	for _, c := range []struct {
		name, q string
		want    []string
	}{
		{"batch", "limit=21", want}, // as a wake fetches its batch
		{"read", "", want},
		{"read start", "anchor=start", want},
		{"read from id", "anchor=id&id=" + ids[1], want[2:]},
		{"read backward", "anchor=id&id=" + ids[2] + "&dir=backward", want[:2]},
	} {
		r := f.read(f.personal, c.q)
		if got := bodiesOf(r.Squawks); len(got) != len(c.want) || strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: bodies = %q, want %q", c.name, got, c.want)
		}
	}
	if r := f.read(f.personal, "anchor=id&id="+ids[1]); r.Squawks[0].ContentType != intercom.ContentPlain {
		t.Errorf("plain entry content type = %q", r.Squawks[0].ContentType)
	}
	// The stored messages keep the !!, as typed.
	stored := f.log.ChannelSince(ch.ID, 0, 10)
	if len(stored) != len(bodies) {
		t.Fatalf("stored %d messages, want %d", len(stored), len(bodies))
	}
	for i, m := range stored {
		if m.Body != bodies[i].stored {
			t.Errorf("stored body %d = %q, want %q", i, m.Body, bodies[i].stored)
		}
	}
}
