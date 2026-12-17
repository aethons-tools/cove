//go:build integration

package intercompg_test

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/intercom/intercompg"
)

// TestPostgresShortIDMigration: the migration that adds short ids numbers the
// blobs and boards already stored, each kind in id order, and the next
// create carries on after them.
func TestPostgresShortIDMigration(t *testing.T) {
	ctx := context.Background()
	pool := freshPool(t)
	if err := intercompg.MigrateUpTo(ctx, pool, 8); err != nil {
		t.Fatalf("migrate to 8: %v", err)
	}
	const (
		// Inserted out of id order: the migration numbers by id.
		blb1, blb2 = "blb_01j9q3aaaaaaaaaaaaaaaaaaaa", "blb_01j9q3bbbbbbbbbbbbbbbbbbbb"
		brd1       = "brd_01j9q3aaaaaaaaaaaaaaaaaaaa"
	)
	for _, stmt := range []string{
		`INSERT INTO blobs (id, uploader_id, state, size, type, name, sha256, created_at) VALUES
			('` + blb2 + `', 'usr_x', 'pending', 1, 'text/plain', 'b', 'x', now()),
			('` + blb1 + `', 'usr_x', 'pending', 1, 'text/plain', 'a', 'x', now())`,
		`INSERT INTO boards (id, channel_id, title, created_by, created_at) VALUES ('` + brd1 + `', 'chn_x', 'arch', 'usr_x', now())`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	s, err := intercompg.New(ctx, pool, nil)
	if err != nil {
		t.Fatalf("intercompg.New: %v", err)
	}
	board := intercom.Board{ID: ident.New(ident.Board), Channel: "chn_x", CreatedBy: "usr_x", Title: "next", Created: time.Now()}
	if err := s.CreateBoard(board); err != nil {
		t.Fatal(err)
	}
	blob := intercom.Blob{ID: ident.New(ident.Blob), Uploader: "usr_x", Size: 1, Type: "text/plain", Name: "c", SHA256: "x", Created: time.Now()}
	if err := s.CreateBlob(blob); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[ident.ID]string{
		blb1: "blb_aa0001", blb2: "blb_aa0002", blob.ID: "blb_aa0003",
		brd1: "brd_aa0001", board.ID: "brd_aa0002",
	} {
		if got, err := s.ShortID(ctx, id); err != nil || got != want {
			t.Errorf("ShortID(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
}
