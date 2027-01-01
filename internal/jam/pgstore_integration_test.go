//go:build integration

package jam_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/intercom/intercompg"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/storetest"
	"github.com/aethons-tools/cove/internal/kittree"
	"github.com/aethons-tools/cove/internal/kittree/kittreetest"
)

// TestPostgresStoreConformance runs the shared Store conformance suite against a
// real Postgres. Set JAM_TEST_POSTGRES_DSN (e.g.
// "host=localhost port=5432 dbname=jam user=jam password=jam sslmode=disable").
func TestPostgresStoreConformance(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	storetest.RunConformance(t, func(t *testing.T) jam.Store {
		s, err := jam.NewPostgresStore(context.Background(), dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatalf("TruncateAllForTest: %v", err)
		}
		return s
	})
}

// TestPostgresStoreFailsClosedOnBadDSN asserts the fail-closed startup invariant:
// an unreachable DSN yields an error, not a usable store.
func TestPostgresStoreFailsClosedOnBadDSN(t *testing.T) {
	if os.Getenv("JAM_TEST_POSTGRES_DSN") == "" {
		t.Skip("integration only")
	}
	if _, err := jam.NewPostgresStore(context.Background(),
		"host=127.0.0.1 port=1 dbname=nope user=nope password=x sslmode=disable connect_timeout=1", nil); err == nil {
		t.Fatal("NewPostgresStore must fail closed on an unreachable DSN")
	}
}

// TestPostgresHumansMigration: project docs written before the registry carry
// roster humans; the first load migrates them into users, memberships,
// accounts and legacy aliases, clears the docs, and marks it done — so a
// later load changes nothing and serves the same members.
func TestPostgresHumansMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatalf("TruncateAllForTest: %v", err)
	}
	for _, stmt := range []string{
		`DELETE FROM jam_settings WHERE key = 'roster_schema'`,
		`INSERT INTO participants (id, kind) VALUES ('prj_01j9q3aaaaaaaaaaaaaaaaaaaa', 'prj'), ('prj_01j9q3bbbbbbbbbbbbbbbbbbbb', 'prj')`,
		`INSERT INTO projects (name, id, doc) VALUES ('acme', 'prj_01j9q3aaaaaaaaaaaaaaaaaaaa', '{"name":"acme","id":"prj_01j9q3aaaaaaaaaaaaaaaaaaaa","roster":{"humans":[
			{"name":"alice","handle":"@alice","login":"auth0|a","delivery":[{"service":"discord","address":"inbox-a","user_id":"111"}]}]}}')`,
		`INSERT INTO projects (name, id, doc) VALUES ('beta', 'prj_01j9q3bbbbbbbbbbbbbbbbbbbb', '{"name":"beta","id":"prj_01j9q3bbbbbbbbbbbbbbbbbbbb","roster":{"humans":[{"name":"alice"}]}}')`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	m := open()
	id, ok := m.LookupName(ident.User, "alice")
	if !ok || len(m.ListUsers()) != 1 {
		t.Fatalf("users = %+v", m.ListUsers())
	}
	// A roster handle was a Linear @-handle: it moves to the linear
	// connection, and is no member's handle (a code host login).
	alice, ok := jam.MemberByLogin(m, "acme", "auth0|a")
	if !ok || alice.User.ID != id || alice.Handle != "" {
		t.Fatalf("acme alice = %+v, %v", alice, ok)
	}
	if _, ok := m.ConnectionOfKind("discord"); ok {
		t.Fatal("alice's discord delivery made a discord connection")
	}
	if lin, ok := m.ConnectionOfKind("linear"); !ok {
		t.Fatal("no linear connection for alice's roster handle")
	} else if a, ok := m.AccountByHandle(lin.ID, "@alice"); !ok || a.UserID != id {
		t.Fatalf("alice's roster handle = %+v, %v; want her linear account", a, ok)
	}
	if got, ok := m.LegacyHumanAlias("beta", "alice"); !ok || got != id {
		t.Fatalf("beta alias = %q, %v", got, ok)
	}
	var stored int
	if err := m.Pool().QueryRow(ctx, `SELECT count(*) FROM projects WHERE jsonb_array_length(coalesce(doc->'roster'->'humans', '[]')) > 0`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("project docs still holding humans = %d, %v", stored, err)
	}

	again := open()
	if got, _ := again.LookupName(ident.User, "alice"); got != id || len(again.ListUsers()) != 1 {
		t.Fatalf("reload: alice = %q, users %+v", got, again.ListUsers())
	}
	if ms := (jam.ProjectMembers{Store: again}).Members("beta"); len(ms) != 1 || ms[0].User.Name != "alice" {
		t.Fatalf("reload: beta members = %+v", ms)
	}
	// AddPerson through the reloaded store persists to the registry.
	if err := jam.AddPerson(again, "beta", jam.Human{Name: "bob", Handle: "@bob"}); err != nil {
		t.Fatal(err)
	}
	if ms := (jam.ProjectMembers{Store: open()}).Members("beta"); len(ms) != 2 {
		t.Fatalf("after AddPerson + reload: beta members = %+v", ms)
	}
}

// TestPostgresDropsDiscordAtUpgrade: a store an older Jam left with Discord
// data drops it at first start (migration 0057) and logs each thing it
// drops: the discord connection and its account (kept removed, so past
// messages keep their author's name), a member's delivery
// addresses, channel bindings and a project's chat service. Each room keeps
// its name, members and history, and the rest of the registry stays.
func TestPostgresDropsDiscordAtUpgrade(t *testing.T) {
	ctx := context.Background()
	dsn := freshSchemaDSN(t)
	if err := jam.MigrateUpToForTest(ctx, dsn, 56); err != nil {
		t.Fatalf("migrate to 56: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	history, err := intercompg.New(ctx, pool, nil)
	if err != nil {
		t.Fatal(err)
	}

	const (
		prj  = "prj_01j9q3aaaaaaaaaaaaaaaaaaaa"
		usr  = "usr_01j9q3aaaaaaaaaaaaaaaaaaaa"
		disc = "con_01j9q3aaaaaaaaaaaaaaaaaaaa"
		lin  = "con_01j9q3bbbbbbbbbbbbbbbbbbbb"
		acc  = "acc_01j9q3aaaaaaaaaaaaaaaaaaaa"
		room = "chn_01j9q3aaaaaaaaaaaaaaaaaaaa"
		work = "chn_01j9q3bbbbbbbbbbbbbbbbbbbb"
	)
	for _, stmt := range []string{
		`INSERT INTO jam_settings (key, doc) VALUES ('roster_schema', '6')`,
		`INSERT INTO participants (id, kind, short_id) VALUES ('` + prj + `', 'prj', NULL), ('` + usr + `', 'usr', NULL), ('` + disc + `', 'con', NULL),
			('` + lin + `', 'con', NULL), ('` + acc + `', 'acc', 1), ('` + room + `', 'chn', 1), ('` + work + `', 'chn', 2)`,
		`INSERT INTO short_id_seq (kind, next) VALUES ('acc', 2), ('chn', 3) ON CONFLICT (kind) DO UPDATE SET next = EXCLUDED.next`,
		`INSERT INTO projects (name, id, doc) VALUES ('acme', '` + prj + `',
			'{"name":"acme","id":"` + prj + `","roster":{},"chat_service":"` + disc + `"}')`,
		`INSERT INTO users (id, name, status, doc) VALUES ('` + usr + `', 'alice', 'live', '{"id":"` + usr + `","name":"alice","status":"live"}')`,
		`INSERT INTO connections (id, kind, name, status, doc) VALUES
			('` + disc + `', 'discord', 'discord', 'live', '{"id":"` + disc + `","kind":"discord","name":"discord","status":"live"}'),
			('` + lin + `', 'linear', 'linear', 'live', '{"id":"` + lin + `","kind":"linear","name":"linear","status":"live"}')`,
		`INSERT INTO accounts (id, connection_id, service_uid, handle, user_id, status, doc) VALUES ('` + acc + `', '` + disc + `', '111', 'alice.d', '` + usr + `', 'live',
			'{"id":"` + acc + `","connection_id":"` + disc + `","service_uid":"111","handle":"alice.d","user_id":"` + usr + `","status":"live"}')`,
		`INSERT INTO memberships (project_id, user_id, delivery) VALUES ('` + prj + `', '` + usr + `', '[{"service":"discord","address":"inbox-a"}]')`,
		`INSERT INTO channels (id, project_id, kind, key, status, doc) VALUES
			('` + room + `', '` + prj + `', 'room', 'ops', 'live', '{"id":"` + room + `","project_id":"` + prj + `","kind":"room","key":"ops","label":"Ops","status":"live",
				"bindings":[{"connection_id":"` + disc + `","ref":"42","mode":"both"}]}'),
			('` + work + `', '` + prj + `', 'work', '` + lin + `/ACME-1', 'live', '{"id":"` + work + `","project_id":"` + prj + `","kind":"work","key":"` + lin + `/ACME-1","label":"ACME-1","status":"live",
				"bindings":[{"connection_id":"` + lin + `","ref":"ACME-1","mode":"both"}]}')`,
		`INSERT INTO channel_bindings (channel_id, connection_id, ref, mode, live) VALUES
			('` + room + `', '` + disc + `', '42', 'both', true), ('` + work + `', '` + lin + `', 'ACME-1', 'both', true)`,
		`INSERT INTO channel_members (channel_id, participant_id, joined_seq) VALUES ('` + room + `', '` + usr + `', 0)`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	for _, m := range []intercom.Squawk{{Channel: room, From: acc, Body: "from Discord"}, {Channel: room, From: usr, Body: "from Jam"}} {
		if _, err := history.Append(m, nil); err != nil {
			t.Fatal(err)
		}
	}

	var logged bytes.Buffer
	s, err := jam.NewPostgresStore(ctx, dsn, slog.New(slog.NewTextHandler(&logged, nil)))
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	t.Cleanup(s.Close)

	for _, want := range []string{
		`msg="pgstore: removed a discord connection and its accounts" connection=` + disc + ` name=discord status=live accounts=1`,
		`msg="pgstore: dropped a member's delivery addresses" project=` + prj + ` user=` + usr + ` addresses=1`,
		`msg="pgstore: dropped a channel's bindings" channel=` + room + ` kind=room key=ops bindings=1`,
		`msg="pgstore: dropped a channel's bindings" channel=` + work + ` kind=work key=` + lin + `/ACME-1 bindings=1`,
		`msg="pgstore: dropped a project's chat service" project=` + prj + ` name=acme chat_service=` + disc,
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logged.String())
		}
	}
	if c, ok := s.GetConnection(disc); !ok || c.Status != jam.StatusRemoved {
		t.Errorf("discord connection = %+v, %v; want it removed", c, ok)
	}
	if a, ok := s.GetAccount(acc); !ok || a.Status != jam.StatusRemoved {
		t.Errorf("account = %+v, %v; want it removed", a, ok)
	}
	// A past message from the account keeps its author's name.
	if e, _ := s.Resolve(acc); e.Name != "alice.d" {
		t.Errorf("the account resolves to %+v; want its handle", e)
	}
	if len(s.ListAccounts(disc)) != 0 || slices.ContainsFunc(s.ListConnections(), func(c jam.Connection) bool { return c.ID == disc }) {
		t.Error("the discord connection or its account is still live")
	}
	if c, ok := s.GetConnection(lin); !ok || c.Status != jam.StatusLive {
		t.Errorf("linear connection = %+v, %v; want it kept", c, ok)
	}
	if !s.IsMember(prj, usr) {
		t.Error("alice is no longer a member")
	}
	if ch, ok := s.GetChannel(room); !ok || ch.Status != jam.StatusLive || ch.Key != "ops" || ch.Label != "Ops" {
		t.Errorf("room = %+v, %v; want it kept", ch, ok)
	}
	if ms := s.ChannelMembers(room); len(ms) != 1 || ms[0].ParticipantID != usr {
		t.Errorf("room members = %+v, want alice", ms)
	}
	if got := history.ChannelSince(room, 0, 0); len(got) != 2 || got[0].Body != "from Discord" || got[1].Body != "from Jam" {
		t.Errorf("room history = %+v", got)
	}
	if ch, ok := s.GetChannel(work); !ok || ch.Status != jam.StatusLive {
		t.Errorf("work log = %+v, %v; want it kept", ch, ok)
	}
	var table *string
	var delivery, stale int
	if err := pool.QueryRow(ctx, `SELECT to_regclass('channel_bindings')::text`).Scan(&table); err != nil || table != nil {
		t.Errorf("channel_bindings = %v, %v; want it dropped", table, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'memberships' AND column_name = 'delivery' AND table_schema = current_schema()`).Scan(&delivery); err != nil || delivery != 0 {
		t.Errorf("memberships.delivery columns = %d, %v; want none", delivery, err)
	}
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM projects WHERE doc ? 'chat_service') + (SELECT count(*) FROM channels WHERE doc ? 'bindings')`).Scan(&stale); err != nil || stale != 0 {
		t.Errorf("docs still holding a chat service or bindings = %d, %v", stale, err)
	}

	// The next start drops nothing more.
	logged.Reset()
	again, err := jam.NewPostgresStore(ctx, dsn, slog.New(slog.NewTextHandler(&logged, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	if strings.Contains(logged.String(), "dropped") {
		t.Errorf("a second start dropped more:\n%s", logged.String())
	}
}

// TestPostgresPolicyRefsMigration: a store at roster_schema 2 whose policy
// still names people "human:<name>" and whose personal session has no owner
// id is moved to user ids at load (step 3), once.
func TestPostgresPolicyRefsMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatalf("TruncateAllForTest: %v", err)
	}
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(s, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRole("acme", jam.Role{Name: "impl", Scope: jam.Scope{Addressing: []string{"human:alice", "human:*"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInstance(jam.Instance{ActorID: "p1", Project: "acme", Role: "impl", Owner: "alice", SessionKind: jam.SessionKindPersonal}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `UPDATE jam_settings SET doc = '2' WHERE key = 'roster_schema'`); err != nil {
		t.Fatal(err)
	}
	alice, _ := s.LookupName(ident.User, "alice")

	m := open()
	if r, _ := m.GetRole("acme", "impl"); len(r.Scope.Addressing) != 2 || r.Scope.Addressing[0] != "user:"+string(alice) || r.Scope.Addressing[1] != "user:*" {
		t.Fatalf("addressing = %v", r.Scope.Addressing)
	}
	if inst, _ := m.GetInstance("p1"); inst.OwnerID != alice {
		t.Fatalf("owner id = %q, want %q", inst.OwnerID, alice)
	}
	if r, _ := open().GetRole("acme", "impl"); r.Scope.Addressing[0] != "user:"+string(alice) {
		t.Fatalf("reload: addressing = %v", r.Scope.Addressing)
	}
}

// TestPostgresRoomsMigration: a store at roster_schema 4 whose project doc
// still holds roster channels gets them as rooms at load, once; the doc drops
// them, and the rooms and a reload agree.
func TestPostgresRoomsMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatalf("TruncateAllForTest: %v", err)
	}
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE jam_settings SET doc = '4' WHERE key = 'roster_schema'`,
		`UPDATE projects SET doc = jsonb_set(doc, '{roster}', '{"channels":[{"name":"eng","service":"linear","ref":"ACME-1"}]}') WHERE name = 'acme'`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	m := open()
	p, _ := m.GetProject("acme")
	rooms := m.ListChannels(p.ID, jam.SourceRoom)
	if len(rooms) != 1 || rooms[0].Key != "eng" {
		t.Fatalf("rooms = %+v", rooms)
	}
	var stored int
	if err := m.Pool().QueryRow(ctx, `SELECT count(*) FROM projects WHERE jsonb_array_length(coalesce(doc->'roster'->'channels', '[]')) > 0`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("project docs still holding channels = %d, %v", stored, err)
	}
	again := open()
	if got := again.ListChannels(p.ID, jam.SourceRoom); len(got) != 1 || got[0].ID != rooms[0].ID {
		t.Fatalf("reload: rooms = %+v", got)
	}
	if err := again.JoinChannel(rooms[0].ID, "standing-acme-impl-spider", 4); err != nil {
		t.Fatalf("join a grandfathered session: %v", err)
	}
	if got := open().ChannelMembers(rooms[0].ID); len(got) != 1 {
		t.Fatalf("reload: members = %+v", got)
	}
	// A membership that ended at seq 0 stays ended across a reload.
	if err := again.LeaveChannel(rooms[0].ID, "standing-acme-impl-spider", 0); err != nil {
		t.Fatal(err)
	}
	if got := open().ChannelMembers(rooms[0].ID); len(got) != 0 {
		t.Fatalf("reload after leave: members = %+v", got)
	}
	if err := again.RemoveProject("acme"); err != nil {
		t.Fatalf("RemoveProject with rooms: %v", err)
	}
	if got, ok := open().GetChannel(rooms[0].ID); !ok || got.Status != jam.StatusArchived {
		t.Fatalf("a removed project's rooms are archived: %+v, %v", got, ok)
	}
}

// TestPostgresConversationKindsMigration: a store from before the
// conversation kinds — chats and ticket channels, memberships with no wake
// mode — loads with dm, group and work kinds (migration 0026) and every
// membership waking on named; wake modes and workers survive a reload.
func TestPostgresConversationKindsMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	conn, err := s.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	u1, u2, u3 := ident.New(ident.User), ident.New(ident.User), ident.New(ident.User)
	mk := func(kind jam.SourceKind, key string) jam.Channel {
		t.Helper()
		c, err := s.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: kind, Key: key, Label: key})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	dm := mk(jam.SourceDM, string(u1)+","+string(u2))
	group := mk(jam.SourceGroup, string(u1)+","+string(u2)+","+string(u3))
	work := mk(jam.SourceWork, string(conn.ID)+"/ACME-7")
	if err := s.JoinChannel(dm.ID, u1, 1); err != nil {
		t.Fatal(err)
	}
	// Put the database back the way an older Jam left it.
	for _, stmt := range []string{
		`UPDATE channels SET kind = 'chat' WHERE kind IN ('dm', 'group')`,
		`UPDATE channels SET kind = 'ticket' WHERE kind = 'work'`,
		`UPDATE channels SET doc = jsonb_set(doc, '{kind}', to_jsonb(kind))`,
		`ALTER TABLE channel_members DROP COLUMN wake`,
		`DELETE FROM schema_migrations WHERE version = 26`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	m := open()
	for c, want := range map[ident.ID]jam.SourceKind{dm.ID: jam.SourceDM, group.ID: jam.SourceGroup, work.ID: jam.SourceWork} {
		if got, ok := m.GetChannel(c); !ok || got.Kind != want {
			t.Errorf("channel %s = %+v, want kind %s", c, got, want)
		}
	}
	if got := m.ChannelMembers(dm.ID); len(got) != 1 || got[0].Wake != jam.WakeNamed {
		t.Fatalf("members = %+v, want wake named", got)
	}
	if err := m.SetChannelWake(dm.ID, u1, jam.WakeAll); err != nil {
		t.Fatal(err)
	}
	w := ident.New(ident.Session)
	if err := m.SetChannelWorker(work.ID, w); err != nil {
		t.Fatal(err)
	}
	again := open()
	if got := again.ChannelMembers(dm.ID); len(got) != 1 || got[0].Wake != jam.WakeAll {
		t.Fatalf("reload: members = %+v, want wake all", got)
	}
	if got, _ := again.GetChannel(work.ID); got.Worker != w {
		t.Fatalf("reload: worker = %q, want %q", got.Worker, w)
	}
}

// TestPostgresProjectRefsMigration: a store from before 1b-2a — roles keyed
// by project name, grants and instances naming projects by name — loads with
// roles keyed by project id (migration 0013) and grants and instances naming
// projects by id (registry step 6), once.
func TestPostgresProjectRefsMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatalf("TruncateAllForTest: %v", err)
	}
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRole("acme", jam.Role{Name: "impl"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddActor(jam.Actor{ID: "a1", TokenHash: "h1", Grants: []jam.Grant{{Project: "acme", Role: "impl"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInstance(jam.Instance{ActorID: "i1", Project: "acme", Role: "impl"}); err != nil {
		t.Fatal(err)
	}
	acme, _ := s.GetProject("acme")
	// Put the database back the way an older Jam left it.
	for _, stmt := range []string{
		`ALTER TABLE roles DROP CONSTRAINT roles_pkey`,
		`ALTER TABLE roles ADD COLUMN project text`,
		`UPDATE roles SET project = (SELECT name FROM projects WHERE id = roles.project_id)`,
		`ALTER TABLE roles DROP COLUMN project_id`,
		`ALTER TABLE roles ALTER COLUMN project SET NOT NULL`,
		`ALTER TABLE roles ADD PRIMARY KEY (project, name)`,
		`DELETE FROM schema_migrations WHERE version = 13`,
		`UPDATE actors SET doc = jsonb_set(doc, '{grants,0,project}', '"acme"')`,
		`UPDATE instances SET doc = jsonb_set(doc, '{project}', '"acme"')`,
		`UPDATE jam_settings SET doc = '5' WHERE key = 'roster_schema'`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	m := open()
	if _, ok := m.GetRole("acme", "impl"); !ok {
		t.Fatal("role lost")
	}
	if _, ok := m.GetRole(string(acme.ID), "impl"); !ok {
		t.Fatal("role not found by project id")
	}
	if a, ok := m.Lookup("h1"); !ok || a.Grants[0].Project != string(acme.ID) {
		t.Fatalf("grant = %+v", a.Grants)
	}
	if i, ok := m.GetInstance("i1"); !ok || i.Project != string(acme.ID) {
		t.Fatalf("instance = %+v", i)
	}
	var stored string
	if err := m.Pool().QueryRow(ctx, `SELECT doc->>'project' FROM instances WHERE actor_id = 'i1'`).Scan(&stored); err != nil || stored != string(acme.ID) {
		t.Fatalf("stored instance project = %q, %v", stored, err)
	}
	if again := open(); func() bool { _, ok := again.GetRole("acme", "impl"); return !ok }() {
		t.Fatal("reload lost the role")
	}
}

// TestPostgresShareGrantsReload proves share grants survive a reload and that
// removals persist.
func TestPostgresShareGrantsReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser(jam.User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Unix(2_000_000, 0).UTC()
	g := jam.ShareGrant{SessionID: "ses_1", UserID: u.ID, Rights: []string{"preview", "ssh"}, ExpiresAt: exp, CreatedAt: exp.Add(-time.Hour), GrantedBy: "op:local"}
	if err := s.PutShareGrant(g); err != nil {
		t.Fatal(err)
	}
	again := open()
	if got := again.ShareGrants("ses_1"); len(got) != 1 || !reflect.DeepEqual(got[0], g) {
		t.Fatalf("reload: grants = %+v", got)
	}
	if err := again.RemoveShareGrantsOf("ses_1"); err != nil {
		t.Fatal(err)
	}
	if got := open().ShareGrants("ses_1"); len(got) != 0 {
		t.Fatalf("reload after remove: grants = %+v", got)
	}
}

// TestPostgresPushSubscriptionsReload proves push subscriptions survive a
// reload, that eviction and removal persist, and that RemoveUser drops them.
func TestPostgresPushSubscriptionsReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser(jam.User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.CreateUser(jam.User{Name: "dave"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(2_000_000, 0).UTC()
	p := jam.PushSubscription{Endpoint: "https://push/1", UserID: u.ID, P256dh: "k", Auth: "a", UserAgent: "ua", CreatedAt: at, LastOKAt: at}
	if err := s.PutPushSubscription(p); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < jam.MaxPushSubscriptionsPerUser; i++ { // pushes p out
		q := p
		q.Endpoint = fmt.Sprintf("https://push/more/%02d", i)
		q.CreatedAt = at.Add(time.Duration(i+1) * time.Minute)
		if err := s.PutPushSubscription(q); err != nil {
			t.Fatal(err)
		}
	}
	d := p
	d.Endpoint, d.UserID = "https://push/dave", v.ID
	if err := s.PutPushSubscription(d); err != nil {
		t.Fatal(err)
	}
	touched := at.Add(time.Hour)
	if err := s.TouchPushSubscription(d.Endpoint, touched); err != nil {
		t.Fatal(err)
	}
	again := open()
	if got := again.PushSubscriptions(u.ID); len(got) != jam.MaxPushSubscriptionsPerUser || got[0].Endpoint != "https://push/more/00" {
		t.Fatalf("reload: %d subs, first %+v", len(got), got[:1])
	}
	d.LastOKAt = touched
	if got := again.PushSubscriptions(v.ID); len(got) != 1 || !reflect.DeepEqual(got[0], d) {
		t.Fatalf("reload: dave = %+v", got)
	}
	if err := again.RemoveUser(u.ID); err != nil {
		t.Fatal(err)
	}
	third := open()
	if len(third.PushSubscriptions(u.ID)) != 0 || len(third.PushSubscriptions(v.ID)) != 1 {
		t.Fatal("reload after RemoveUser: wrong rows")
	}
	// A config write that tombstones a user drops their subscriptions too.
	tomb, _ := third.GetUser(v.ID)
	tomb.Status, tomb.Logins, tomb.OIDC = jam.StatusRemoved, nil, nil
	if err := third.ApplyConfig(jam.ConfigWrite{Users: []jam.User{tomb}}); err != nil {
		t.Fatal(err)
	}
	if len(third.PushSubscriptions(v.ID)) != 0 || len(open().PushSubscriptions(v.ID)) != 0 {
		t.Fatal("config-write user removal kept subscriptions")
	}
}

// TestPostgresKitSourceReload proves kit version provenance and the tracked
// source survive a reload.
func TestPostgresKitSourceReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_000_000, 0).UTC()
	vsrc := &jam.KitSource{Repo: "https://github.com/acme/kits", Dir: "web", Ref: "main", Commit: strings.Repeat("a", 40)}
	tr, blobs := kittreetest.Tree(t, "kit.yml", "kind: studio\n")
	if _, err := s.PushKitVersion("web", tr.Hash(), jam.KitObjects{Trees: []kittree.Tree{tr}, Blobs: blobs}, jam.KitVersionMeta{PushedAt: at, Source: vsrc}, nil); err != nil {
		t.Fatal(err)
	}
	tracked := &jam.KitSource{Repo: "https://github.com/acme/kits", Dir: "web", Ref: "main"}
	if err := s.SetKitSource("web", tracked); err != nil {
		t.Fatal(err)
	}
	k, ok := open().GetKit("web")
	if !ok {
		t.Fatal("kit missing after reload")
	}
	if got := k.Meta[1]; !got.PushedAt.Equal(at) || !reflect.DeepEqual(got.Source, vsrc) {
		t.Fatalf("reload meta = %+v", got)
	}
	if !reflect.DeepEqual(k.Source, tracked) {
		t.Fatalf("reload source = %+v", k.Source)
	}
}

// TestPostgresPutKitDocsAtomic proves a failing upsert rolls the whole batch
// back. The failure is injected with a NUL byte in the second kit's name:
// Postgres text cannot hold it, so that upsert errors after the first one ran
// inside the transaction (the kits table has no length limit to violate).
func TestPostgresPutKitDocsAtomic(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PushKit("existing", `{"kind":"studio"}`); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetKit("existing")
	changed := jam.Kit{Name: "existing", Current: 1, Versions: map[int]string{1: `{"kind":"studio","prompt":"new"}`}}
	bad := jam.Kit{Name: "bad\x00name", Current: 1, Versions: map[int]string{1: `{"kind":"studio"}`}}
	if err := s.PutKitDocs([]jam.Kit{changed, bad}, jam.KitObjects{}); err == nil {
		t.Fatal("PutKitDocs must fail when an upsert fails")
	}
	for label, st := range map[string]*jam.PostgresStore{"cache": s, "reopen": open()} {
		got, ok := st.GetKit("existing")
		if !ok || !reflect.DeepEqual(got, before) {
			t.Fatalf("%s: existing = %+v ok=%v, want %+v", label, got, ok, before)
		}
		if len(st.ListKits()) != 1 {
			t.Fatalf("%s: kits = %+v", label, st.ListKits())
		}
	}
	// And a good batch persists across reopen.
	ok1 := jam.Kit{Name: "k1", Current: 1, Versions: map[int]string{1: `{"kind":"studio"}`}}
	ok2 := jam.Kit{Name: "k2", Current: 1, Versions: map[int]string{1: `{"kind":"studio"}`}}
	if err := s.PutKitDocs([]jam.Kit{ok1, ok2}, jam.KitObjects{}); err != nil {
		t.Fatal(err)
	}
	re := open()
	for _, n := range []string{"k1", "k2"} {
		if _, ok := re.GetKit(n); !ok {
			t.Fatalf("%s missing after reopen", n)
		}
	}
}

// TestPostgresApplyConfigAtomic: a config write whose last statement fails
// (NUL in a role name) leaves nothing behind, in the cache or after a reopen;
// a good write survives a reopen, marks included.
func TestPostgresApplyConfigAtomic(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	empty := func(st jam.Store) bool {
		return len(st.ListUsers())+len(st.ListKits())+len(st.ListDestinations())+len(st.ListConfigMarks())+len(st.ListProjects()) == 0
	}
	bad, _, _, pid := storetest.ConfigWriteFixture()
	bad.Roles = append(bad.Roles, jam.ConfigRoleWrite{ProjectID: pid, Role: jam.Role{Name: "bad\x00role"}})
	if err := s.ApplyConfig(bad); err == nil {
		t.Fatal("a NUL in a role name must fail the write")
	}
	if !empty(s) {
		t.Fatal("cache holds a partial write")
	}
	r, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !empty(r) {
		t.Fatal("database holds a partial write")
	}
	r.Close()

	good, _, _, _ := storetest.ConfigWriteFixture()
	if err := s.ApplyConfig(good); err != nil {
		t.Fatal(err)
	}
	r, err = jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if marks := r.ListConfigMarks(); len(marks) != 2 {
		t.Fatalf("marks after reopen: %+v", marks)
	}
	if _, ok := r.GetRole("app", "ic"); !ok {
		t.Fatal("role lost on reopen")
	}
	// Tombstoning a project persists the same as the cache: archived
	// channels and the full tombstone, also after a reopen.
	p, _ := r.GetProject("app")
	room, _ := r.ChannelByKey(p.ID, jam.SourceRoom, "ops")
	if err := s.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{{ID: p.ID, Name: "app", Status: jam.StatusRemoved}}}); err != nil {
		t.Fatal(err)
	}
	r2, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	for _, st := range []jam.Store{s, r2} {
		tp, ok := st.GetProject(string(p.ID))
		if !ok || tp.Status != jam.StatusRemoved || tp.ChatService != p.ChatService {
			t.Fatalf("tombstone %+v", tp)
		}
		if c, _ := st.GetChannel(room.ID); c.Status != jam.StatusArchived {
			t.Fatalf("room %+v", c)
		}
	}
}

// TestPostgresConfigSourcePersists: the tracked source survives a reopen,
// whether set directly or by an apply, and a clear is durable.
func TestPostgresConfigSourcePersists(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	src := jam.ConfigSource{Repo: "https://github.com/acme/jam", Dir: "cfg", Ref: "main", Commit: "c1", AppliedAt: time.Unix(300, 0).UTC()}
	if err := s.ApplyConfig(jam.ConfigWrite{ConfigSource: &src}); err != nil {
		t.Fatal(err)
	}
	r, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.GetConfigSource()
	r.Close()
	if !ok || got.Repo != src.Repo || got.Dir != "cfg" || got.Commit != "c1" || !got.AppliedAt.Equal(src.AppliedAt) {
		t.Fatalf("after reopen: %+v %v", got, ok)
	}
	if err := s.SetConfigSource(nil); err != nil {
		t.Fatal(err)
	}
	r, err = jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, ok := r.GetConfigSource(); ok {
		t.Fatal("a cleared source came back on reopen")
	}
}

// TestPostgresKitObjectsFailedTxLeavesCache: a kit write whose transaction
// fails after its objects were inserted leaves neither the objects nor the
// docs, in the cache or after a reopen.
func TestPostgresKitObjectsFailedTxLeavesCache(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	tr, blobs := kittreetest.Tree(t, "kit.yml", "kind: studio\n", "run.sh*", "echo\n")
	objs := jam.KitObjects{Trees: []kittree.Tree{tr}, Blobs: blobs}
	good := jam.Kit{Name: "good", Current: 1, Trees: map[int]string{1: tr.Hash()}}
	bad := jam.Kit{Name: "bad\x00name", Current: 1, Trees: map[int]string{1: tr.Hash()}}
	if err := s.PutKitDocs([]jam.Kit{good, bad}, objs); err == nil {
		t.Fatal("PutKitDocs must fail when an upsert fails")
	}
	for label, st := range map[string]*jam.PostgresStore{"cache": s, "reopen": open()} {
		if _, ok := st.KitTree(tr.Hash()); ok {
			t.Fatalf("%s: the tree survived a failed write", label)
		}
		for sha := range blobs {
			if _, ok := st.KitBlob(sha); ok {
				t.Fatalf("%s: a blob survived a failed write", label)
			}
		}
		if _, ok := st.GetKit("good"); ok {
			t.Fatalf("%s: the doc survived a failed write", label)
		}
	}
}

// TestPostgresLoadRefusesCorruptKitObjects: a tree row whose entries do not
// hash to its key, or a blob row whose bytes or size do not match, stops the
// store from opening.
func TestPostgresLoadRefusesCorruptKitObjects(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	t.Cleanup(func() { _ = s.TruncateAllForTest(ctx) })
	for _, tc := range []struct{ name, corrupt, want string }{
		{"tree", `UPDATE kit_trees SET entries = '[]'`, "kit_trees"},
		{"blob bytes", `UPDATE kit_blobs SET bytes = 'tampered'::bytea`, "kit_blobs"},
		{"blob size", `UPDATE kit_blobs SET size = size + 1`, "kit_blobs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.TruncateAllForTest(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PushKit("app", "kind: studio\n"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Pool().Exec(ctx, tc.corrupt); err != nil {
				t.Fatal(err)
			}
			re, err := jam.NewPostgresStore(ctx, dsn, nil)
			if err == nil {
				re.Close()
				t.Fatal("a corrupt kit object must refuse the open")
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "tampered") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TestPostgresKitDraftSurvivesReopen: a draft row and its loose tree load
// back on open.
func TestPostgresKitDraftSurvivesReopen(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	tr, blobs := kittreetest.Tree(t, "kit.yml", "kind: studio\n")
	if _, err := s.PushKitVersion("app", tr.Hash(), jam.KitObjects{Trees: []kittree.Tree{tr}, Blobs: blobs}, jam.KitVersionMeta{PushedAt: time.Unix(10, 0).UTC()}, nil); err != nil {
		t.Fatal(err)
	}
	dt, dblobs, err := kittree.BuildFiles(kittreetest.Files("notes.md", "draft\n"))
	if err != nil {
		t.Fatal(err)
	}
	d := jam.KitDraft{Kit: "app", Base: 1, Tree: dt.Hash(), OpenedAt: time.Unix(20, 0).UTC(), UpdatedAt: time.Unix(30, 0).UTC(), Actor: "local"}
	if err := s.PutKitDraft(d, jam.KitObjects{Trees: []kittree.Tree{dt}, Blobs: dblobs}); err != nil {
		t.Fatal(err)
	}
	again, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	got, ok := again.GetKitDraft("app")
	if !ok || got.Tree != d.Tree || got.Base != 1 || got.Actor != "local" || !got.OpenedAt.Equal(d.OpenedAt) || !got.UpdatedAt.Equal(d.UpdatedAt) {
		t.Fatalf("reloaded draft = %+v %v", got, ok)
	}
	if _, ok := again.KitTree(dt.Hash()); !ok {
		t.Fatal("the draft tree was not loaded")
	}
	// The rows go too, not just the cache: removing kit app cascades to its
	// draft, and discarding web's draft deletes its row.
	if _, err := again.PushKitVersion("web", tr.Hash(), jam.KitObjects{}, jam.KitVersionMeta{PushedAt: time.Unix(10, 0).UTC()}, nil); err != nil {
		t.Fatal(err)
	}
	web := d
	web.Kit = "web"
	if err := again.PutKitDraft(web, jam.KitObjects{}); err != nil {
		t.Fatal(err)
	}
	if err := again.RemoveKit("app"); err != nil {
		t.Fatal(err)
	}
	if err := again.RemoveKitDraft("web"); err != nil {
		t.Fatal(err)
	}
	third, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(third.Close)
	for _, kit := range []string{"app", "web"} {
		if _, ok := third.GetKitDraft(kit); ok {
			t.Fatalf("kit %s: the removed draft reloaded", kit)
		}
	}
}

// TestPostgresRailOrdersReload proves a saved rail order survives a reload,
// and that saving again replaces it.
func TestPostgresRailOrdersReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser(jam.User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutRailOrder(u.ID, jam.RailMe, []string{"chn_b", "chn_a"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRailOrder(u.ID, jam.RailAgents, []string{"ses_a"}); err != nil {
		t.Fatal(err)
	}
	again := open()
	if got := again.RailOrder(u.ID, jam.RailMe); !reflect.DeepEqual(got, []string{"chn_b", "chn_a"}) {
		t.Fatalf("reload: me order = %q", got)
	}
	if got := again.RailOrder(u.ID, jam.RailAgents); !reflect.DeepEqual(got, []string{"ses_a"}) {
		t.Fatalf("reload: agents order = %q", got)
	}
	if err := again.PutRailOrder(u.ID, jam.RailMe, []string{"chn_c"}); err != nil {
		t.Fatal(err)
	}
	if got := open().RailOrder(u.ID, jam.RailMe); !reflect.DeepEqual(got, []string{"chn_c"}) {
		t.Fatalf("reload after replace: me order = %q", got)
	}
}

// TestPostgresUserPrefsReload proves a saved user pref survives a reload,
// and that saving again replaces it.
func TestPostgresUserPrefsReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser(jam.User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutUserPref(u.ID, jam.PrefWorkTree, json.RawMessage(`{"group":"project","sort":"key"}`)); err != nil {
		t.Fatal(err)
	}
	got, ok := open().UserPref(u.ID, jam.PrefWorkTree)
	var v map[string]string
	if !ok || json.Unmarshal(got, &v) != nil || v["group"] != "project" || v["sort"] != "key" {
		t.Fatalf("reload: work-tree pref = %s, %v", got, ok)
	}
	if err := s.PutUserPref(u.ID, jam.PrefWorkTree, json.RawMessage(`{"group":"none","sort":"changed"}`)); err != nil {
		t.Fatal(err)
	}
	got, _ = open().UserPref(u.ID, jam.PrefWorkTree)
	if json.Unmarshal(got, &v) != nil || v["group"] != "none" || v["sort"] != "changed" {
		t.Fatalf("reload after replace: work-tree pref = %s", got)
	}
	if _, ok := s.UserPref(u.ID, "other"); ok {
		t.Error("a pref never saved reads back as saved")
	}
}

// TestPostgresAppScopesReload proves a saved app scope survives a reload
// with its projects by id, so a rename made before the reload still shows.
func TestPostgresAppScopesReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"acme", "beta"} {
		if err := s.CreateProject(n); err != nil {
			t.Fatal(err)
		}
	}
	u, err := s.CreateUser(jam.User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutAppScope(u.ID, jam.AppScope{Common: false, Hidden: []string{"beta", "acme"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameProject("acme", "apex"); err != nil {
		t.Fatal(err)
	}
	want := jam.AppScope{Common: false, Hidden: []string{"beta", "apex"}}
	if got := open().AppScope(u.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("reload: scope = %+v, want %+v", got, want)
	}
}

// TestPostgresSessionRecordReload proves a kept session record survives a
// reload, and that its removal does too.
func TestPostgresSessionRecordReload(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	rec := jam.SessionRecord{
		CommitSeq: 42, CommitCursor: "m42", Focus: "fixing tests", EscalationCategory: "infra",
		Report: &jam.TicketReport{State: jam.ReportInReview, PR: "https://x/pr/1"},
		Alarms: []jam.Alarm{{Name: "check", Schedule: "*/5 * * * *", NextAt: time.Unix(2000, 0).UTC()}},
	}
	if err := s.PutSessionRecord("ses_x", rec); err != nil {
		t.Fatal(err)
	}
	again := open()
	if got, ok := again.SessionRecord("ses_x"); !ok || !reflect.DeepEqual(got, rec) {
		t.Fatalf("reload: record = %+v, %v; want %+v", got, ok, rec)
	}
	if err := again.RemoveSessionRecord("ses_x"); err != nil {
		t.Fatal(err)
	}
	if _, ok := open().SessionRecord("ses_x"); ok {
		t.Fatal("reload after remove: record still kept")
	}
}

// TestPostgresAcceptSessionsFromMigration: accept-sessions-from entries an
// older Jam stored by name load as project ids (migration 0033); a name no
// live project holds, the project itself and a repeat are dropped.
func TestPostgresAcceptSessionsFromMigration(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	open := func() *jam.PostgresStore {
		t.Helper()
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"acme", "executive", "ops", "legacy"} {
		if err := s.CreateProject(n); err != nil {
			t.Fatal(err)
		}
	}
	exec, _ := s.GetProject("executive")
	ops, _ := s.GetProject("ops")
	if err := s.RemoveProject("legacy"); err != nil {
		t.Fatal(err)
	}
	// Put the database back the way an older Jam left it.
	for _, stmt := range []string{
		`UPDATE projects SET doc = jsonb_set(doc, '{accept_sessions_from}', '["executive", "legacy", "*", "` + string(exec.ID) + `", "acme", "ghost"]') WHERE name = 'acme'`,
		`UPDATE projects SET doc = jsonb_set(doc, '{accept_sessions_from}', '["` + string(ops.ID) + `"]') WHERE name = 'executive'`,
		`UPDATE projects SET doc = jsonb_set(doc, '{accept_sessions_from}', '["ops"]') WHERE name = 'ops'`,
		`DELETE FROM schema_migrations WHERE version = 33`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	m := open()
	for name, want := range map[string][]string{
		"acme":      {string(exec.ID), "*"},
		"executive": {string(ops.ID)},
		"ops":       nil,
	} {
		if p, _ := m.GetProject(name); !reflect.DeepEqual(p.AcceptSessionsFrom, want) {
			t.Errorf("%s accept-sessions-from = %q, want %q", name, p.AcceptSessionsFrom, want)
		}
	}
}

// TestPostgresPluginRevsPersist: each plugin's latest resolution survives a
// reopen (plugin-releases.md).
func TestPostgresPluginRevsPersist(t *testing.T) {
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: strings.Repeat("a", 40), ResolvedAt: at}); err != nil {
		t.Fatal(err)
	}
	// A sub-microsecond time: the cache holds what a reopen loads.
	if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: strings.Repeat("b", 40), ResolvedAt: at.Add(time.Minute + 1500*time.Nanosecond)}); err != nil {
		t.Fatal(err)
	}
	want := []jam.PluginRev{{Plugin: "protophor@aethons-tools", Commit: strings.Repeat("b", 40), ResolvedAt: at.Add(time.Minute + time.Microsecond)}}
	if got := s.PluginRevs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("before reopen: %+v; want %+v", got, want)
	}
	r, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.PluginRevs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after reopen: %+v; want %+v", got, want)
	}
}
