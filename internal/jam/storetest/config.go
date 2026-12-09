package storetest

import (
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// ConfigWriteFixture is a write touching every config kind: the write, and the
// ids of its user, connection and project. Exported for the Postgres
// atomicity test.
func ConfigWriteFixture() (jam.ConfigWrite, ident.ID, ident.ID, ident.ID) {
	uid, cid, pid := ident.New(ident.User), ident.New(ident.Connection), ident.New(ident.Project)
	return jam.ConfigWrite{
		Connections:  []jam.Connection{{ID: cid, Kind: "linear", Name: "acme", CredName: "linear", Status: jam.StatusLive}},
		Users:        []jam.User{{ID: uid, Name: "bob", Status: jam.StatusLive, Logins: []string{"bob@acme"}}},
		Destinations: []jam.Destination{{Name: "gh", Endpoints: []jam.Endpoint{{Name: "gh", Route: "/gh/", Upstream: "https://api.github.com"}}, CredName: "gh"}},
		ModelSpecs:   []jam.ModelSpec{{Name: "fast", Type: jam.HarnessClaude, Version: "2.1.3", Assistant: "haiku"}},
		AssistantSpecs: []jam.AssistantSpec{{Name: "haiku", Model: assistantspec.Model{ID: "claude-haiku-4-5-20251001"},
			Principal: jam.AssistantPrincipal{Credential: "anthropic"}, Provider: "anthropic", Duties: jam.AssistantDuties{Links: true}}},
		Projects:    []jam.Project{{ID: pid, Name: "app", ChatService: string(cid), DocsSite: "https://docs.example.com/"}},
		Kits:        []jam.Kit{{Name: "web", Current: 1, Versions: map[int]string{1: `{"kind":"studio"}`}}},
		Memberships: []jam.Membership{{ProjectID: pid, UserID: uid}},
		Channels: []jam.Channel{{ID: ident.New(ident.Channel), ProjectID: pid, Kind: jam.SourceRoom, Key: "ops", Label: "ops",
			Status: jam.StatusLive, Bindings: []jam.Binding{{ConnectionID: cid, Ref: "ACME-1", Mode: jam.BindBoth}}}},
		Roles:      []jam.ConfigRoleWrite{{ProjectID: pid, Role: jam.Role{Name: "ic", Kit: "web", ModelSpec: "fast"}}},
		JamContext: &sessionctx.Layer{Core: "be kind"},
		Marks: []jam.ConfigMark{{Kind: jam.ConfigKindRole, Name: "app/ic", Commit: "dir", Digest: "d1", AppliedAt: time.Unix(100, 0).UTC()},
			{Kind: jam.ConfigKindDestination, Name: "gh", Commit: "dir", Digest: "d2", AppliedAt: time.Unix(100, 0).UTC()}},
	}, uid, cid, pid
}

func runConfigConformance(t *testing.T, mk func(t *testing.T) jam.Store) {
	full := ConfigWriteFixture
	t.Run("the tracked config source is set, written with an apply, and cleared", func(t *testing.T) {
		st := mk(t)
		if _, ok := st.GetConfigSource(); ok {
			t.Fatal("a new store tracks a config source")
		}
		src := jam.ConfigSource{Repo: "https://github.com/acme/jam", Dir: "cfg", Ref: "main"}
		if err := st.SetConfigSource(&src); err != nil {
			t.Fatal(err)
		}
		if got, ok := st.GetConfigSource(); !ok || got != src {
			t.Fatalf("source %+v %v", got, ok)
		}
		applied := src
		applied.Commit, applied.AppliedAt = "c1", time.Unix(200, 0).UTC()
		if err := st.ApplyConfig(jam.ConfigWrite{ConfigSource: &applied}); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.GetConfigSource(); got != applied {
			t.Fatalf("after apply %+v", got)
		}
		bad, _, _, _ := full()
		bad.ConfigSource = &jam.ConfigSource{Commit: "c2"} // no repo or ref
		if err := st.ApplyConfig(bad); err == nil {
			t.Fatal("a config source without repo and ref must be refused")
		}
		if got, _ := st.GetConfigSource(); got != applied || len(st.ListUsers()) != 0 {
			t.Fatalf("a refused write changed the store: %+v users=%d", got, len(st.ListUsers()))
		}
		if err := st.SetConfigSource(&jam.ConfigSource{}); err == nil {
			t.Fatal("SetConfigSource must refuse a source without repo and ref")
		}
		if err := st.SetConfigSource(nil); err != nil {
			t.Fatal(err)
		}
		if _, ok := st.GetConfigSource(); ok {
			t.Fatal("untracked source still set")
		}
	})
	t.Run("apply config writes every kind and the marks", func(t *testing.T) {
		st := mk(t)
		w, uid, cid, pid := full()
		if err := st.ApplyConfig(w); err != nil {
			t.Fatal(err)
		}
		if u, ok := st.GetUser(uid); !ok || u.Name != "bob" || u.Logins[0] != "bob@acme" {
			t.Fatalf("user %+v", u)
		}
		if c, ok := st.GetConnection(cid); !ok || c.CredName != "linear" {
			t.Fatalf("connection %+v", c)
		}
		if _, ok := st.GetKit("web"); !ok {
			t.Fatal("kit")
		}
		if m, ok := st.GetModelSpec("fast"); !ok || m.Assistant != "haiku" {
			t.Fatal("model-spec")
		}
		if a, ok := st.GetAssistantSpec("haiku"); !ok || !a.Duties.Links {
			t.Fatalf("assistant spec %+v", a)
		}
		if p, ok := st.GetProject("app"); !ok || p.ID != pid || p.DocsSite != "https://docs.example.com/" {
			t.Fatalf("project %+v", p)
		}
		if _, ok := st.GetMembership(pid, uid); !ok {
			t.Fatal("membership")
		}
		if _, ok := st.ChannelByKey(pid, jam.SourceRoom, "ops"); !ok {
			t.Fatal("room")
		}
		if r, ok := st.GetRole("app", "ic"); !ok || r.Kit != "web" {
			t.Fatalf("role %+v", r)
		}
		if st.GetJamContext().Core != "be kind" {
			t.Fatal("jam context")
		}
		marks := st.ListConfigMarks()
		if len(marks) != 2 || marks[0].Kind != jam.ConfigKindDestination || marks[1].Name != "app/ic" {
			t.Fatalf("marks %+v", marks)
		}
	})
	t.Run("operator notes are applied, exported, imported and cleared", func(t *testing.T) {
		st := mk(t)
		w, uid, cid, _ := full()
		w.Connections[0].OperatorNotes, w.Users[0].OperatorNotes = "c", "u"
		w.Destinations[0].OperatorNotes, w.ModelSpecs[0].OperatorNotes = "d", "m"
		w.ModelSpecs[0].Principal.Credential = "pool" // valid, so the snapshot imports
		w.ModelSpecs[0].Claude = &jam.ClaudeSpec{Provider: "anthropic"}
		w.Projects[0].OperatorNotes, w.Roles[0].Role.OperatorNotes = "p", "r"
		notes := "jam"
		w.JamNotes = &notes
		if err := st.ApplyConfig(w); err != nil {
			t.Fatal(err)
		}
		check := func(st jam.Store) {
			t.Helper()
			u, _ := st.GetUser(uid)
			c, _ := st.GetConnection(cid)
			ms, _ := st.GetModelSpec("fast")
			p, _ := st.GetProject("app")
			r, _ := st.GetRole("app", "ic")
			got := []string{c.OperatorNotes, u.OperatorNotes, st.ListDestinations()[0].OperatorNotes, ms.OperatorNotes,
				p.OperatorNotes, r.OperatorNotes, st.GetJamNotes()}
			if want := []string{"c", "u", "d", "m", "p", "r", "jam"}; !slices.Equal(got, want) {
				t.Fatalf("notes %q, want %q", got, want)
			}
		}
		check(st)
		st2 := mk(t)
		if err := st2.ImportConfig(st.ExportConfig()); err != nil {
			t.Fatal(err)
		}
		check(st2)
		if err := st.ApplyConfig(jam.ConfigWrite{JamNotes: new(string)}); err != nil {
			t.Fatal(err)
		}
		if st.GetJamNotes() != "" {
			t.Fatal("jam notes not cleared")
		}
	})
	t.Run("apply config removes and tombstones", func(t *testing.T) {
		st := mk(t)
		w, uid, cid, pid := full()
		if err := st.ApplyConfig(w); err != nil {
			t.Fatal(err)
		}
		ch, _ := st.ChannelByKey(pid, jam.SourceRoom, "ops")
		ch.Status = jam.StatusArchived
		del := jam.ConfigWrite{
			RemoveRoles:          []jam.ConfigRoleWrite{{ProjectID: pid, Role: jam.Role{Name: "ic"}}},
			RemoveMemberships:    []jam.Membership{{ProjectID: pid, UserID: uid}},
			Channels:             []jam.Channel{ch},
			Projects:             []jam.Project{{ID: pid, Name: "app", Status: jam.StatusRemoved}},
			RemoveKits:           []string{"web"},
			RemoveModelSpecs:     []string{"fast"},
			RemoveAssistantSpecs: []string{"haiku"},
			RemoveDestinations:   []string{"gh"},
			Connections:          []jam.Connection{{ID: cid, Kind: "linear", Name: "acme", Status: jam.StatusRemoved}},
			Users:                []jam.User{{ID: uid, Name: "bob", Status: jam.StatusRemoved}},
			JamContext:           &sessionctx.Layer{},
			RemoveMarks:          []jam.ConfigKey{{Kind: jam.ConfigKindRole, Name: "app/ic"}},
		}
		if err := st.ApplyConfig(del); err != nil {
			t.Fatal(err)
		}
		if _, ok := st.GetProject("app"); ok {
			t.Fatal("project still live")
		}
		if _, ok := st.GetKit("web"); ok {
			t.Fatal("kit kept")
		}
		if _, ok := st.GetAssistantSpec("haiku"); ok {
			t.Fatal("assistant spec kept")
		}
		if c, _ := st.GetChannel(ch.ID); c.Status != jam.StatusArchived {
			t.Fatalf("room %+v", c)
		}
		if c, _ := st.GetConnection(cid); c.Status != jam.StatusRemoved {
			t.Fatalf("connection %+v", c)
		}
		if u, _ := st.GetUser(uid); u.Status != jam.StatusRemoved {
			t.Fatalf("user %+v", u)
		}
		if !st.GetJamContext().Empty() || len(st.ListConfigMarks()) != 1 {
			t.Fatalf("context %+v marks %+v", st.GetJamContext(), st.ListConfigMarks())
		}
	})
	t.Run("tombstoning a project archives all its channels and keeps its fields", func(t *testing.T) {
		st := mk(t)
		w, _, cid, pid := full()
		w.Projects[0].Context = sessionctx.Layer{Core: "goal"}
		ticket := jam.Channel{ID: ident.New(ident.Channel), ProjectID: pid, Kind: jam.SourceWork, Key: string(cid) + "/ACME-9",
			Label: "t", Status: jam.StatusLive}
		w.Channels = append(w.Channels, ticket)
		if err := st.ApplyConfig(w); err != nil {
			t.Fatal(err)
		}
		room, _ := st.ChannelByKey(pid, jam.SourceRoom, "ops")
		if err := st.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{{ID: pid, Name: "app", Status: jam.StatusRemoved}}}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []ident.ID{room.ID, ticket.ID} {
			if c, ok := st.GetChannel(id); !ok || c.Status != jam.StatusArchived {
				t.Fatalf("channel %s: %+v", id, c)
			}
		}
		p, ok := st.GetProject(string(pid))
		if !ok || p.Status != jam.StatusRemoved || p.ChatService != string(cid) || p.Context.Core != "goal" {
			t.Fatalf("tombstone %+v", p)
		}
	})
	t.Run("an invalid model spec or a taken project name writes nothing", func(t *testing.T) {
		st := mk(t)
		w, _, _, _ := full()
		w.ModelSpecs = append(w.ModelSpecs, jam.ModelSpec{})
		if err := st.ApplyConfig(w); err == nil {
			t.Fatal("an invalid model spec must be refused")
		}
		if len(st.ListUsers())+len(st.ListConfigMarks())+len(st.ListKits()) != 0 {
			t.Fatal("partial write")
		}
		if _, ok := st.GetModelSpec("fast"); ok {
			t.Fatal("model spec written")
		}
		good, _, _, _ := full()
		if err := st.ApplyConfig(good); err != nil {
			t.Fatal(err)
		}
		dup := jam.ConfigWrite{Projects: []jam.Project{{ID: ident.New(ident.Project), Name: "app"}}}
		if err := st.ApplyConfig(dup); err == nil {
			t.Fatal("a name held by another live project must be refused")
		}
	})
	t.Run("a bad record late in the set writes nothing", func(t *testing.T) {
		st := mk(t)
		w, _, _, _ := full()
		w.Roles = append(w.Roles, jam.ConfigRoleWrite{ProjectID: ident.New(ident.Project), Role: jam.Role{Name: "orphan"}})
		if err := st.ApplyConfig(w); err == nil {
			t.Fatal("a role in an unknown project must be refused")
		}
		if len(st.ListUsers())+len(st.ListKits())+len(st.ListDestinations())+len(st.ListConfigMarks()) != 0 {
			t.Fatal("partial write")
		}
		if _, ok := st.GetProject("app"); ok {
			t.Fatal("project written")
		}
	})
	t.Run("an empty write is a no-op", func(t *testing.T) {
		st := mk(t)
		if err := st.ApplyConfig(jam.ConfigWrite{}); err != nil {
			t.Fatal(err)
		}
	})
}
