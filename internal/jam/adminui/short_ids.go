package adminui

import (
	"context"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// shortIDOf is id's short id, such as "ses_aa1032", for the console to show
// beside a name (ids.md#names-on-screen); "" when it has none, such as an
// enrolled agent's id or a grandfathered session's.
func shortIDOf(store jam.ShortIDStore, id string) string {
	s, err := store.ShortID(context.Background(), ident.ID(id))
	if err != nil {
		return ""
	}
	return s
}
