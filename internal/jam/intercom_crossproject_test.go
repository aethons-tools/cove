package jam

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// crossFixture is icFixture's project "acme" (the standing session is
// labelled "spider") and a second project "jam" with a live session
// labelled "j.editor", run by an actor granted jam/impl whose addressing
// the test sets (none by default). jam accepts sessions from accept.
type crossFixture struct {
	*icFixture
	jam    Project
	editor Instance
	jamAct Actor
}

func newCrossFixture(t *testing.T, accept []string, addressing ...string) *crossFixture {
	t.Helper()
	f := &crossFixture{icFixture: newICFixture(t, addressing...)}
	s := f.store
	f.standing.Name = "spider"
	f.must(s.PutInstance(f.standing))
	f.must(s.CreateProject("jam"))
	f.jam, _ = s.GetProject("jam")
	f.must(s.SetAcceptSessionsFrom("jam", accept))
	f.must(s.PutRole("jam", Role{Name: "impl"}))
	f.jamAct = Actor{ID: "jam-actor", Grants: []Grant{{Project: "jam", Role: "impl"}}}
	f.editor = Instance{ActorID: string(ident.New(ident.Session)), Project: string(f.jam.ID), Role: "impl", Name: "j.editor", Phase: PhaseLive}
	f.must(s.PutInstance(f.editor))
	f.jam, _ = s.GetProject("jam")
	return f
}

func (f *icFixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// setJamAddressing sets the addressing of jam's sessions.
func (f *crossFixture) setJamAddressing(globs ...string) {
	f.must(f.store.PutRole("jam", Role{Name: "impl", Scope: Scope{Addressing: globs}}))
}

// planAsJam plans a send by a session of project jam.
func (f *crossFixture) planAsJam(inst Instance, addr string) (Planned, error) {
	a := f.jamAct
	return f.ic.Plan(Poster{ID: ident.ID(inst.ActorID), Session: &inst, Actor: &a}, addr, f.now)
}

// A session of another project is session:<project>/<label|id>, the
// project by name or id; each form names the same dm, which belongs to the
// sender's project. The bare form names the sender's own project only, and
// a target naming the sender's own project is the bare form.
func TestCrossProjectSessionTargets(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "session:*", "session:jam/*")
	dm := f.mustPlan(f.personal, "session:jam/j.editor")
	if dm.Channel.Kind != SourceDM || dm.Channel.ProjectID != f.project.ID || dm.Channel.Key != chatKeyOf(f.personal, f.editor) || !slices.Equal(dm.Audience, ids(f.editor)) {
		t.Fatalf("session:jam/j.editor = %+v", dm)
	}
	for _, to := range []string{
		"session:jam/" + f.editor.ActorID,
		"session:" + string(f.jam.ID) + "/j.editor",
		"session:" + string(f.jam.ID) + "/" + f.editor.ActorID,
	} {
		if got := f.mustPlan(f.personal, to); got.Channel.ID != dm.Channel.ID {
			t.Errorf("%s = %s, want the same dm %s", to, got.Channel.ID, dm.Channel.ID)
		}
	}
	if _, err := f.plan(f.personal, "session:j.editor"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("bare session:j.editor = %v, want 404 (the sender's own project only)", err)
	}
	own := f.mustPlan(f.personal, "session:spider")
	for _, to := range []string{"session:acme/spider", "session:" + string(f.project.ID) + "/spider", "session:acme/" + f.standing.ActorID} {
		if got := f.mustPlan(f.personal, to); got.Channel.ID != own.Channel.ID {
			t.Errorf("%s = %s, want the bare form's dm %s", to, got.Channel.ID, own.Channel.ID)
		}
	}
	if _, err := f.plan(f.standing, "session:acme/spider"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("itself by its project = %v, want 404", err)
	}
}

// A glob matches a session in each of its forms: bare (the sender's own
// project only), and with its project's name or id. A glob's project part
// reaches the id only when it is that exact id or *, and * doesn't cross
// the /.
func TestCrossProjectSessionGlobs(t *testing.T) {
	for _, c := range []struct {
		glob     string
		own, jam bool
	}{
		{"session:*", true, false},
		{"session:jam/*", false, true},
		{"session:*/*", true, true},
		{"session:<jam id>/*", false, true},
		{"session:j*/*", false, true},
		{"session:a*/*", true, false},
		{"session:prj_*/*", false, false}, // a name glob never reaches an id
		{"session:*/j.*", false, true},
		{"*", false, false},
	} {
		f := newCrossFixture(t, []string{"*"})
		glob := c.glob
		if glob == "session:<jam id>/*" {
			glob = "session:" + string(f.jam.ID) + "/*"
		}
		f.must(f.store.PutRole("acme", Role{Name: "impl", Scope: Scope{Addressing: []string{glob}}}))
		for _, tc := range []struct {
			to   string
			want bool
		}{
			{"session:spider", c.own},
			{"session:acme/spider", c.own},
			{"session:" + string(f.project.ID) + "/spider", c.own},
			{"session:jam/j.editor", c.jam},
			{"session:jam/" + f.editor.ActorID, c.jam},
			{"session:" + string(f.jam.ID) + "/j.editor", c.jam},
		} {
			_, err := f.plan(f.personal, tc.to)
			if tc.want && err != nil || !tc.want && !errors.Is(err, ErrSendDenied) {
				t.Errorf("glob %s, to %s: %v; want allowed=%v", c.glob, tc.to, err, tc.want)
			}
		}
	}
}

// session:<jam's id>/* keeps reaching jam's sessions after jam is renamed;
// session:jam/* doesn't.
func TestCrossProjectIDGlobSurvivesRename(t *testing.T) {
	f := newCrossFixture(t, []string{"*"})
	f.must(f.store.PutRole("acme", Role{Name: "impl", Scope: Scope{Addressing: []string{"session:" + string(f.jam.ID) + "/*", "session:jam/*"}}}))
	f.must(f.store.RenameProject("jam", "studio"))
	if _, err := f.plan(f.personal, "session:studio/j.editor"); err != nil {
		t.Fatalf("by the new name: %v", err)
	}
	if _, err := f.plan(f.personal, "session:jam/j.editor"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("by the old name: %v, want 404 (allowed as written, no such project)", err)
	}
}

// A form the addressing doesn't allow is 403, checked before whether the
// project or session exists; once allowed, a missing project or session is
// 404.
func TestCrossProjectForbiddenBeforeNotFound(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "session:jam/*")
	nosuchID := string(ident.New(ident.Project))
	for to, want := range map[string]error{
		"session:jam/nosuch":                 ErrSendUnresolved,
		"session:nosuch/j.editor":            ErrSendDenied,
		"session:" + nosuchID + "/x":         ErrSendDenied,
		"session:/j.editor":                  ErrSendDenied,
		"session:jam/":                       ErrSendDenied,
		"chat:session:jam/nosuch":            ErrSendUnresolved,
		"chat:session:nosuch/j.ed":           ErrSendDenied,
		"chat:user:bob,session:jam/j.editor": ErrSendDenied, // user:bob isn't allowed
	} {
		if _, err := f.plan(f.personal, to); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", to, err, want)
		}
	}
	g := newCrossFixture(t, []string{"acme"}, "session:*/*")
	for _, to := range []string{"session:nosuch/x", "session:" + nosuchID + "/x"} {
		if _, err := g.plan(g.personal, to); !errors.Is(err, ErrSendUnresolved) {
			t.Errorf("session:*/*, %s = %v, want 404", to, err)
		}
	}
}

// The target's project must accept the sender's project, by name, id or *,
// read at send time; refused, it is 404, as if the session didn't exist —
// a chat: that finds an existing dm included.
func TestCrossProjectAcceptance(t *testing.T) {
	f := newCrossFixture(t, nil, "session:jam/*")
	f.must(f.store.CreateProject("other"))
	for _, accept := range [][]string{nil, {"other"}} {
		f.must(f.store.SetAcceptSessionsFrom("jam", accept))
		for _, to := range []string{"session:jam/j.editor", "session:jam/nosuch", "chat:session:jam/j.editor"} {
			if _, err := f.plan(f.personal, to); !errors.Is(err, ErrSendUnresolved) {
				t.Errorf("accept %v, %s = %v, want 404", accept, to, err)
			}
		}
		if _, err := f.plan(f.personal, "session:other/x"); !errors.Is(err, ErrSendDenied) {
			t.Errorf("accept %v: a form not allowed = %v, want 403 first", accept, err)
		}
	}
	for _, accept := range [][]string{{"acme"}, {string(f.project.ID)}, {"*"}} {
		f.must(f.store.SetAcceptSessionsFrom("jam", accept))
		if _, err := f.plan(f.personal, "session:jam/j.editor"); err != nil {
			t.Errorf("accept %v: %v", accept, err)
		}
	}
	f.must(f.store.SetAcceptSessionsFrom("jam", nil))
	if _, err := f.plan(f.personal, "session:jam/j.editor"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("the dm exists, jam no longer accepts acme: %v, want 404", err)
	}
}

// accept-sessions-from holds project ids: the listed project keeps its
// acceptance through a rename, and a new project that takes its freed name
// gains none.
func TestCrossProjectAcceptanceByID(t *testing.T) {
	f := newCrossFixture(t, nil, "session:jam/*")
	f.must(f.store.SetAcceptSessionsFrom("jam", []string{"acme"}))
	if p, _ := f.store.GetProject("jam"); !slices.Equal(p.AcceptSessionsFrom, []string{string(f.project.ID)}) {
		t.Fatalf("stored = %q, want acme's id", p.AcceptSessionsFrom)
	}
	f.must(f.store.RenameProject("acme", "acme-old"))
	f.must(f.store.CreateProject("acme"))
	jam := mustProject(t, f.store, "jam")
	if !acceptsSessionsFrom(jam, mustProject(t, f.store, "acme-old")) {
		t.Fatal("renamed acme lost the acceptance")
	}
	if acceptsSessionsFrom(jam, mustProject(t, f.store, "acme")) {
		t.Fatal("a new project named acme inherited the acceptance")
	}
	for _, bad := range [][]string{{"jam"}, {"acme-old", string(f.project.ID)}, {"nosuch"}} {
		if err := f.store.SetAcceptSessionsFrom("jam", bad); err == nil {
			t.Errorf("SetAcceptSessionsFrom(%q) succeeded", bad)
		}
	}
}

func mustProject(t *testing.T, s Store, name string) Project {
	t.Helper()
	p, ok := s.GetProject(name)
	if !ok {
		t.Fatalf("no project %s", name)
	}
	return p
}

// A session of another project replies into a group with people through its
// reply_to, with no addressing and no acceptance: its members are resolved
// in the conversation's project.
func TestCrossProjectReplyIntoGroupWithPeople(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "user:*", "session:jam/*")
	group := f.mustPlan(f.personal, "chat:user:alice,session:jam/j.editor")
	if group.Channel.Kind != SourceGroup || group.Channel.ProjectID != f.project.ID || !slices.Equal(group.Audience, ids(f.alice, f.editor)) {
		t.Fatalf("group = %+v", group)
	}
	if _, err := f.ic.Post(group, intercom.Squawk{From: ident.ID(f.personal.ActorID), Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	to := f.ic.ReplyTo(f.editor, group.Channel.ID)
	if want := "chat:session:acme/" + f.shortOf(f.personal.ActorID) + ",user:alice"; !slices.Equal(splitChat(to), splitChat(want)) {
		t.Fatalf("ReplyTo = %q, want %q", to, want)
	}
	pl, err := f.planAsJam(f.editor, to)
	if err != nil || pl.Channel.ID != group.Channel.ID || !slices.Equal(pl.Audience, ids(f.alice, f.personal)) {
		t.Fatalf("reply = %+v, %v; want the group to alice and the acme session", pl, err)
	}
	// Not a reply: jam's session, with no addressing, can't start one.
	if _, err := f.planAsJam(f.editor, "session:acme/spider"); !errors.Is(err, ErrSendDenied) {
		t.Fatalf("a new send = %v, want 403", err)
	}
}

// splitChat is a chat: target's members, sorted.
func splitChat(to string) []string {
	out := strings.Split(strings.TrimPrefix(to, "chat:"), ",")
	slices.Sort(out)
	return out
}

// The same members have one dm however they name each other: a new send
// from the other side finds the dm in the project that holds it.
func TestCrossProjectOneConversationPerMemberSet(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "session:jam/*")
	dm := f.mustPlan(f.personal, "session:jam/j.editor").Channel
	f.setJamAddressing("session:acme/*")
	f.must(f.store.SetAcceptSessionsFrom("acme", []string{"jam"}))
	for _, to := range []string{"session:acme/" + f.personal.ActorID, "chat:session:acme/" + f.personal.ActorID} {
		back, err := f.planAsJam(f.editor, to)
		if err != nil || back.Channel.ID != dm.ID {
			t.Fatalf("%s from jam = %+v, %v; want the dm %s", to, back.Channel, err, dm.ID)
		}
	}
	if got := f.store.ListChannels(f.jam.ID, SourceDM); len(got) != 0 {
		t.Fatalf("jam has dms %+v, want none", got)
	}
}

// reply_to names a session of another project with its project: by label,
// or by short id when another live session of that project shares the label
// (ids.md#names-on-screen). A session of the receiver's own project is named
// the same way, without the project.
func TestCrossProjectReplyToForms(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "session:*", "session:jam/*")
	dm := f.mustPlan(f.standing, "session:jam/j.editor").Channel
	if got, want := f.ic.ReplyTo(f.editor, dm.ID), "chat:session:acme/spider"; got != want {
		t.Fatalf("ReplyTo(editor) = %q, want %q", got, want)
	}
	if got, want := f.ic.ReplyTo(f.standing, dm.ID), "chat:session:jam/j.editor"; got != want {
		t.Fatalf("ReplyTo(spider) = %q, want %q", got, want)
	}
	twin := Instance{ActorID: string(ident.New(ident.Session)), Project: "jam", Role: "impl", Name: "j.editor", Phase: PhaseLive}
	f.must(f.store.PutInstance(twin))
	if got, want := f.ic.ReplyTo(f.standing, dm.ID), "chat:session:jam/"+f.shortOf(f.editor.ActorID); got != want {
		t.Fatalf("shared label: ReplyTo = %q, want %q", got, want)
	}
	// Two sessions of one project in a dm: one with no label is named by its
	// short id.
	own := f.mustPlan(f.personal, "session:spider").Channel
	if got, want := f.ic.ReplyTo(f.standing, own.ID), "chat:session:"+f.shortOf(f.personal.ActorID); got != want {
		t.Fatalf("same project: ReplyTo = %q, want %q", got, want)
	}
	// The receiver answers with it, with no addressing of its own.
	f.must(f.store.PutRole("acme", Role{Name: "impl"}))
	if _, err := f.ic.PostTrusted(dm, intercom.Squawk{From: ident.ID(f.editor.ActorID), Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	if pl, err := f.plan(f.standing, f.ic.ReplyTo(f.standing, dm.ID)); err != nil || pl.Channel.ID != dm.ID {
		t.Fatalf("reply = %+v, %v", pl.Channel, err)
	}
}

// list_targets offers other projects' sessions last, as
// session:<project>/<label> (or /<ses_id> when the label is shared), when
// the addressing allows them and their project accepts the sender's.
func TestCrossProjectListTargets(t *testing.T) {
	f := newCrossFixture(t, []string{"acme"}, "session:*", "session:jam/*")
	names := func() []string {
		var out []string
		for _, tg := range ListTargets(f.store, f.actor, f.now) {
			if tg.Kind == "session" {
				out = append(out, tg.Name)
			}
		}
		return out
	}
	got := names()
	if len(got) == 0 || got[len(got)-1] != "jam/j.editor" || slices.Contains(got[:len(got)-1], "jam/j.editor") || !slices.Contains(got, "spider") {
		t.Fatalf("targets = %v, want jam/j.editor last", got)
	}
	twin := Instance{ActorID: string(ident.New(ident.Session)), Project: "jam", Role: "impl", Name: "j.editor", Phase: PhaseLive}
	f.must(f.store.PutInstance(twin))
	got = names()
	if !slices.Contains(got, "jam/"+f.editor.ActorID) || !slices.Contains(got, "jam/"+twin.ActorID) || slices.Contains(got, "jam/j.editor") {
		t.Fatalf("shared label: targets = %v", got)
	}
	f.must(f.store.SetAcceptSessionsFrom("jam", nil))
	if got := names(); slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "jam/") }) {
		t.Fatalf("jam no longer accepts acme: targets = %v", got)
	}
	f.must(f.store.SetAcceptSessionsFrom("jam", []string{"*"}))
	f.must(f.store.PutRole("acme", Role{Name: "impl", Scope: Scope{Addressing: []string{"session:*"}}}))
	if got := names(); slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "jam/") }) {
		t.Fatalf("session:* doesn't reach jam: targets = %v", got)
	}
}
