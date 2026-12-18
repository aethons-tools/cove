package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/blobstore"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// A reply_to names people and sessions by name (ids.md#names-on-screen): a
// person by name, a session by its label, and one whose label another live
// session shares, or that has none, by its short id. A send to it lands in
// the same conversation.
func TestReplyToNamesPeopleAndSessions(t *testing.T) {
	f := newICFixture(t, "user:*", "session:*")
	f.standing.Name = "spider"
	if err := f.store.PutInstance(f.standing); err != nil {
		t.Fatal(err)
	}
	group := f.mustPlan(f.personal, "chat:user:alice,session:spider").Channel
	dm := f.mustPlan(f.standing, "chat:session:"+f.personal.ActorID).Channel
	for _, c := range []struct {
		self Instance
		ch   Channel
		want string
	}{
		{f.personal, group, "chat:user:alice,session:spider"},
		{f.standing, group, "chat:user:alice,session:" + f.shortOf(f.personal.ActorID)}, // personal has no label
		{f.personal, dm, "chat:session:spider"},
	} {
		to := f.ic.ReplyTo(c.self, c.ch.ID)
		if !slices.Equal(splitChat(to), splitChat(c.want)) {
			t.Errorf("ReplyTo(%s, %s) = %q, want %q", c.self.ActorID, c.ch.Kind, to, c.want)
			continue
		}
		if pl, err := f.plan(c.self, to); err != nil || pl.Channel.ID != c.ch.ID {
			t.Errorf("send to %q = %+v, %v; want channel %s", to, pl.Channel, err, c.ch.ID)
		}
	}

	// Another live session takes the label: spider is its short id now, and
	// a reply still lands in the dm.
	twin := Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Name: "spider", Phase: PhaseLive}
	if err := f.store.PutInstance(twin); err != nil {
		t.Fatal(err)
	}
	want := "chat:session:" + f.shortOf(f.standing.ActorID)
	if to := f.ic.ReplyTo(f.personal, dm.ID); to != want {
		t.Fatalf("ReplyTo with a shared label = %q, want %q", to, want)
	}
	if pl, err := f.plan(f.personal, want); err != nil || pl.Channel.ID != dm.ID {
		t.Fatalf("send to %q = %+v, %v; want channel %s", want, pl.Channel, err, dm.ID)
	}
}

// A read entry shows short ids: from.id, the channel's id and an
// attachment's ref; a session with no label, and an account, are labelled
// by their short id, in from and in a dm's member list.
func TestSquawksReadShowsShortIDs(t *testing.T) {
	f := newSqFixture(t, "session:*")
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	ref := f.upload(f.personal, "hello")
	rec := f.do(http.MethodPost, "/squawks", f.personal, `{"to":"session:`+f.standing.ActorID+`","body":"see this","attachments":["`+ref+`"]}`)
	var sent sendResp
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	dm := f.mustPlan(f.personal, "session:"+f.standing.ActorID).Channel
	if sent.Channel.ID != ident.ID(f.shortOf(string(dm.ID))) {
		t.Fatalf("send's channel id = %q, want the dm's short id", sent.Channel.ID)
	}
	r := f.read(f.standing, "")
	got := r.Squawks[len(r.Squawks)-1]
	short := f.shortOf(f.personal.ActorID)
	switch {
	case got.From == nil || got.From.ID != ident.ID(short) || got.From.Label != short || got.Author != short:
		t.Errorf("from = %+v, author %q; want id and label %s", got.From, got.Author, short)
	case got.Channel == nil || got.Channel.ID != ident.ID(f.shortOf(string(dm.ID))):
		t.Errorf("channel = %+v, want the dm's short id", got.Channel)
	case strings.Contains(got.Channel.Label, f.personal.ActorID) || !strings.Contains(got.Channel.Label, short):
		t.Errorf("channel label = %q, want %s for the unlabelled member", got.Channel.Label, short)
	case len(got.Parts) != 1 || got.Parts[0].Ref != f.shortOf(ref):
		t.Errorf("parts = %+v, want ref %s", got.Parts, f.shortOf(ref))
	case got.ReplyTo != "chat:session:"+short:
		t.Errorf("reply_to = %q", got.ReplyTo)
	}
	// The log keeps full ids.
	if in := f.log.InboxSince(ident.ID(f.standing.ActorID), 0, 0); in[len(in)-1].Parts[0].Ref != ref || in[len(in)-1].From != ident.ID(f.personal.ActorID) {
		t.Fatalf("the log holds %+v", in[len(in)-1])
	}

	acc, err := f.store.UpsertAccount(Account{ConnectionID: f.tracker.ID, ServiceUID: "u1", Handle: "alice-gh"})
	if err != nil {
		t.Fatal(err)
	}
	if p := f.ic.sessionIDs(context.Background()).party(f.ic.PartyOf(acc.ID)); p.ID != ident.ID(f.shortOf(string(acc.ID))) || p.Label != string(p.ID) {
		t.Fatalf("an account = %+v, want its short id as id and label", p)
	}
}

// fetch's ref takes a short id, and the download names its short id for the
// file; one no attachment has is not found, with no name.
func TestSquawksBlobTakesAShortID(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	f.defaultGroup(f.standing, f.alice.ID)
	ref := f.upload(f.standing, "line 1\n")
	if code, _ := f.send(f.standing, `{"attachments":["`+ref+`"]}`); code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	short := f.shortOf(ref)
	for _, in := range []string{short, strings.ToUpper(short), ref} {
		rec := f.do(http.MethodGet, "/squawks/blobs/"+in, f.standing, "")
		if rec.Code != http.StatusOK || rec.Body.String() != "line 1\n" || rec.Header().Get(ShortIDHeader) != short {
			t.Errorf("GET blobs/%s = %d %q, %s %q", in, rec.Code, rec.Body, ShortIDHeader, rec.Header().Get(ShortIDHeader))
		}
	}
	for _, c := range []struct {
		inst Instance
		ref  string
	}{{f.standing, "blb_zz9999"}, {f.ticket, short}} {
		rec := f.do(http.MethodGet, "/squawks/blobs/"+c.ref, c.inst, "")
		if rec.Code != http.StatusNotFound || rec.Header().Get(ShortIDHeader) != "" {
			t.Errorf("GET blobs/%s by %s = %d, %s %q; want 404 and none", c.ref, c.inst.ActorID, rec.Code, ShortIDHeader, rec.Header().Get(ShortIDHeader))
		}
	}
	// A lookup that fails, not for want of a blob with the short id, is 500:
	// it says nothing of whether the blob exists.
	f.ic.lg = shortIDFailLog{f.log}
	if rec := f.do(http.MethodGet, "/squawks/blobs/"+short, f.standing, ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET blobs/%s with the lookup failing = %d, want 500", short, rec.Code)
	}
}

// shortIDFailLog is an intercom store whose short id lookups fail.
type shortIDFailLog struct{ intercom.Store }

func (shortIDFailLog) ResolveID(context.Context, string) (ident.ID, error) {
	return "", errors.New("connection reset")
}

// The board tools take a board's short id, and show short ids.
func TestSquawksBoardsTakeShortIDs(t *testing.T) {
	f := newSqFixture(t)
	group := f.defaultGroup(f.standing, f.alice.ID)
	f.h.SetBoards(NewBoards(f.log, f.ic))
	rec := f.do(http.MethodPost, "/squawks/boards", f.standing, `{"title":"Arch"}`)
	var c struct {
		BoardID string `json:"board_id"`
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &c); rec.Code != http.StatusCreated || err != nil || !ident.IsShort(c.BoardID) || c.Channel != f.shortOf(string(group.ID)) {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	board, err := f.store.ResolveID(t.Context(), c.Channel) // the channel's; the board's is the intercom's
	if err != nil || board != group.ID {
		t.Fatalf("channel %s = %s, %v", c.Channel, board, err)
	}
	if rec := f.do(http.MethodPost, "/squawks/boards/"+strings.ToUpper(c.BoardID)+"/apply", f.standing, `{"ops":[{"op":"add","type":"rectangle","id":"api","x":0,"y":0,"text":"API"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodGet, "/squawks/boards/"+c.BoardID+"/read", f.standing, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"text":"API"`) {
		t.Fatalf("read = %d %s", rec.Code, rec.Body)
	}
	rec = f.do(http.MethodGet, "/squawks/boards/"+c.BoardID+"/snapshot.png", f.standing, "")
	if rec.Code != http.StatusOK || rec.Header().Get(ShortIDHeader) != c.BoardID {
		t.Fatalf("snapshot = %d, %s %q", rec.Code, ShortIDHeader, rec.Header().Get(ShortIDHeader))
	}
	if rec := f.do(http.MethodGet, "/squawks/boards/"+c.BoardID+"/snapshot.png", f.ticket, ""); rec.Code != http.StatusNotFound || rec.Header().Get(ShortIDHeader) != "" {
		t.Fatalf("outsider snapshot = %d", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/squawks/boards/brd_zz9999/read", f.standing, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("no such board = %d", rec.Code)
	}
	rec = f.do(http.MethodGet, "/squawks/boards", f.standing, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"board_id":"`+c.BoardID+`"`) || !strings.Contains(rec.Body.String(), `"id":"`+c.Channel+`"`) {
		t.Fatalf("boards = %d %s", rec.Code, rec.Body)
	}
}

// call_in, leave and read's channel take a channel's short id.
func TestSquawksChannelArgsTakeShortIDs(t *testing.T) {
	f := newSqFixture(t, "user:*", "session:*")
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	log, _ := f.ic.TicketChannelOf(f.ticket)
	if _, err := f.ic.PostTrusted(log, intercom.Squawk{From: f.alice.ID, Body: "first"}); err != nil {
		t.Fatal(err)
	}
	logShort := f.shortOf(string(log.ID))
	if r := f.read(f.ticket, "channel="+logShort); len(r.Squawks) == 0 || r.Squawks[0].Body != "first" {
		t.Fatalf("read channel=%s = %+v", logShort, r.Squawks)
	}
	rec := f.do(http.MethodPost, "/squawks/call-in", f.ticket, `{"who":"user:bob","channel":"`+strings.ToUpper(logShort)+`"}`)
	var out struct {
		Channel Party `json:"channel"`
		Member  Party `json:"member"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || out.Channel.ID != ident.ID(logShort) || out.Member.Label != "bob" {
		t.Fatalf("call-in = %d %s", rec.Code, rec.Body)
	}
	if err := f.store.JoinChannel(f.room.ID, f.alice.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.ic.CallIn(Poster{ID: f.alice.ID}, f.room.ID, "session:"+f.ticket.ActorID); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(http.MethodPost, "/squawks/leave", f.ticket, `{"channel":"`+f.shortOf(string(f.room.ID))+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("leave by short id = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodPost, "/squawks/leave", f.ticket, `{"channel":"chn_zz9999"}`); rec.Code == http.StatusNoContent || rec.Code/100 == 5 {
		t.Fatalf("leave a channel no one has = %d", rec.Code)
	}
}

// countingShorts counts the short id lookups made through a store or a log.
type countingShorts struct {
	one, many *int
}

func (c countingShorts) shortID()  { *c.one++ }
func (c countingShorts) shortIDs() { *c.many++ }

type countingStore struct {
	Store
	countingShorts
}

func (s countingStore) ShortID(ctx context.Context, id ident.ID) (string, error) {
	s.shortID()
	return s.Store.ShortID(ctx, id)
}

func (s countingStore) ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	s.shortIDs()
	return s.Store.ShortIDs(ctx, ids)
}

type countingLog struct {
	intercom.Store
	countingShorts
}

func (l countingLog) ShortID(ctx context.Context, id ident.ID) (string, error) {
	l.shortID()
	return l.Store.ShortID(ctx, id)
}

func (l countingLog) ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	l.shortIDs()
	return l.Store.ShortIDs(ctx, ids)
}

// A read of many entries looks their short ids up at once: authors,
// channels, attachments and the members a reply_to names cost a bounded
// number of lookups however many entries there are, and each entry still
// shows its short ids.
func TestSquawksReadLooksUpShortIDsAtOnce(t *testing.T) {
	f := newSqFixture(t, "session:*")
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	const senders = 40
	type sent struct {
		from Instance
		ref  string
	}
	var all []sent
	for range senders {
		inst := Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Phase: PhaseLive}
		if err := f.store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		a := f.actor
		a.ID, a.TokenHash = inst.ActorID, HashToken("tok-"+inst.ActorID)
		if err := f.store.AddActor(a); err != nil {
			t.Fatal(err)
		}
		ref := f.upload(inst, "hello")
		if rec := f.do(http.MethodPost, "/squawks", inst, `{"to":"session:`+f.standing.ActorID+`","body":"see this","attachments":["`+ref+`"]}`); rec.Code != http.StatusOK {
			t.Fatalf("send = %d %s", rec.Code, rec.Body)
		}
		all = append(all, sent{inst, ref})
	}

	var one, many int
	c := countingShorts{&one, &many}
	f.ic.store, f.ic.lg = countingStore{f.store, c}, countingLog{f.log, c}
	r := f.read(f.standing, "anchor=start&limit=500")
	if len(r.Squawks) < senders {
		t.Fatalf("read %d entries, want at least %d", len(r.Squawks), senders)
	}
	if one != 0 || many > 2 {
		t.Errorf("a read of %d entries made %d single and %d bulk short id lookups; want none and at most 2", len(r.Squawks), one, many)
	}

	got := r.Squawks[len(r.Squawks)-senders:]
	for i, s := range all {
		short := f.shortOf(s.from.ActorID)
		switch sq := got[i]; {
		case sq.From == nil || sq.From.ID != ident.ID(short) || sq.Author != short:
			t.Errorf("entry %d from = %+v, author %q; want %s", i, sq.From, sq.Author, short)
		case sq.Channel == nil || !ident.IsShort(string(sq.Channel.ID)) || !strings.Contains(sq.Channel.Label, short):
			t.Errorf("entry %d channel = %+v; want its short id, labelled with %s", i, sq.Channel, short)
		case len(sq.Parts) != 1 || sq.Parts[0].Ref != f.shortOf(s.ref):
			t.Errorf("entry %d parts = %+v; want ref %s", i, sq.Parts, f.shortOf(s.ref))
		case sq.ReplyTo != "chat:session:"+short:
			t.Errorf("entry %d reply_to = %q; want chat:session:%s", i, sq.ReplyTo, short)
		}
	}
}

// A label keeps an archived conversation's " (archived)" at its end and
// still shortens its last member's id, and that id is among those looked up
// at once (labelIDs).
func TestShortLabelArchived(t *testing.T) {
	f := newICFixture(t)
	short := f.shortOf(f.ticket.ActorID)
	ids := f.ic.sessionIDs(t.Context())
	for label, want := range map[string]string{
		"alice, " + f.ticket.ActorID:                 "alice, " + short,
		"alice, " + f.ticket.ActorID + " (archived)": "alice, " + short + " (archived)",
		"eng (archived)":                             "eng (archived)",
	} {
		if got := ids.label(label); got != want {
			t.Errorf("label(%q) = %q, want %q", label, got, want)
		}
	}
	if got := labelIDs("alice, " + f.ticket.ActorID + " (archived)"); !slices.Equal(got, []ident.ID{ident.ID(f.ticket.ActorID)}) {
		t.Errorf("labelIDs of an archived dm = %v, want [%s]", got, f.ticket.ActorID)
	}
}

// The board and asks lists look their short ids up at once: a list of
// boards or asks in many channels, rooms and dms with unlabelled sessions
// (whose labels name them by id), costs one prefetch (a lookup per store),
// and each item still shows its short ids.
func TestSquawksListsLookUpShortIDsAtOnce(t *testing.T) {
	f := newSqFixture(t, "channel:*", "session:*")
	brd := NewBoards(f.log, f.ic)
	f.h.SetBoards(brd)
	const rooms, dms = 10, 10
	p := f.poster(f.standing)
	var targets []string
	for i := range rooms {
		key := fmt.Sprintf("room%d", i)
		if _, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceRoom, Key: key, Label: key}); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, "channel:"+key)
	}
	for range dms {
		inst := Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Phase: PhaseLive}
		if err := f.store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, "session:"+inst.ActorID)
	}
	for _, to := range targets {
		if _, err := brd.Create(p, to, "Plan", f.now); err != nil {
			t.Fatalf("board in %s: %v", to, err)
		}
		if _, _, err := f.ic.Ask(t.Context(), p, to, AskInput{Question: "Go?", Options: []intercom.AskOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}, f.now); err != nil {
			t.Fatalf("ask in %s: %v", to, err)
		}
	}

	var one, many int
	c := countingShorts{&one, &many}
	f.ic.store, f.ic.lg = countingStore{f.store, c}, countingLog{f.log, c}
	for _, path := range []string{"/squawks/boards", "/squawks/asks"} {
		one, many = 0, 0
		rec := f.do(http.MethodGet, path, f.standing, "")
		var list struct {
			Boards []struct {
				BoardID string `json:"board_id"`
				Channel Party  `json:"channel"`
			} `json:"boards"`
			Asks []struct {
				Channel Party `json:"channel"`
			} `json:"asks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil || len(list.Boards)+len(list.Asks) != len(targets) {
			t.Fatalf("%s = %d %s (%v)", path, rec.Code, rec.Body, err)
		}
		if one != 0 || many == 0 || many > 2 {
			t.Errorf("%s of %d items made %d single and %d bulk short id lookups; want none and at most 2", path, len(targets), one, many)
		}
		var chans []Party
		for _, b := range list.Boards {
			if !ident.IsShort(b.BoardID) {
				t.Errorf("%s board %+v; want its short id", path, b)
			}
			chans = append(chans, b.Channel)
		}
		for _, a := range list.Asks {
			chans = append(chans, a.Channel)
		}
		for _, ch := range chans {
			if !ident.IsShort(string(ch.ID)) || len(labelIDs(ch.Label)) != 0 {
				t.Errorf("%s channel %+v; want its short id, its label without full ids", path, ch)
			}
		}
	}
}
