package userui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/jam/sessionview"
)

// Mark-read takes the conversation's short id, as the app posts it.
func TestAPIReadShortID(t *testing.T) {
	e, p := fixture()
	if err := jam.AddPerson(e.st, "proj", jam.Human{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	bob, _ := e.st.LookupName(ident.User, "bob")
	pl, _ := e.Intercom.PlanPersonChat(bob, p.UserID)
	m, _ := e.Intercom.Post(pl, intercom.Squawk{From: bob, Body: "ping"})
	h := Handler(e.Deps, nil)
	short := e.short(t, string(m.Channel))
	if rec := apiPost(t, h, p, "/app/user/api/conversations/"+short+"/read", fmt.Sprintf(`{"seq":%d}`, m.Seq)); rec.Code != http.StatusNoContent {
		t.Fatalf("read by %s = %d %s", short, rec.Code, rec.Body)
	}
	if rr := decodeAs[RailResponse](t, apiGet(t, h, &p, "/app/user/api/rail")); rr.UnreadTotal != 0 {
		t.Errorf("after read by short id, unreadTotal = %d", rr.UnreadTotal)
	}
}

// Join, leave and call-in take the conversation's short id.
func TestAPIMembershipShortID(t *testing.T) {
	e, p := fixture()
	if err := jam.AddPerson(e.st, "proj", jam.Human{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	bob, _ := e.st.LookupName(ident.User, "bob")
	h := Handler(e.Deps, nil)
	base := "/app/user/api/conversations/" + e.short(t, engID)
	if rec := apiPost(t, h, p, base+"/call-in", `{"who":"user:`+string(bob)+`"}`); rec.Code != http.StatusNoContent || !isIn(e.st, e.room.ID, bob) {
		t.Fatalf("call-in by short id = %d %s", rec.Code, rec.Body)
	}
	if rec := apiPost(t, h, p, base+"/leave", `{}`); rec.Code != http.StatusNoContent || isIn(e.st, e.room.ID, p.UserID) {
		t.Fatalf("leave by short id = %d %s", rec.Code, rec.Body)
	}
	if rec := apiPost(t, h, p, base+"/join", `{}`); rec.Code != http.StatusNoContent || !isIn(e.st, e.room.ID, p.UserID) {
		t.Fatalf("join by short id = %d %s", rec.Code, rec.Body)
	}
}

// Resume takes the conversation's short id.
func TestResumeShortID(t *testing.T) {
	e, p, personal, standing, _ := sessionEnv(t)
	proj, _ := e.st.GetProject("proj")
	ch, err := e.st.CreateChannel(jam.Channel{ID: ident.New(ident.Channel), ProjectID: proj.ID, Kind: jam.SourceDM, Key: "mine", Label: "mine"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []ident.ID{ident.ID(personal.ActorID), ident.ID(standing.ActorID)} {
		if err := e.st.JoinChannel(ch.ID, m, 0); err != nil {
			t.Fatal(err)
		}
	}
	limit := fakeLimit{ch.ID: true}
	e.Deps.AgentLimit = limit
	if rec := resumeAPI(t, e, p, e.short(t, string(ch.ID)), false); rec.Code != http.StatusNoContent {
		t.Fatalf("resume by short id = %d %s", rec.Code, rec.Body)
	}
	if limit[ch.ID] {
		t.Error("still tripped after resume by short id")
	}
}

// Push focus takes the conversation's short id and records the full id.
func TestPushFocusShortID(t *testing.T) {
	e, p := fixture()
	f := push.NewFocus(nil)
	h := Handler(e.Deps, nil, WithPush(testVAPIDKey), WithPushFocus(f))
	if rec := pushDo(h, p, "POST", "/app/user/push/focus", `{"channel":"`+e.short(t, engID)+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("focus by short id = %d %s", rec.Code, rec.Body)
	}
	if !f.Focused(p.UserID, engID) {
		t.Error("focus by short id not recorded on the full id")
	}
}

// A Thinking feed opened by the session's short id stays open across
// keep-alives: its access re-check resolves the short id too.
func TestThinkingEventsShortIDStaysOpen(t *testing.T) {
	old := sessionview.KeepAlive
	sessionview.KeepAlive = 10 * time.Millisecond
	defer func() { sessionview.KeepAlive = old }()
	e, p, personal, store, _ := thinkEnv(t)
	appendText(t, store, personal.ActorID, 1, 1)
	srv := httptest.NewServer(asWho(Handler(e.Deps, nil), p))
	defer func() { srv.CloseClientConnections(); srv.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/app/user/session/"+e.short(t, personal.ActorID)+"/thinking/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("feed by short id = %d", resp.StatusCode)
	}
	rd := sseLines(resp.Body)
	var buf strings.Builder
	sseRead(t, rd, &buf, "id: "+thinkStream+":1")
	deadline := time.After(5 * time.Second)
	for alive := 0; alive < 3; {
		select {
		case l, ok := <-rd:
			if !ok {
				t.Fatal("the feed opened by short id ended at a keep-alive")
			}
			if strings.HasPrefix(l, ": keep-alive") {
				alive++
			}
		case <-deadline:
			t.Fatal("timed out waiting for keep-alives")
		}
	}
}

// A board's elements route takes its short id.
func TestBoardElementsShortID(t *testing.T) {
	e, p := fixture()
	e.Deps.Boards = jam.NewBoards(e.lg, e.Intercom)
	h := Handler(e.Deps, nil)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, jam.WithParticipant(req, p))
		return rec
	}
	rec := do("POST", "/app/user/api/boards", `{"channel":"`+engID+`","title":"Arch"}`)
	var c NewBoardResponse
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &c) != nil {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	short := e.short(t, c.Board)
	if rec := do("POST", "/app/user/boards/"+short+"/elements", `{"elements":[{"id":"r1","type":"rectangle","version":1,"versionNonce":1}]}`); rec.Code != http.StatusOK {
		t.Fatalf("merge by short id = %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/app/user/boards/"+short+"/elements?since=0", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"r1"`) {
		t.Fatalf("read by short id = %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/app/user/boards/"+c.Board+"/elements?since=0", ""); !strings.Contains(rec.Body.String(), `"r1"`) {
		t.Fatalf("read by full id = %s", rec.Body)
	}
}

// Revoking an app token takes its short id.
func TestAPIAppTokensDeleteShortID(t *testing.T) {
	e, p := fixture()
	tok := putAppToken(t, e.st, p.UserID, "VS Code", "", time.Now())
	var revoked []ident.ID
	h := Handler(e.Deps, nil, WithAppTokenRevoke(func(id ident.ID) { revoked = append(revoked, id) }))
	if rec := apiDelete(t, h, p, "/app/user/api/app-tokens/"+e.short(t, string(tok.ID))); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, ok := e.st.AppTokenByID(tok.ID); ok {
		t.Fatal("token kept after delete by short id")
	}
	if len(revoked) != 1 || revoked[0] != tok.ID {
		t.Fatalf("revoked %v", revoked)
	}
}

// shortCountingStore counts the store's short id lookups.
type shortCountingStore struct {
	jam.Store
	n atomic.Int32
}

func (s *shortCountingStore) ShortID(ctx context.Context, id ident.ID) (string, error) {
	s.n.Add(1)
	return s.Store.ShortID(ctx, id)
}

// Short ids never change, so the handler looks each up once.
func TestShortIDCached(t *testing.T) {
	e, _ := fixture()
	want := e.short(t, engID)
	cs := &shortCountingStore{Store: e.Deps.Store}
	e.Deps.Store = cs
	h := newHandler(e.Deps, nil)
	for i := range 3 {
		if got := h.shortID(t.Context(), engID); got != want {
			t.Fatalf("lookup %d = %q, want %q", i, got, want)
		}
	}
	if n := cs.n.Load(); n != 1 {
		t.Errorf("store looked up %d times, want 1 (cached)", n)
	}
}
