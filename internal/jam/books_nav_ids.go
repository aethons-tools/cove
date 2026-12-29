package jam

import (
	"context"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// giveNavIDs gives each entry with no id, in each of project's book navs, a
// fresh one from the project's counter, and answers how many books it
// changed. It runs once for each project, when Jam starts and when a
// project switches to the block model (books.md, "Pages without paths");
// a book whose entries all have ids is left alone. The caller holds the
// project's books lock.
func giveNavIDs(ctx context.Context, trees books.TreeStore, project string) (int, error) {
	bs, err := trees.TreeBooks(ctx, project)
	if err != nil {
		return 0, err
	}
	ids := newTreeIDs(ctx, trees, project)
	n := 0
	for _, b := range bs {
		if !tree.NavMissingIDs(b.Nav) {
			continue
		}
		nav, ok := tree.WithNavIDs(b.Nav, ids)
		if !ok {
			return n, ids.Err()
		}
		b.Nav = nav
		if err := trees.PutBook(ctx, project, b); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// navIDs gives project's nav entries their ids, and turns its map's globs
// into ids (mapGlobsToIDs), under its books lock, at start. It logs no
// failure that ctx's end caused.
func (s *BooksSwitch) navIDs(ctx context.Context, name, project string) {
	unlock, err := s.Locks.Lock(ctx, project)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.log().Error("books nav ids at start: taking the books lock failed", "project", name, "error", err.Error())
		return
	}
	defer unlock()
	n, err := giveNavIDs(ctx, s.Trees, project)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.log().Error("books nav ids at start failed", "project", name, "error", err.Error())
		return
	}
	if n > 0 {
		s.log().Info("books nav entries given ids", "project", name, "books", n)
	}
	switch changed, err := mapGlobsToIDs(ctx, s.Trees, s.Books, project); {
	case err != nil && ctx.Err() != nil:
		// Stopped: SwitchRemaining returns ctx's error.
	case err != nil:
		s.log().Error("books map globs to ids at start failed", "project", name, "error", err.Error())
	case changed:
		s.log().Info("books map districts now name pages by id", "project", name)
	}
}
