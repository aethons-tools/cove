package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// runShortIDConformance exercises the ShortIDStore contract
// (metafore/books/architecture/usage/jam/ids.md#short-ids): each channel,
// session, account and app token gets its kind's next short id as it is
// inserted, and ResolveID and ShortID map between them and full ids.
func runShortIDConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	ctx := context.Background()
	setup := func(t *testing.T) (jam.Store, jam.Project, jam.Connection, jam.User) {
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
		u, err := s.CreateUser(jam.User{Name: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		return s, p, c, u
	}
	room := func(t *testing.T, s jam.Store, p jam.Project, key string) jam.Channel {
		t.Helper()
		ch, err := s.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: key, Label: key})
		if err != nil {
			t.Fatalf("CreateChannel %s: %v", key, err)
		}
		return ch
	}
	n := 0
	token := func(t *testing.T, s jam.Store, u ident.ID) jam.AppToken {
		t.Helper()
		n++
		at := time.Unix(1_000_000, 0).UTC()
		tok := jam.AppToken{ID: ident.New(ident.AppToken), UserID: u, Hash: fmt.Sprintf("short-hash-%d", n), Label: "VS Code",
			CreatedAt: at, LastUsedAt: at, ExpiresAt: at.Add(time.Hour)}
		if _, err := s.PutAppToken(tok); err != nil {
			t.Fatalf("PutAppToken: %v", err)
		}
		return tok
	}
	wantShort := func(t *testing.T, s jam.Store, id ident.ID, want string) {
		t.Helper()
		got, err := s.ShortID(ctx, id)
		if err != nil || got != want {
			t.Fatalf("ShortID(%s) = %q, %v; want %q", id, got, err, want)
		}
		back, err := s.ResolveID(ctx, want)
		if err != nil || back != id {
			t.Fatalf("ResolveID(%q) = %q, %v; want %s", want, back, err, id)
		}
	}
	wantNotFound := func(t *testing.T, s jam.Store, in string) {
		t.Helper()
		if got, err := s.ResolveID(ctx, in); !errors.Is(err, jam.ErrNotFound) {
			t.Fatalf("ResolveID(%q) = %q, %v; want ErrNotFound", in, got, err)
		}
	}

	t.Run("short_ids_number_each_kind_in_insert_order", func(t *testing.T) {
		s, p, c, u := setup(t)
		eng, ops := room(t, s, p, "eng"), room(t, s, p, "ops")
		wantShort(t, s, eng.ID, "chn_aa0001")
		wantShort(t, s, ops.ID, "chn_aa0002")

		a1, err := s.UpsertAccount(jam.Account{ConnectionID: c.ID, ServiceUID: "1"})
		if err != nil {
			t.Fatal(err)
		}
		a2, err := s.UpsertAccount(jam.Account{ConnectionID: c.ID, ServiceUID: "2"})
		if err != nil {
			t.Fatal(err)
		}
		// An update is not an insert: it keeps the account's short id.
		if _, err := s.UpsertAccount(jam.Account{ConnectionID: c.ID, ServiceUID: "1", Handle: "a1"}); err != nil {
			t.Fatal(err)
		}
		wantShort(t, s, a1.ID, "acc_aa0001")
		wantShort(t, s, a2.ID, "acc_aa0002")

		s1, s2 := ident.New(ident.Session), ident.New(ident.Session)
		for _, id := range []ident.ID{s1, s2, s1} {
			if err := s.PutInstance(jam.Instance{ActorID: string(id), Phase: jam.PhaseLive}); err != nil {
				t.Fatal(err)
			}
		}
		wantShort(t, s, s1, "ses_aa0001")
		wantShort(t, s, s2, "ses_aa0002")
		// A session that joins a channel before it has an instance is
		// numbered then, and keeps its number when its instance comes.
		s3 := ident.New(ident.Session)
		if err := s.JoinChannel(eng.ID, s3, 1); err != nil {
			t.Fatal(err)
		}
		s4 := ident.New(ident.Session)
		for _, id := range []ident.ID{s4, s3} {
			if err := s.PutInstance(jam.Instance{ActorID: string(id), Phase: jam.PhaseLive}); err != nil {
				t.Fatal(err)
			}
		}
		wantShort(t, s, s3, "ses_aa0003")
		wantShort(t, s, s4, "ses_aa0004")
		// An ended session keeps it.
		if err := s.EndInstance(string(s1)); err != nil {
			t.Fatal(err)
		}
		wantShort(t, s, s1, "ses_aa0001")

		t1, t2 := token(t, s, u.ID), token(t, s, u.ID)
		wantShort(t, s, t1.ID, "apt_aa0001")
		wantShort(t, s, t2.ID, "apt_aa0002")

		// A user has a name, not a short id, even as a channel member.
		if err := s.JoinChannel(eng.ID, u.ID, 2); err != nil {
			t.Fatal(err)
		}
		for _, id := range []ident.ID{u.ID, p.ID, c.ID, ident.New(ident.Channel), ident.New(ident.Blob)} {
			if got, err := s.ShortID(ctx, id); !errors.Is(err, jam.ErrNotFound) {
				t.Fatalf("ShortID(%s) = %q, %v; want ErrNotFound", id, got, err)
			}
		}
	})

	t.Run("short_ids_resolve_in_any_case_and_with_lookalike_digits", func(t *testing.T) {
		s, p, _, _ := setup(t)
		var ch jam.Channel
		for i := range 10 {
			ch = room(t, s, p, fmt.Sprintf("r%d", i))
		}
		wantShort(t, s, ch.ID, "chn_aa0010")
		for _, in := range []string{"CHN_AA0010", "chn_aaOOlO", "Chn_Aa0o1o", "chn_aa0oIo"} {
			if got, err := s.ResolveID(ctx, in); err != nil || got != ch.ID {
				t.Fatalf("ResolveID(%q) = %q, %v; want %s", in, got, err, ch.ID)
			}
		}
	})

	t.Run("resolve_id_passes_full_ids_and_refuses_unknown_short_ids", func(t *testing.T) {
		s, p, _, _ := setup(t)
		room(t, s, p, "eng")
		// A full id is returned as it is: the caller looks the thing up.
		for _, id := range []ident.ID{ident.New(ident.User), ident.New(ident.Channel), ident.New(ident.Blob)} {
			if got, err := s.ResolveID(ctx, string(id)); err != nil || got != id {
				t.Fatalf("ResolveID(%s) = %q, %v", id, got, err)
			}
		}
		for _, in := range []string{
			"chn_aa0002", // not made yet
			"ses_aa0001", // no session yet
			"blb_aa0001", // the intercom's kind
			"brd_aa0001",
			"usr_aa0001", // a kind without short ids
			"",
			"eng",
			"chn_aa0000",
		} {
			wantNotFound(t, s, in)
		}
	})

	t.Run("resolve_id_takes_a_grandfathered_session_id", func(t *testing.T) {
		s, _, _, _ := setup(t)
		if err := s.PutInstance(jam.Instance{ActorID: "legacy-session-1", Phase: jam.PhaseLive}); err != nil {
			t.Fatal(err)
		}
		wantShort(t, s, "legacy-session-1", "ses_aa0001")
		if got, err := s.ResolveID(ctx, "legacy-session-1"); err != nil || got != "legacy-session-1" {
			t.Fatalf("ResolveID(legacy) = %q, %v", got, err)
		}
		wantNotFound(t, s, "legacy-session-2")
	})

	t.Run("short_id_of_a_deleted_thing_is_never_reused", func(t *testing.T) {
		s, _, _, u := setup(t)
		token(t, s, u.ID)
		t2 := token(t, s, u.ID)
		if ok, err := s.DeleteUserAppToken(u.ID, t2.ID); err != nil || !ok {
			t.Fatalf("DeleteUserAppToken = %v, %v", ok, err)
		}
		wantNotFound(t, s, "apt_aa0002")
		t3 := token(t, s, u.ID)
		wantShort(t, s, t3.ID, "apt_aa0003")
	})

	t.Run("short_ids_looks_up_many_at_once", func(t *testing.T) {
		s, p, c, u := setup(t)
		eng := room(t, s, p, "eng")
		ses := ident.New(ident.Session)
		if err := s.PutInstance(jam.Instance{ActorID: string(ses), Phase: jam.PhaseLive}); err != nil {
			t.Fatal(err)
		}
		acc, err := s.UpsertAccount(jam.Account{ConnectionID: c.ID, ServiceUID: "1"})
		if err != nil {
			t.Fatal(err)
		}
		tok := token(t, s, u.ID)
		gone := token(t, s, u.ID)
		if ok, err := s.DeleteUserAppToken(u.ID, gone.ID); err != nil || !ok {
			t.Fatalf("DeleteUserAppToken = %v, %v", ok, err)
		}
		// Each id that has a short id maps to it; the others are left out:
		// a user, a thing never made, the intercom's kinds, a deleted token.
		got, err := s.ShortIDs(ctx, []ident.ID{eng.ID, ses, acc.ID, tok.ID, eng.ID,
			u.ID, p.ID, ident.New(ident.Channel), ident.New(ident.Blob), gone.ID, ""})
		if err != nil {
			t.Fatalf("ShortIDs: %v", err)
		}
		want := map[ident.ID]string{eng.ID: "chn_aa0001", ses: "ses_aa0001", acc.ID: "acc_aa0001", tok.ID: "apt_aa0001"}
		if len(got) != len(want) {
			t.Fatalf("ShortIDs = %v; want %v", got, want)
		}
		for id, short := range want {
			if got[id] != short {
				t.Fatalf("ShortIDs = %v; want %v", got, want)
			}
		}
		if got, err := s.ShortIDs(ctx, nil); err != nil || len(got) != 0 {
			t.Fatalf("ShortIDs(nil) = %v, %v; want none", got, err)
		}
	})

	t.Run("concurrent_inserts_get_distinct_short_ids", func(t *testing.T) {
		s, p, _, _ := setup(t)
		const count = 20
		chans := make([]jam.Channel, count)
		var wg sync.WaitGroup
		for i := range count {
			wg.Go(func() {
				ch, err := s.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: fmt.Sprintf("c%d", i), Label: "c"})
				if err != nil {
					t.Errorf("CreateChannel: %v", err)
				}
				chans[i] = ch
			})
		}
		wg.Wait()
		seen := map[string]bool{}
		for _, ch := range chans {
			short, err := s.ShortID(ctx, ch.ID)
			if err != nil || !strings.HasPrefix(short, "chn_aa00") || seen[short] {
				t.Fatalf("ShortID(%s) = %q, %v (seen %v)", ch.ID, short, err, seen)
			}
			seen[short] = true
		}
		if !seen[ident.FormatShort(ident.Channel, 1)] || !seen[ident.FormatShort(ident.Channel, count)] {
			t.Fatalf("short ids = %v, want chn_aa0001 to chn_aa%04d", seen, count)
		}
	})
}
