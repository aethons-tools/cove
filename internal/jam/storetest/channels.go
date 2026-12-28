package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// runChannelConformance exercises the ChannelStore contract (intercom slice
// 2a): the channel registry, bindings, membership, and rooms as the roster's
// channels.
func runChannelConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	setup := func(t *testing.T) (jam.Store, jam.Project, jam.Connection) {
		t.Helper()
		s := newStore(t)
		if err := s.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		p, _ := s.GetProject("acme")
		c, err := s.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
		if err != nil {
			t.Fatal(err)
		}
		return s, p, c
	}
	room := func(p jam.Project, key string, bs ...jam.Binding) jam.Channel {
		return jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: key, Label: key, Bindings: bs}
	}
	mustChannel := func(t *testing.T, s jam.Store, c jam.Channel) jam.Channel {
		t.Helper()
		got, err := s.CreateChannel(c)
		if err != nil {
			t.Fatalf("CreateChannel %s: %v", c.Key, err)
		}
		return got
	}

	t.Run("channel_create_and_lookups", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if ch.ID.Kind() != ident.Channel || ch.Status != jam.StatusLive {
			t.Fatalf("created = %+v", ch)
		}
		if got, ok := s.GetChannel(ch.ID); !ok || !reflect.DeepEqual(got, ch) {
			t.Fatalf("GetChannel = %+v, %v; want %+v", got, ok, ch)
		}
		if got, ok := s.ChannelByKey(p.ID, jam.SourceRoom, "eng"); !ok || got.ID != ch.ID {
			t.Fatalf("ChannelByKey = %+v, %v", got, ok)
		}
		if got, ok := s.ChannelByBinding(c.ID, "ACME-1"); !ok || got.ID != ch.ID {
			t.Fatalf("ChannelByBinding = %+v, %v", got, ok)
		}
		if got := s.ListChannels(p.ID, jam.SourceRoom); len(got) != 1 || got[0].ID != ch.ID {
			t.Fatalf("ListChannels = %+v", got)
		}
		if got := s.ListChannels(p.ID, jam.SourceDM); len(got) != 0 {
			t.Fatalf("ListChannels(chat) = %+v", got)
		}
		if e, ok := s.Resolve(ch.ID); !ok || e.Kind != ident.Channel || e.Label() != "eng" {
			t.Fatalf("Resolve = %+v, %v", e, ok)
		}
		// A returned channel is a copy.
		ch.Bindings[0].Ref = "mutated"
		if got, _ := s.GetChannel(ch.ID); got.Bindings[0].Ref != "ACME-1" {
			t.Fatalf("GetChannel must return copies: %+v", got)
		}
	})

	t.Run("channel_validation", func(t *testing.T) {
		s, p, c := setup(t)
		bad := []jam.Channel{
			{ProjectID: "prj_01j9q3zzzzzzzzzzzzzzzzzzzz", Kind: jam.SourceRoom, Key: "x", Label: "x"},
			{ProjectID: p.ID, Kind: "carrier-pigeon", Key: "x", Label: "x"},
			{ProjectID: p.ID, Kind: jam.SourceRoom, Key: "", Label: "x"},
			room(p, "x", jam.Binding{ConnectionID: "con_01j9q3zzzzzzzzzzzzzzzzzzzz", Ref: "R", Mode: jam.BindBoth}),
			room(p, "x", jam.Binding{ConnectionID: c.ID, Ref: "", Mode: jam.BindBoth}),
			room(p, "x", jam.Binding{ConnectionID: c.ID, Ref: "R", Mode: "sideways"}),
			// A surface is bound once per channel, whatever the modes.
			room(p, "x", jam.Binding{ConnectionID: c.ID, Ref: "R", Mode: jam.BindEgress}, jam.Binding{ConnectionID: c.ID, Ref: "R", Mode: jam.BindEgress}),
			room(p, "x", jam.Binding{ConnectionID: c.ID, Ref: "R", Mode: jam.BindBoth}, jam.Binding{ConnectionID: c.ID, Ref: "R", Mode: jam.BindEgress}),
		}
		for _, b := range bad {
			if _, err := s.CreateChannel(b); err == nil {
				t.Errorf("CreateChannel(%+v) must fail", b)
			}
		}
	})

	t.Run("channel_key_unique_and_archive_frees_it", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if _, err := s.CreateChannel(room(p, "eng")); !errors.Is(err, jam.ErrChannelExists) {
			t.Fatalf("duplicate key: %v, want ErrChannelExists", err)
		}
		if err := s.ArchiveChannel(ch.ID); err != nil {
			t.Fatalf("ArchiveChannel: %v", err)
		}
		if got, _ := s.GetChannel(ch.ID); got.Status != jam.StatusArchived {
			t.Fatalf("archived = %+v", got)
		}
		if e, _ := s.Resolve(ch.ID); e.Label() != "eng (archived)" {
			t.Fatalf("Resolve archived = %q", e.Label())
		}
		if _, ok := s.ChannelByKey(p.ID, jam.SourceRoom, "eng"); ok {
			t.Fatal("an archived channel must not be found by key")
		}
		if _, ok := s.ChannelByBinding(c.ID, "ACME-1"); ok {
			t.Fatal("an archived channel must not be found by binding")
		}
		if len(s.ListChannels(p.ID, jam.SourceRoom)) != 0 {
			t.Fatal("ListChannels lists live channels only")
		}
		again := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if again.ID == ch.ID {
			t.Fatal("a channel re-created after archiving is a new channel")
		}
		if err := s.ArchiveChannel(ch.ID); !errors.Is(err, jam.ErrRemoved) {
			t.Fatalf("archive twice: %v, want ErrRemoved", err)
		}
		if err := s.ArchiveChannel("chn_01j9q3zzzzzzzzzzzzzzzzzzzz"); !errors.Is(err, jam.ErrChannelNotFound) {
			t.Fatalf("archive unknown: %v, want ErrChannelNotFound", err)
		}
	})

	t.Run("reopen", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		u, _ := s.CreateUser(jam.User{Name: "alice"})
		if err := s.JoinChannel(ch.ID, u.ID, 3); err != nil {
			t.Fatal(err)
		}
		if err := s.ReopenChannel(ch.ID); err != nil {
			t.Fatalf("reopen a live channel: %v, want a no-op", err)
		}
		if err := s.ArchiveChannel(ch.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.ReopenChannel(ch.ID); err != nil {
			t.Fatalf("ReopenChannel: %v", err)
		}
		if got, ok := s.ChannelByKey(p.ID, jam.SourceRoom, "eng"); !ok || got.ID != ch.ID || got.Status != jam.StatusLive {
			t.Fatalf("reopened = %+v, %v", got, ok)
		}
		if got, ok := s.ChannelByBinding(c.ID, "ACME-1"); !ok || got.ID != ch.ID {
			t.Fatal("a reopened channel takes its ingress back")
		}
		if m := s.ChannelMembers(ch.ID); len(m) != 1 || m[0].ParticipantID != u.ID {
			t.Fatalf("members kept = %+v", m)
		}
		// A live channel took the key meanwhile: the old one stays archived.
		if err := s.ArchiveChannel(ch.ID); err != nil {
			t.Fatal(err)
		}
		mustChannel(t, s, room(p, "eng"))
		if err := s.ReopenChannel(ch.ID); !errors.Is(err, jam.ErrChannelExists) {
			t.Fatalf("reopen over a live key: %v, want ErrChannelExists", err)
		}
		if err := s.ReopenChannel("chn_01j9q3zzzzzzzzzzzzzzzzzzzz"); !errors.Is(err, jam.ErrChannelNotFound) {
			t.Fatalf("reopen unknown: %v", err)
		}
	})

	t.Run("binding_taken", func(t *testing.T) {
		s, p, c := setup(t)
		mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if _, err := s.CreateChannel(room(p, "ops", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth})); !errors.Is(err, jam.ErrBindingTaken) {
			t.Fatalf("second ingress binding: %v, want ErrBindingTaken", err)
		}
		// An egress-only binding never resolves ingress, so it may share a ref.
		mustChannel(t, s, room(p, "ops", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindEgress}))
		if got, _ := s.ChannelByBinding(c.ID, "ACME-1"); got.Key != "eng" {
			t.Fatalf("ChannelByBinding = %+v, want eng", got)
		}
	})

	t.Run("channel_rename_and_rebind", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		other := mustChannel(t, s, room(p, "ops"))
		if err := s.RenameChannel(ch.ID, "ops", "ops"); !errors.Is(err, jam.ErrChannelExists) {
			t.Fatalf("rename onto a live key: %v, want ErrChannelExists", err)
		}
		if err := s.RenameChannel(ch.ID, "help", "help"); err != nil {
			t.Fatalf("RenameChannel: %v", err)
		}
		if got, ok := s.ChannelByKey(p.ID, jam.SourceRoom, "help"); !ok || got.ID != ch.ID || got.Label != "help" {
			t.Fatalf("renamed = %+v, %v", got, ok)
		}
		if err := s.SetChannelBindings(other.ID, []jam.Binding{{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}}); !errors.Is(err, jam.ErrBindingTaken) {
			t.Fatalf("rebind onto a taken binding: %v, want ErrBindingTaken", err)
		}
		if err := s.SetChannelBindings(ch.ID, []jam.Binding{{ConnectionID: c.ID, Ref: "ACME-2", Mode: jam.BindBoth}}); err != nil {
			t.Fatalf("SetChannelBindings: %v", err)
		}
		if _, ok := s.ChannelByBinding(c.ID, "ACME-1"); ok {
			t.Fatal("the old binding must be released")
		}
		if got, _ := s.ChannelByBinding(c.ID, "ACME-2"); got.ID != ch.ID {
			t.Fatalf("new binding = %+v", got)
		}
	})

	t.Run("channel_membership", func(t *testing.T) {
		s, p, _ := setup(t)
		ch := mustChannel(t, s, room(p, "eng"))
		u, _ := s.CreateUser(jam.User{Name: "alice"})
		legacy := ident.ID("standing-acme-impl-spider") // a grandfathered session id
		if err := s.JoinChannel(ch.ID, u.ID, 5); err != nil {
			t.Fatalf("JoinChannel: %v", err)
		}
		if err := s.JoinChannel(ch.ID, u.ID, 7); err != nil {
			t.Fatalf("JoinChannel again: %v", err)
		}
		if err := s.JoinChannel(ch.ID, legacy, 6); err != nil {
			t.Fatalf("JoinChannel legacy session: %v", err)
		}
		want := []jam.ChannelMember{{ParticipantID: legacy, JoinedSeq: 6, Wake: jam.WakeNamed}, {ParticipantID: u.ID, JoinedSeq: 5, Wake: jam.WakeNamed}}
		if got := s.ChannelMembers(ch.ID); !reflect.DeepEqual(got, want) {
			t.Fatalf("members = %+v, want %+v (joining twice is a no-op)", got, want)
		}
		if got := s.ChannelsOf(u.ID); len(got) != 1 || got[0] != ch.ID {
			t.Fatalf("ChannelsOf = %+v", got)
		}
		if err := s.LeaveChannel(ch.ID, u.ID, 9); err != nil {
			t.Fatalf("LeaveChannel: %v", err)
		}
		if err := s.LeaveChannel(ch.ID, u.ID, 10); err != nil {
			t.Fatalf("LeaveChannel when not a member is a no-op: %v", err)
		}
		if got := s.ChannelMembers(ch.ID); len(got) != 1 || got[0].ParticipantID != legacy {
			t.Fatalf("members after leave = %+v", got)
		}
		if len(s.ChannelsOf(u.ID)) != 0 {
			t.Fatal("ChannelsOf lists current memberships only")
		}
		if err := s.JoinChannel(ch.ID, u.ID, 12); err != nil {
			t.Fatalf("rejoin: %v", err)
		}
		if got := s.ChannelMembers(ch.ID); len(got) != 2 || got[1] != (jam.ChannelMember{ParticipantID: u.ID, JoinedSeq: 12, Wake: jam.WakeNamed}) {
			t.Fatalf("members after rejoin = %+v", got)
		}
		// Joining and leaving at the start of the log (seq 0) ends the membership.
		if err := s.JoinChannel(ch.ID, "usr_01j9q3zzzzzzzzzzzzzzzzzzzz", 0); err != nil {
			t.Fatal(err)
		}
		if err := s.LeaveChannel(ch.ID, "usr_01j9q3zzzzzzzzzzzzzzzzzzzz", 0); err != nil {
			t.Fatal(err)
		}
		if got := s.ChannelMembers(ch.ID); len(got) != 2 {
			t.Fatalf("members after a seq-0 join and leave = %+v", got)
		}
		if err := s.ArchiveChannel(ch.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.JoinChannel(ch.ID, u.ID, 20); !errors.Is(err, jam.ErrRemoved) {
			t.Fatalf("join archived: %v, want ErrRemoved", err)
		}
		if err := s.LeaveChannel(ch.ID, u.ID, 20); err != nil {
			t.Fatalf("leaving an archived channel is allowed: %v", err)
		}
	})

	t.Run("channel_member_wake", func(t *testing.T) {
		s, p, _ := setup(t)
		ch := mustChannel(t, s, room(p, "eng"))
		u, _ := s.CreateUser(jam.User{Name: "alice"})
		if err := s.SetChannelWake(ch.ID, u.ID, jam.WakeAll); err == nil {
			t.Fatal("a wake mode needs a current member")
		}
		if err := s.JoinChannel(ch.ID, u.ID, 5); err != nil {
			t.Fatal(err)
		}
		if got := s.ChannelMembers(ch.ID); len(got) != 1 || got[0].Wake != jam.WakeNamed {
			t.Fatalf("members = %+v, want wake named by default", got)
		}
		if err := s.SetChannelWake(ch.ID, u.ID, "sometimes"); err == nil {
			t.Fatal("an unknown wake mode is refused")
		}
		if err := s.SetChannelWake(ch.ID, u.ID, jam.WakeAll); err != nil {
			t.Fatalf("SetChannelWake: %v", err)
		}
		if got := s.ChannelMembers(ch.ID); len(got) != 1 || got[0].Wake != jam.WakeAll {
			t.Fatalf("members = %+v, want wake all", got)
		}
		if err := s.SetChannelWake("chn_01j9q3zzzzzzzzzzzzzzzzzzzz", u.ID, jam.WakeAll); !errors.Is(err, jam.ErrChannelNotFound) {
			t.Fatalf("unknown channel: %v", err)
		}
	})

	t.Run("work_log_worker", func(t *testing.T) {
		s, p, c := setup(t)
		work := mustChannel(t, s, jam.Channel{ProjectID: p.ID, Kind: jam.SourceWork, Key: string(c.ID) + "/ACME-7", Label: "ACME-7"})
		if work.Worker != "" {
			t.Fatalf("a new work log has no worker: %+v", work)
		}
		w := ident.New(ident.Session)
		if err := s.SetChannelWorker(work.ID, w); err != nil {
			t.Fatalf("SetChannelWorker: %v", err)
		}
		if got, _ := s.GetChannel(work.ID); got.Worker != w {
			t.Fatalf("worker = %q, want %q", got.Worker, w)
		}
		if err := s.SetChannelWorker(work.ID, ""); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetChannel(work.ID); got.Worker != "" {
			t.Fatalf("worker cleared = %q", got.Worker)
		}
		r := mustChannel(t, s, room(p, "eng"))
		if err := s.SetChannelWorker(r.ID, w); err == nil {
			t.Fatal("only a work log has a worker")
		}
	})

	t.Run("channel_resumed", func(t *testing.T) {
		s, p, _ := setup(t)
		r := mustChannel(t, s, room(p, "eng"))
		if r.ResumedAt != (time.Time{}) {
			t.Fatalf("a new channel has no Resume: %+v", r)
		}
		at := time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)
		if err := s.SetChannelResumed(r.ID, at); err != nil {
			t.Fatalf("SetChannelResumed: %v", err)
		}
		if got, _ := s.GetChannel(r.ID); !got.ResumedAt.Equal(at) {
			t.Fatalf("resumed at = %v, want %v", got.ResumedAt, at)
		}
		later := at.Add(time.Minute)
		if err := s.SetChannelResumed(r.ID, later); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetChannel(r.ID); !got.ResumedAt.Equal(later) {
			t.Fatalf("only the last Resume is kept: %v, want %v", got.ResumedAt, later)
		}
		if err := s.SetChannelResumed("chn_01j9q3zzzzzzzzzzzzzzzzzzzz", at); !errors.Is(err, jam.ErrChannelNotFound) {
			t.Fatalf("unknown channel: %v", err)
		}
	})

	t.Run("import_upgrades_legacy_kinds", func(t *testing.T) {
		s, p, c := setup(t)
		snap := s.ExportConfig()
		u1, u2, u3 := ident.New(ident.User), ident.New(ident.User), ident.New(ident.User)
		snap.Channels = append(snap.Channels,
			jam.Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: "chat", Key: string(u1) + "," + string(u2), Label: "a, b", Status: jam.StatusLive},
			jam.Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: "chat", Key: string(u1) + "," + string(u2) + "," + string(u3), Label: "a, b, c", Status: jam.StatusLive},
			jam.Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: "ticket", Key: string(c.ID) + "/ACME-7", Label: "ACME-7", Status: jam.StatusLive},
		)
		fresh := newStore(t)
		if err := fresh.ImportConfig(snap); err != nil {
			t.Fatalf("ImportConfig: %v", err)
		}
		for kind, n := range map[jam.SourceKind]int{jam.SourceDM: 1, jam.SourceGroup: 1, jam.SourceWork: 1} {
			if got := fresh.ListChannels(p.ID, kind); len(got) != n {
				t.Errorf("%s channels = %+v, want %d", kind, got, n)
			}
		}
	})

	t.Run("channel_reads_forward_only", func(t *testing.T) {
		s, p, _ := setup(t)
		ch := mustChannel(t, s, room(p, "eng"))
		u, _ := s.CreateUser(jam.User{Name: "alice"})
		if got := s.ChannelReads(u.ID); len(got) != 0 {
			t.Fatalf("fresh reads = %v", got)
		}
		for _, seq := range []int64{5, 3, 9} {
			if err := s.CommitChannelRead(u.ID, ch.ID, seq); err != nil {
				t.Fatal(err)
			}
		}
		if got := s.ChannelReads(u.ID); got[ch.ID] != 9 || len(got) != 1 {
			t.Fatalf("reads = %v, want %s at 9", got, ch.ID)
		}
		got := s.ChannelReads(u.ID)
		got[ch.ID] = 0
		if s.ChannelReads(u.ID)[ch.ID] != 9 {
			t.Fatal("ChannelReads must return a copy")
		}
	})

	t.Run("project_removal_archives_its_channels", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if err := s.RemoveProject("acme"); err != nil {
			t.Fatalf("RemoveProject: %v", err)
		}
		if got, ok := s.GetChannel(ch.ID); !ok || got.Status != jam.StatusArchived {
			t.Fatalf("a removed project's channels are archived, history kept: %+v, %v", got, ok)
		}
		if _, ok := s.ChannelByBinding(c.ID, "ACME-1"); ok {
			t.Fatal("their bindings take no more ingress")
		}
		// The ref is free for the project created under the old name.
		if err := s.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		again, _ := s.GetProject("acme")
		if again.ID == p.ID {
			t.Fatal("a project created under a removed one's name is a new project")
		}
		mustChannel(t, s, room(again, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
	})

	t.Run("connection_in_use_by_a_binding", func(t *testing.T) {
		s, p, c := setup(t)
		ch := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		if err := s.RemoveConnection(c.ID); !errors.Is(err, jam.ErrConnectionInUse) {
			t.Fatalf("remove bound connection: %v, want ErrConnectionInUse", err)
		}
		if err := s.ArchiveChannel(ch.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveConnection(c.ID); err != nil {
			t.Fatalf("remove after archive: %v", err)
		}
	})

	t.Run("roster_channels_are_rooms", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		if err := putRoom(s, "acme", jam.RoomBody{Name: "eng", Ref: "ACME-1"}); err != nil {
			t.Fatalf("PutRoom: %v", err)
		}
		if err := putRoom(s, "acme", jam.RoomBody{Name: "chat", Connection: "discord", Ref: "123"}); err != nil {
			t.Fatalf("PutRoom discord: %v", err)
		}
		want := []string{"chat discord 123", "eng discord ACME-1"}
		if got := roomSummary(s, "acme"); !reflect.DeepEqual(got, want) {
			t.Fatalf("rooms = %v, want %v", got, want)
		}
		if p, _ := s.GetProject("acme"); len(p.Roster.Channels) != 0 {
			t.Fatalf("the project doc holds no roster channels: %+v", p.Roster.Channels)
		}
		p, _ := s.GetProject("acme")
		rooms := s.ListChannels(p.ID, jam.SourceRoom)
		if len(rooms) != 2 || rooms[1].Key != "eng" || len(rooms[1].Bindings) != 1 || rooms[1].Bindings[0].Mode != jam.BindBoth {
			t.Fatalf("rooms = %+v", rooms)
		}
		d, ok := s.ConnectionOfKind("discord")
		if !ok || rooms[1].Bindings[0].ConnectionID != d.ID {
			t.Fatalf("the room binds the discord connection (created on demand): %+v, %+v", d, rooms[1].Bindings)
		}
		// An upsert by name rebinds the same room.
		if err := putRoom(s, "acme", jam.RoomBody{Name: "eng", Connection: "discord", Ref: "ACME-2"}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.ChannelByKey(p.ID, jam.SourceRoom, "eng"); got.ID != rooms[1].ID || got.Bindings[0].Ref != "ACME-2" {
			t.Fatalf("upserted room = %+v", got)
		}
		if err := putRoom(s, "acme", jam.RoomBody{Name: "x", Connection: "carrier-pigeon", Ref: "1"}); err == nil {
			t.Fatal("a service with no connection kind must be refused")
		}
		if err := putRoom(s, "acme", jam.RoomBody{Name: "x", Connection: "discord"}); err == nil {
			t.Fatal("a channel needs a ref")
		}
		// A room binds only a discord channel: never a tracker's issue.
		for _, conn := range []string{"linear", "github", "gitlab"} {
			if err := putRoom(s, "acme", jam.RoomBody{Name: "x", Connection: conn, Ref: "ACME-3"}); err == nil {
				t.Fatalf("a room on %s must be refused", conn)
			}
		}
		if err := jam.RemoveRoom(s, "acme", "eng"); err != nil {
			t.Fatalf("RemoveRoom: %v", err)
		}
		if got := roomSummary(s, "acme"); len(got) != 1 || got[0] != "chat discord 123" {
			t.Fatalf("rooms after remove = %v", got)
		}
		if got, _ := s.GetChannel(rooms[1].ID); got.Status != jam.StatusArchived {
			t.Fatalf("a removed room is archived: %+v", got)
		}
	})

	t.Run("demoted_rooms", func(t *testing.T) {
		s, p, _ := setup(t)
		c, err := s.CreateConnection(jam.Connection{Kind: "discord", Name: "discord"})
		if err != nil {
			t.Fatal(err)
		}
		// As the migration leaves two channels that shared a ref: the first
		// keeps ingress, the other only posts there.
		mustChannel(t, s, room(p, "zeta", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		alpha := mustChannel(t, s, room(p, "alpha", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindEgress}))
		// Re-saving the demoted channel unchanged keeps it as it is.
		if err := putRoom(s, "acme", jam.RoomBody{Name: "alpha", Connection: "discord", Ref: "ACME-1"}); err != nil {
			t.Fatalf("re-save demoted: %v", err)
		}
		if got, _ := s.GetChannel(alpha.ID); got.Bindings[0].Mode != jam.BindEgress {
			t.Fatalf("re-saved = %+v", got)
		}
	})

	t.Run("export_import_round_trips_channels", func(t *testing.T) {
		s, p, c := setup(t)
		live := mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
		gone := mustChannel(t, s, room(p, "old"))
		if err := s.ArchiveChannel(gone.ID); err != nil {
			t.Fatal(err)
		}
		u, _ := s.CreateUser(jam.User{Name: "alice"})
		if err := s.JoinChannel(live.ID, u.ID, 3); err != nil {
			t.Fatal(err)
		}
		snap := s.ExportConfig()
		if snap.Version != jam.ConfigSnapshotVersion || len(snap.Channels) != 2 {
			t.Fatalf("export = version %d, channels %+v", snap.Version, snap.Channels)
		}
		for _, pr := range snap.Projects {
			if len(pr.Roster.Channels) != 0 {
				t.Fatalf("rooms travel as channels, not roster channels: %+v", pr.Roster.Channels)
			}
		}
		s2 := newStore(t)
		if err := s2.ImportConfig(snap); err != nil {
			t.Fatalf("import: %v", err)
		}
		if got, _ := s2.GetChannel(live.ID); !reflect.DeepEqual(got, live) {
			t.Fatalf("imported = %+v, want %+v", got, live)
		}
		if got, _ := s2.GetChannel(gone.ID); got.Status != jam.StatusArchived {
			t.Fatalf("imported archived = %+v", got)
		}
		if len(s2.ChannelMembers(live.ID)) != 0 {
			t.Fatal("membership is runtime state and is not exported")
		}
		if got := roomSummary(s2, "acme"); len(got) != 1 || got[0] != "eng linear ACME-1" {
			t.Fatalf("imported rooms = %v", got)
		}
	})

	t.Run("import_v2_roster_channels_become_rooms", func(t *testing.T) {
		s := newStore(t)
		v2 := jam.ConfigSnapshot{Version: 2, Projects: []jam.Project{{Name: "acme", Roster: jam.Roster{Channels: []jam.RosterChannel{
			{Name: "eng", Service: "linear", Ref: "ACME-1"},
		}}}}}
		if err := s.ImportConfig(v2); err != nil {
			t.Fatalf("import: %v", err)
		}
		p, _ := s.GetProject("acme")
		rooms := s.ListChannels(p.ID, jam.SourceRoom)
		if len(rooms) != 1 || rooms[0].Key != "eng" || rooms[0].Bindings[0].Ref != "ACME-1" {
			t.Fatalf("rooms = %+v", rooms)
		}
		if snap := s.ExportConfig(); len(snap.Projects[0].Roster.Channels) != 0 {
			t.Fatalf("the stored doc no longer holds roster channels: %+v", snap.Projects[0].Roster.Channels)
		}
	})

	t.Run("import_rejects_inconsistent_channels", func(t *testing.T) {
		base := func() jam.ConfigSnapshot {
			s, p, c := setup(t)
			mustChannel(t, s, room(p, "eng", jam.Binding{ConnectionID: c.ID, Ref: "ACME-1", Mode: jam.BindBoth}))
			return s.ExportConfig()
		}
		cases := map[string]func(*jam.ConfigSnapshot){
			"bad id":             func(s *jam.ConfigSnapshot) { s.Channels[0].ID = "usr_01j9q3zzzzzzzzzzzzzzzzzzzz" },
			"unknown project":    func(s *jam.ConfigSnapshot) { s.Channels[0].ProjectID = "prj_01j9q3zzzzzzzzzzzzzzzzzzzz" },
			"unknown connection": func(s *jam.ConfigSnapshot) { s.Channels[0].Bindings[0].ConnectionID = "con_01j9q3zzzzzzzzzzzzzzzzzzzz" },
			"bad status":         func(s *jam.ConfigSnapshot) { s.Channels[0].Status = jam.StatusRemoved },
			"duplicate key": func(s *jam.ConfigSnapshot) {
				dup := s.Channels[0]
				dup.ID, dup.Bindings = ident.New(ident.Channel), nil
				s.Channels = append(s.Channels, dup)
			},
		}
		for name, mutate := range cases {
			t.Run(name, func(t *testing.T) {
				snap := base()
				mutate(&snap)
				if err := newStore(t).ImportConfig(snap); !errors.Is(err, jam.ErrInvalidConfig) {
					t.Fatalf("import: %v, want ErrInvalidConfig", err)
				}
			})
		}
	})
}

func putRoom(s jam.Store, project string, b jam.RoomBody) error {
	_, _, err := jam.PutRoom(s, project, b)
	return err
}

// roomSummary lists project's live rooms as "name connection-kind ref".
func roomSummary(s jam.Store, project string) []string {
	p, _ := s.GetProject(project)
	var out []string
	for _, r := range jam.ListRooms(s, p) {
		out = append(out, r.Name+" "+r.Kind+" "+r.Ref)
	}
	return out
}
