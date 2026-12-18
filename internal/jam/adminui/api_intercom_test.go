package adminui_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
)

// logBodies is the rows' bodies, newest first, joined by "|".
func logBodies(t *testing.T, h http.Handler, query string) string {
	t.Helper()
	var l adminui.ChannelLog
	if rec := apiDo(t, h, "GET", "/app/admin/api/intercom"+query, nil, &l); rec.Code != 200 {
		t.Fatalf("GET intercom%s = %d %s", query, rec.Code, rec.Body)
	}
	var bodies []string
	for _, r := range l.Rows {
		bodies = append(bodies, rowText(r))
	}
	return strings.Join(bodies, "|")
}

// rowText is a row's rendered body as its text (one paragraph).
func rowText(r adminui.SquawkRow) string {
	return strings.TrimSpace(strings.NewReplacer("<p>", "", "</p>", "").Replace(r.Body))
}

// A legacy squawk matches a participant that is its author or one of its
// recipients (kind:ref); filters intersect; a day window is inclusive.
func TestChannelLogAPILegacyFilters(t *testing.T) {
	h := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, fixtureLog(t))
	for query, want := range map[string]string{
		"?log=legacy&participant=channel:eng":               "deploy started",             // a recipient only
		"?log=legacy&participant=actor:cove-1":              "please HOLD|deploy started", // its sent and received
		"?log=legacy&participant=human:bob":                 "beta status",
		"?log=legacy&participant=user:bob":                  "beta status", // human:'s successor
		"?log=legacy&participant=alice":                     "please HOLD", // a bare name: its author
		"?log=legacy&participant=human:nobody":              "",
		"?log=legacy&project=acme&q=deploy":                 "deploy started",
		"?log=legacy&since=2026-09-11&until=2026-09-11":     "please HOLD",
		"?log=legacy&q=nothingmatchesthis":                  "",
		"?log=legacy&since=2026-09-11":                      "beta status|please HOLD",
		"?log=legacy&until=2026-09-10":                      "deploy started",
		"?log=legacy&until=not-a-date&project=acme":         "please HOLD|deploy started", // unbounded on that side
		"?log=legacy&participant=actor:cove-1&project=beta": "",
	} {
		if got := logBodies(t, h, query); got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
	var l adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom?log=legacy&until=not-a-date", nil, &l)
	if !l.BadDate || !l.Filtered {
		t.Errorf("a bad until = %+v, want it surfaced", l)
	}
}

// The channel log (the default) names each squawk's author and channel,
// links an author the store knows as an actor or a studio to its agent, and
// filters by project and by author or channel id.
func TestChannelLogAPIChannelLog(t *testing.T) {
	store := jam.NewMemStore()
	for _, p := range []string{"acme", "beta"} {
		if err := store.CreateProject(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := jam.AddPerson(store, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice, _ := store.LookupName(ident.User, "alice")
	acme, _ := store.GetProject("acme")
	beta, _ := store.GetProject("beta")
	eng, err := store.CreateChannel(jam.Channel{ProjectID: acme.ID, Kind: jam.SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	ops, err := store.CreateChannel(jam.Channel{ProjectID: beta.ID, Kind: jam.SourceRoom, Key: "ops", Label: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddActor(jam.Actor{ID: "enrolled-1", TokenHash: "h"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutInstance(jam.Instance{ActorID: "studio-1", Project: "acme", Phase: jam.PhaseLive}); err != nil {
		t.Fatal(err)
	}
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(store, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	for _, c := range []struct {
		ch   jam.Channel
		from ident.ID
		body string
	}{{eng, alice, "deploy started"}, {ops, alice, "beta status"}, {eng, "enrolled-1", "by actor"}, {eng, "studio-1", "by studio"}} {
		if _, err := ic.PostTrusted(c.ch, intercom.Squawk{From: c.from, Body: c.body, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, adminui.NewSquawkReader(store, ic, lg, nil))

	var l adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom", nil, &l)
	if !l.Configured || l.Legacy || l.Filtered || len(l.Rows) != 4 {
		t.Fatalf("channel log = %+v", l)
	}
	rows := map[string]adminui.SquawkRow{}
	for _, r := range l.Rows {
		rows[rowText(r)] = r
	}
	if r := rows["deploy started"]; r.From != "alice" || r.FromID != string(alice) || r.AgentID != "" || r.Channel != "eng · room" || r.ChannelID != string(eng.ID) || r.Project != "acme" || len(r.To) != 0 {
		t.Errorf("a user's squawk = %+v", r)
	}
	if r := rows["beta status"]; r.Channel != "ops · room" || r.Project != "beta" {
		t.Errorf("beta's squawk = %+v", r)
	}
	for body, id := range map[string]string{"by actor": "enrolled-1", "by studio": "studio-1"} {
		if r := rows[body]; r.AgentID != id {
			t.Errorf("%s: agent = %q, want %q", body, r.AgentID, id)
		}
	}

	for query, want := range map[string][]string{
		"?project=beta":                                   {"beta status"},
		"?participant=" + string(eng.ID):                  {"deploy started", "by actor", "by studio"},
		"?participant=" + string(ops.ID):                  {"beta status"},
		"?participant=" + string(alice):                   {"deploy started", "beta status"},
		"?participant=studio-1":                           {"by studio"},
		"?participant=" + string(alice) + "&project=acme": {"deploy started"},
	} {
		got := strings.Split(logBodies(t, h, query), "|")
		if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}

	// The legacy tab of a reader with no legacy log is empty, not an error.
	var legacy adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom?log=legacy", nil, &legacy)
	if !legacy.Configured || !legacy.Legacy || len(legacy.Rows) != 0 {
		t.Errorf("legacy without a legacy log = %+v", legacy)
	}
}

// The Participant filter takes a name as the From column shows it — a
// person's (a removed one's too), a session's label (every session, live or
// ended, that had it) or an account's handle, in any case — or a short id of
// an agent, an account or a conversation (ids.md#where-a-short-id-works).
func TestChannelLogAPIParticipantNamesAndShortIDs(t *testing.T) {
	ctx := t.Context()
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "carol"} {
		if err := jam.AddPerson(store, "acme", jam.Human{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	alice, _ := store.LookupName(ident.User, "alice")
	carol, _ := store.LookupName(ident.User, "carol")
	acme, _ := store.GetProject("acme")
	eng, err := store.CreateChannel(jam.Channel{ProjectID: acme.ID, Kind: jam.SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	// A dm's stored label names an unlabelled session by its full id.
	dm, err := store.CreateChannel(jam.Channel{ProjectID: acme.ID, Kind: jam.SourceDM, Key: "ses-anon," + string(alice), Label: "ses-anon, alice"})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := store.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertAccount(jam.Account{ConnectionID: conn.ID, ServiceUID: "u-1", Handle: "Bob", Status: jam.StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	for id, label := range map[string]string{"ses-old": "j.reviewer", "ses-new": "j.reviewer", "ses-other": "j.coder", "ses-anon": ""} {
		if err := store.PutInstance(jam.Instance{ActorID: id, Name: label, Project: "acme", Phase: jam.PhaseLive}); err != nil {
			t.Fatal(err)
		}
	}
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(store, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	for _, c := range []struct {
		ch   jam.Channel
		from ident.ID
		body string
	}{{eng, alice, "by alice"}, {eng, carol, "by carol"}, {eng, "ses-old", "by old reviewer"}, {eng, "ses-new", "by new reviewer"},
		{eng, "ses-other", "by coder"}, {eng, acc.ID, "by account"}, {dm, "ses-anon", "by anon"}} {
		if _, err := ic.PostTrusted(c.ch, intercom.Squawk{From: c.from, Body: c.body, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndInstance("ses-old"); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveUser(carol); err != nil {
		t.Fatal(err)
	}
	short := func(id ident.ID) string {
		t.Helper()
		s, err := store.ShortID(ctx, id)
		if err != nil {
			t.Fatalf("short id of %s: %v", id, err)
		}
		return s
	}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, adminui.NewSquawkReader(store, ic, lg, nil))

	// An unlabelled session is shown by its short id, as its author and in a
	// dm's label; a channel row carries the channel's short id.
	var l adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom?participant="+short("ses-anon"), nil, &l)
	if len(l.Rows) != 1 {
		t.Fatalf("anon's rows = %+v", l.Rows)
	}
	if r := l.Rows[0]; r.From != short("ses-anon") || r.Channel != short("ses-anon")+", alice · dm" || r.ChannelShortID != short(dm.ID) || r.FromID != "ses-anon" {
		t.Errorf("anon's row = %+v, want it named by its short id %s", r, short("ses-anon"))
	}
	// A labelled session's row is named by its label and carries its short
	// id beside its full id (fromShortId).
	rec := apiDo(t, h, "GET", "/app/admin/api/intercom?participant=ses-other", nil, &l)
	if len(l.Rows) != 1 || l.Rows[0].From != "j.coder" || l.Rows[0].FromID != "ses-other" || l.Rows[0].FromShortID != short("ses-other") {
		t.Errorf("coder's rows = %+v, want one from j.coder with short id %s", l.Rows, short("ses-other"))
	}
	if !strings.Contains(rec.Body.String(), `"fromShortId":"`+short("ses-other")+`"`) {
		t.Errorf("coder's rows JSON lacks fromShortId: %s", rec.Body)
	}

	all := []string{"by alice", "by carol", "by old reviewer", "by new reviewer", "by coder", "by account"}
	for query, want := range map[string][]string{
		"?participant=alice":                                  {"by alice"},
		"?participant=ALICE":                                  {"by alice"},
		"?participant=carol":                                  {"by carol"},                           // removed: her name, not "carol (removed)"
		"?participant=j.reviewer":                             {"by old reviewer", "by new reviewer"}, // an ended session's label too
		"?participant=j.coder":                                {"by coder"},
		"?participant=bob":                                    {"by account"}, // an account's handle
		"?participant=" + short("ses-old"):                    {"by old reviewer"},
		"?participant=" + strings.ToUpper(short("ses-other")): {"by coder"}, // any case
		"?participant=" + short(acc.ID):                       {"by account"},
		"?participant=" + short(eng.ID):                       all,
		"?participant=ses_zz9999":                             {""}, // no thing has it
		"?participant=" + string(acc.ID):                      {"by account"},
		"?participant=nobody":                                 {""},
	} {
		got := strings.Split(logBodies(t, h, query), "|")
		if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
}

// An archived dm's or group's label, worked out again from its members, keeps
// the " (archived)" suffix its stored label carries; a live one's has none.
func TestChannelLogAPIArchivedChatLabel(t *testing.T) {
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "bob", "carol"} {
		if err := jam.AddPerson(store, "acme", jam.Human{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	alice, _ := store.LookupName(ident.User, "alice")
	bob, _ := store.LookupName(ident.User, "bob")
	carol, _ := store.LookupName(ident.User, "carol")
	acme, _ := store.GetProject("acme")
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(store, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	chats := map[string]jam.Channel{}
	for body, c := range map[string]jam.Channel{
		"live dm":      {ProjectID: acme.ID, Kind: jam.SourceDM, Key: string(alice) + "," + string(bob), Label: "alice, bob"},
		"archived dm":  {ProjectID: acme.ID, Kind: jam.SourceDM, Key: string(alice) + "," + string(carol), Label: "alice, carol"},
		"archived grp": {ProjectID: acme.ID, Kind: jam.SourceGroup, Key: string(alice) + "," + string(bob) + "," + string(carol), Label: "alice, bob, carol"},
	} {
		ch, err := store.CreateChannel(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ic.PostTrusted(ch, intercom.Squawk{From: alice, Body: body, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		chats[body] = ch
	}
	for _, body := range []string{"archived dm", "archived grp"} {
		if err := store.ArchiveChannel(chats[body].ID); err != nil {
			t.Fatal(err)
		}
	}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, adminui.NewSquawkReader(store, ic, lg, nil))
	var l adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom", nil, &l)
	got := map[string]string{}
	for _, r := range l.Rows {
		got[rowText(r)] = r.Channel
	}
	for body, want := range map[string]string{
		"live dm":      "alice, bob · dm",
		"archived dm":  "alice, carol (archived) · dm",
		"archived grp": "alice, bob, carol (archived) · group",
	} {
		if got[body] != want {
			t.Errorf("%s's channel = %q, want %q", body, got[body], want)
		}
	}
}

// failingResolve is a store whose short-id lookups fail.
type failingResolve struct{ jam.Store }

func (failingResolve) ResolveID(context.Context, string) (ident.ID, error) {
	return "", errors.New("database is down")
}

// A short id the store fails to look up is an error, not an empty log.
func TestChannelLogAPIParticipantLookupFails(t *testing.T) {
	store := failingResolve{jam.NewMemStore()}
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(store, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, adminui.NewSquawkReader(store, ic, lg, nil))
	if rec := apiDo(t, h, "GET", "/app/admin/api/intercom?participant=ses_aa0001", nil, nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("a failed lookup = %d %s, want 500", rec.Code, rec.Body)
	}
}

// Agent rows and an agent's page carry the agent's short id beside its full
// id, and a user's accounts theirs.
func TestAgentAndAccountShortIDs(t *testing.T) {
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("acme", jam.Role{Name: "coder"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddActor(jam.Actor{ID: "ses-1", TokenHash: "h", Grants: []jam.Grant{{Project: "acme", Role: "coder"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutInstance(jam.Instance{ActorID: "ses-1", Name: "j.coder", Project: "acme", Role: "coder", Phase: jam.PhaseLive}); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(store, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice, _ := store.LookupName(ident.User, "alice")
	conn, err := store.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertAccount(jam.Account{ConnectionID: conn.ID, ServiceUID: "u-1", UserID: alice, Status: jam.StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := store.ShortID(t.Context(), "ses-1")
	accShort, _ := store.ShortID(t.Context(), acc.ID)
	if !strings.HasPrefix(ses, "ses_") || !strings.HasPrefix(accShort, "acc_") {
		t.Fatalf("short ids = %q, %q", ses, accShort)
	}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, nil)

	var list adminui.AgentsResponse
	apiDo(t, h, "GET", "/app/admin/api/agents", nil, &list)
	if len(list.Agents) != 1 || list.Agents[0].ShortID != ses {
		t.Errorf("agents = %+v, want short id %s", list.Agents, ses)
	}
	var pa adminui.ProjectAgents
	apiDo(t, h, "GET", "/app/admin/api/projects/acme/agents", nil, &pa)
	if len(pa.Agents) != 1 || pa.Agents[0].ShortID != ses {
		t.Errorf("project agents = %+v, want short id %s", pa.Agents, ses)
	}
	var dash adminui.Dashboard
	apiDo(t, h, "GET", "/app/admin/api/dashboard", nil, &dash)
	if len(dash.Coves) != 1 || dash.Coves[0].ShortID != ses {
		t.Errorf("dashboard studios = %+v, want short id %s", dash.Coves, ses)
	}
	var role adminui.RoleDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme/roles/coder", nil, &role)
	if len(role.Running) != 1 || role.Running[0].ShortID != ses || len(role.Holders) != 1 || role.Holders[0].ShortID != ses {
		t.Errorf("role's studios %+v and holders %+v, want short id %s", role.Running, role.Holders, ses)
	}
	var d adminui.AgentDetail
	apiDo(t, h, "GET", "/app/admin/api/agents/ses-1", nil, &d)
	if d.ID != "ses-1" || d.ShortID != ses {
		t.Errorf("agent = %s (%s), want ses-1 (%s)", d.ID, d.ShortID, ses)
	}
	var u adminui.UserDetail
	apiDo(t, h, "GET", "/app/admin/api/users/"+string(alice), nil, &u)
	if len(u.User.Accounts) != 1 || u.User.Accounts[0].ShortID != accShort {
		t.Errorf("accounts = %+v, want short id %s", u.User.Accounts, accShort)
	}
}

// shortCounter is a store that records its short id lookups.
type shortCounter struct {
	jam.Store
	one   int
	asked [][]ident.ID
}

func (s *shortCounter) ShortID(ctx context.Context, id ident.ID) (string, error) {
	s.one++
	return s.Store.ShortID(ctx, id)
}

func (s *shortCounter) ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	s.asked = append(s.asked, ids)
	return s.Store.ShortIDs(ctx, ids)
}

// The channel log looks short ids up for the rows it shows only, after
// filtering, all at once: however long the log, a page costs one lookup.
func TestChannelLogAPILooksUpShortIDsOfShownRowsAtOnce(t *testing.T) {
	mem := jam.NewMemStore()
	for _, p := range []string{"acme", "beta"} {
		if err := mem.CreateProject(p); err != nil {
			t.Fatal(err)
		}
	}
	acme, _ := mem.GetProject("acme")
	beta, _ := mem.GetProject("beta")
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(mem, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	post := func(p jam.Project, i int) (jam.Channel, ident.ID) {
		t.Helper()
		ch, err := mem.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: fmt.Sprintf("r%d", i), Label: fmt.Sprintf("r%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ses := ident.New(ident.Session)
		if err := mem.PutInstance(jam.Instance{ActorID: string(ses), Project: p.Name, Phase: jam.PhaseLive}); err != nil {
			t.Fatal(err)
		}
		if _, err := ic.PostTrusted(ch, intercom.Squawk{From: ses, Body: fmt.Sprintf("%s %d", p.Name, i), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		return ch, ses
	}
	for i := range 30 {
		post(acme, i)
	}
	ch, ses := post(beta, 30)
	store := &shortCounter{Store: mem}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, adminui.NewSquawkReader(store, ic, lg, nil))

	var l adminui.ChannelLog
	apiDo(t, h, "GET", "/app/admin/api/intercom?project=beta", nil, &l)
	chShort, _ := mem.ShortID(t.Context(), ch.ID)
	sesShort, _ := mem.ShortID(t.Context(), ses)
	if len(l.Rows) != 1 || l.Rows[0].ChannelShortID != chShort || l.Rows[0].From != sesShort {
		t.Fatalf("beta's rows = %+v; want one from %s in %s", l.Rows, sesShort, chShort)
	}
	if store.one != 0 || len(store.asked) != 1 || len(store.asked[0]) != 2 {
		t.Errorf("short id lookups: %d single, bulk %v; want one bulk lookup of the shown row's 2 ids", store.one, store.asked)
	}
}
