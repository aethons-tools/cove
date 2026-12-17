package jam_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// TestResolveIDAsksTheStoreThatOwnsTheKind: jam.ResolveID and jam.ShortID
// take a short id of any kind, asking the intercom's store for blobs and
// boards and Jam's store for the rest.
func TestResolveIDAsksTheStoreThatOwnsTheKind(t *testing.T) {
	ctx := context.Background()
	s, lg := jam.NewMemStore(), intercom.NewMemLog(nil)
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	ch, err := s.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	board := intercom.Board{ID: ident.New(ident.Board), Channel: ch.ID, Title: "arch", Created: time.Unix(1_000, 0)}
	if err := lg.CreateBoard(board); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]ident.ID{
		"chn_aa0001":     ch.ID,
		"BRD_AA0001":     board.ID,
		string(ch.ID):    ch.ID,
		string(board.ID): board.ID,
	} {
		if got, err := jam.ResolveID(ctx, s, lg, in); err != nil || got != want {
			t.Errorf("ResolveID(%q) = %q, %v; want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"brd_aa0002", "blb_aa0001", "chn_aa0002", "eng"} {
		if got, err := jam.ResolveID(ctx, s, lg, in); !errors.Is(err, jam.ErrNotFound) {
			t.Errorf("ResolveID(%q) = %q, %v; want ErrNotFound", in, got, err)
		}
	}
	for id, want := range map[ident.ID]string{ch.ID: "chn_aa0001", board.ID: "brd_aa0001"} {
		if got, err := jam.ShortID(ctx, s, lg, id); err != nil || got != want {
			t.Errorf("ShortID(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
	if got, err := jam.ShortID(ctx, s, lg, ident.New(ident.Blob)); !errors.Is(err, jam.ErrNotFound) {
		t.Errorf("ShortID(unknown blob) = %q, %v; want ErrNotFound", got, err)
	}
	// ShortIDs asks each store for its kinds, and leaves out an id with none.
	got, err := jam.ShortIDs(ctx, s, lg, []ident.ID{ch.ID, board.ID, ident.New(ident.Blob), ident.New(ident.User)})
	if err != nil || len(got) != 2 || got[ch.ID] != "chn_aa0001" || got[board.ID] != "brd_aa0001" {
		t.Errorf("ShortIDs = %v, %v; want %s chn_aa0001, %s brd_aa0001", got, err, ch.ID, board.ID)
	}
}

// failingShortIDs is an intercom store whose lookups fail.
type failingShortIDs struct{ err error }

func (f failingShortIDs) ResolveID(context.Context, string) (ident.ID, error) { return "", f.err }
func (f failingShortIDs) ShortID(context.Context, ident.ID) (string, error)   { return "", f.err }
func (f failingShortIDs) ShortIDs(context.Context, []ident.ID) (map[ident.ID]string, error) {
	return nil, f.err
}

// TestResolveIDKeepsTheIntercomsFailure: a failed lookup in the intercom's
// store is that failure, not ErrNotFound.
func TestResolveIDKeepsTheIntercomsFailure(t *testing.T) {
	ctx := context.Background()
	down := errors.New("database down")
	lg := failingShortIDs{down}
	if _, err := jam.ResolveID(ctx, jam.NewMemStore(), lg, "brd_aa0001"); !errors.Is(err, down) || errors.Is(err, jam.ErrNotFound) {
		t.Errorf("ResolveID = %v; want the intercom's failure", err)
	}
	if _, err := jam.ShortID(ctx, jam.NewMemStore(), lg, ident.New(ident.Blob)); !errors.Is(err, down) || errors.Is(err, jam.ErrNotFound) {
		t.Errorf("ShortID = %v; want the intercom's failure", err)
	}
	if _, err := jam.ShortIDs(ctx, jam.NewMemStore(), lg, []ident.ID{ident.New(ident.Blob)}); !errors.Is(err, down) {
		t.Errorf("ShortIDs = %v; want the intercom's failure", err)
	}
}
