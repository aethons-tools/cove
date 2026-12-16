package userui

import (
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// short is id's short id in the env's stores.
func (e *env) short(t *testing.T, id string) string {
	t.Helper()
	s, err := jam.ShortID(t.Context(), e.st, e.lg, ident.ID(id))
	if err != nil {
		t.Fatalf("short id of %s: %v", id, err)
	}
	return s
}

// A conversation's route takes its full id or its short id, in any case;
// its JSON carries both. A short id no channel has is 404, as a missing full
// id is.
func TestAPIConversationShortID(t *testing.T) {
	e, p := fixture()
	h := Handler(e.Deps, nil)
	short := e.short(t, engID)
	if short != "chn_aa0001" {
		t.Fatalf("the room's short id = %q, want chn_aa0001 (the first channel)", short)
	}
	for _, id := range []string{engID, short, strings.ToUpper(short)} {
		rec := apiGet(t, h, &p, "/app/user/api/conversations/"+id)
		c := decodeAs[Conversation](t, rec)
		if c.ChannelID != engID || c.ShortChannelID != short {
			t.Errorf("GET %s: channel %q short %q, want %q %q", id, c.ChannelID, c.ShortChannelID, engID, short)
		}
		if !strings.Contains(rec.Body.String(), `"channelId":"`+engID+`","short_channelId":"`+short+`"`) {
			t.Errorf("GET %s: JSON lacks both ids: %s", id, rec.Body)
		}
	}
	for _, id := range []string{"chn_zz9999", "ses_aa0001"} {
		if rec := apiGet(t, h, &p, "/app/user/api/conversations/"+id); rec.Code != 404 {
			t.Errorf("GET %s = %d, want 404", id, rec.Code)
		}
	}
	// The rail's ?c= (the open conversation) takes a short id too.
	rail := decodeAs[RailResponse](t, apiGet(t, h, &p, "/app/user/api/rail?c="+short))
	if len(rail.Me) == 0 || rail.Me[0].ID != engID || rail.Me[0].ShortID != short || !rail.Me[0].Selected {
		t.Errorf("rail ?c=%s: me = %+v", short, rail.Me)
	}
}

// A session's routes take its short id; its head carries both ids of the
// session and of its conversation.
func TestAPISessionShortID(t *testing.T) {
	e, p, personal, _, _ := sessionEnv(t)
	home, err := e.homeCh(personal)
	if err != nil {
		t.Fatal(err)
	}
	short := e.short(t, personal.ActorID)
	for _, id := range []string{personal.ActorID, short} {
		hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", id, "", false))
		if hd.ID != personal.ActorID || hd.ShortID != short || hd.Channel != string(home.ID) || hd.ShortChannel != e.short(t, string(home.ID)) {
			t.Errorf("GET sessions/%s = id %q %q, channel %q %q", id, hd.ID, hd.ShortID, hd.Channel, hd.ShortChannel)
		}
		if a := decodeAs[SessionActivity](t, sessAPI(t, e, p, "GET", id+"/activity", "", false)); a.Ended {
			t.Errorf("GET sessions/%s/activity: ended", id)
		}
	}
	if rec := sessAPI(t, e, p, "GET", "ses_zz9999", "", false); rec.Code != 404 {
		t.Errorf("GET sessions/ses_zz9999 = %d, want 404", rec.Code)
	}
}

// A session's view links by its short id; an id without one stays whole.
func TestSessionViewPathShortID(t *testing.T) {
	e, _, personal, _, _ := sessionEnv(t)
	h := newHandler(e.Deps, nil)
	if got, want := h.sessionViewPath(t.Context(), ident.ID(personal.ActorID)), "/app/user/s/"+e.short(t, personal.ActorID); got != want {
		t.Errorf("view = %q, want %q", got, want)
	}
	other := ident.New(ident.Session)
	if got, want := h.sessionViewPath(t.Context(), other), "/app/user/s/"+string(other); got != want {
		t.Errorf("view of an unknown session = %q, want %q", got, want)
	}
}
