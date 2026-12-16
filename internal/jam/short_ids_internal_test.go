package jam

import (
	"context"
	"errors"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// TestMemStoreWithoutShortIDs: a MemStore over a memState that numbers
// nothing (as PlanConfig's is) finds no short ids, and does not panic.
func TestMemStoreWithoutShortIDs(t *testing.T) {
	ctx := context.Background()
	fs := &MemStore{memState: newMemState()}
	if _, err := fs.ResolveID(ctx, "chn_aa0001"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ResolveID = %v; want ErrNotFound", err)
	}
	if _, err := fs.ResolveID(ctx, "legacy-session"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ResolveID(legacy) = %v; want ErrNotFound", err)
	}
	if _, err := fs.ShortID(ctx, ident.New(ident.Channel)); !errors.Is(err, ErrNotFound) {
		t.Errorf("ShortID = %v; want ErrNotFound", err)
	}
}
