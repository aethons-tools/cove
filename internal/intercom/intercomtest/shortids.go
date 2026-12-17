package intercomtest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// RunShortIDConformance exercises the short ids of blobs and boards
// (intercom.ShortIDs): each is numbered in its kind as it is created, and a
// number is never reused.
func RunShortIDConformance(t *testing.T, newLog func(t *testing.T, legacy int) Fixture) {
	ctx := context.Background()
	at := time.Unix(1_000, 0).UTC()
	blob := func(t *testing.T, s intercom.Store) ident.ID {
		t.Helper()
		b := intercom.Blob{ID: ident.New(ident.Blob), Uploader: alice, Size: 3, Type: "image/png", Name: "shot.png", SHA256: "abc", Created: at}
		if err := s.CreateBlob(b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	board := func(t *testing.T, s intercom.Store) ident.ID {
		t.Helper()
		b := intercom.Board{ID: ident.New(ident.Board), Channel: chA, CreatedBy: alice, Title: "arch", Created: at}
		if err := s.CreateBoard(b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	want := func(t *testing.T, s intercom.Store, id ident.ID, short string) {
		t.Helper()
		if got, err := s.ShortID(ctx, id); err != nil || got != short {
			t.Fatalf("ShortID(%s) = %q, %v; want %q", id, got, err, short)
		}
		if got, err := s.ResolveID(ctx, short); err != nil || got != id {
			t.Fatalf("ResolveID(%q) = %q, %v; want %s", short, got, err, id)
		}
	}
	none := func(t *testing.T, s intercom.Store, in string) {
		t.Helper()
		if got, err := s.ResolveID(ctx, in); !errors.Is(err, intercom.ErrNoShortID) {
			t.Fatalf("ResolveID(%q) = %q, %v; want ErrNoShortID", in, got, err)
		}
	}

	t.Run("short_ids_looks_up_many_at_once", func(t *testing.T) {
		s := newLog(t, 0).Store
		b1, d1 := blob(t, s), board(t, s)
		got, err := s.ShortIDs(ctx, []ident.ID{b1, d1, b1, ident.New(ident.Blob), chA, ""})
		if err != nil {
			t.Fatalf("ShortIDs: %v", err)
		}
		if len(got) != 2 || got[b1] != "blb_aa0001" || got[d1] != "brd_aa0001" {
			t.Fatalf("ShortIDs = %v; want %s blb_aa0001, %s brd_aa0001", got, b1, d1)
		}
		if got, err := s.ShortIDs(ctx, nil); err != nil || len(got) != 0 {
			t.Fatalf("ShortIDs(nil) = %v, %v; want none", got, err)
		}
	})

	t.Run("blobs_and_boards_are_numbered_in_their_kinds", func(t *testing.T) {
		s := newLog(t, 0).Store
		b1, d1, b2 := blob(t, s), board(t, s), blob(t, s)
		want(t, s, b1, "blb_aa0001")
		want(t, s, b2, "blb_aa0002")
		want(t, s, d1, "brd_aa0001")
		if got, err := s.ResolveID(ctx, "BLB_AAOOO2"); err != nil || got != b2 {
			t.Fatalf("ResolveID(BLB_AAOOO2) = %q, %v", got, err)
		}
		for _, in := range []string{"blb_aa0003", "brd_aa0002", "chn_aa0001", string(b1), "shot.png"} {
			none(t, s, in)
		}
		for _, id := range []ident.ID{ident.New(ident.Blob), chA} {
			if got, err := s.ShortID(ctx, id); !errors.Is(err, intercom.ErrNoShortID) {
				t.Fatalf("ShortID(%s) = %q, %v; want ErrNoShortID", id, got, err)
			}
		}
	})

	t.Run("a_deleted_blobs_short_id_is_never_reused", func(t *testing.T) {
		s := newLog(t, 0).Store
		blob(t, s)
		gone := blob(t, s)
		if err := s.DeleteBlob(gone); err != nil {
			t.Fatal(err)
		}
		none(t, s, "blb_aa0002")
		want(t, s, blob(t, s), "blb_aa0003")
	})

	t.Run("concurrent_creates_get_distinct_short_ids", func(t *testing.T) {
		s := newLog(t, 0).Store
		const count = 20
		ids := make([]ident.ID, count)
		var wg sync.WaitGroup
		for i := range count {
			wg.Go(func() {
				b := intercom.Board{ID: ident.New(ident.Board), Channel: chA, CreatedBy: alice, Title: "arch", Created: at}
				if err := s.CreateBoard(b); err != nil {
					t.Errorf("CreateBoard: %v", err)
				}
				ids[i] = b.ID
			})
		}
		wg.Wait()
		seen := map[string]bool{}
		for _, id := range ids {
			short, err := s.ShortID(ctx, id)
			if err != nil || seen[short] {
				t.Fatalf("ShortID(%s) = %q, %v (seen %v)", id, short, err, seen)
			}
			seen[short] = true
		}
		for n := uint64(1); n <= count; n++ {
			if !seen[ident.FormatShort(ident.Board, n)] {
				t.Fatalf("short ids = %v, want brd_aa0001 to brd_aa%04d", seen, count)
			}
		}
	})
}
