package jam

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/signal"
)

// BookPut is a book's settings as the admin route (and phase 4's book_put) take them. Every field
// but Folder is optional: a nil field keeps what is stored. A new book needs Name and Title (422).
type BookPut struct {
	Folder        string            `json:"folder"`
	Name          *string           `json:"name,omitempty"`
	Title         *string           `json:"title,omitempty"`
	Label         *string           `json:"label,omitempty"`
	Nav           *[]books.NavEntry `json:"nav,omitempty"`
	InternalAreas *[]string         `json:"internalAreas,omitempty"`
	Public        *bool             `json:"public,omitempty"`
}

// errNotTreeText is the 409 text for a route that needs a project on the block model.
const errNotTreeText = "this project's books aren't on the block model yet"

// BookSettings stores a book's settings on the block model (books.md, "The block model").
type BookSettings struct {
	Trees books.TreeStore
	Locks *BooksLocks
	Bus   signal.Bus
}

// Put stores b for project p under its books lock, creating p's book set (on the block model) when it has none.
// A project on marks is books.ErrModel; a bad setting, or a new book with no name or title, is books.ErrInvalid.
func (s *BookSettings) Put(ctx context.Context, p Project, b BookPut) (books.TreeBook, error) {
	id := string(p.ID)
	unlock, err := s.Locks.Lock(ctx, id)
	if err != nil {
		return books.TreeBook{}, err
	}
	defer unlock()

	// A project with no book set gets one, but only once the put is known
	// good: a refused put changes nothing (CreateBookSet can't be undone).
	var all []books.TreeBook
	_, err = s.Trees.Model(ctx, id)
	fresh := errors.Is(err, books.ErrNotFound)
	if err != nil && !fresh {
		return books.TreeBook{}, err
	}
	if !fresh {
		if all, err = s.Trees.TreeBooks(ctx, id); err != nil {
			return books.TreeBook{}, err
		}
	}
	out := books.TreeBook{Folder: b.Folder}
	found := false
	for _, have := range all {
		if have.Folder == b.Folder {
			out, found = have, true
		}
	}
	if b.Name != nil {
		out.Name = *b.Name
	}
	if b.Title != nil {
		out.Title = *b.Title
	}
	if b.Label != nil {
		out.Label = *b.Label
	}
	if b.Nav != nil {
		// An entry keeps an id the book's nav has, or takes the one its page
		// (or URL and title) had; any other id is refused.
		known := map[string]bool{}
		tree.AddNavIDs(known, out.Nav)
		if err := tree.CheckNavIDsKnown(*b.Nav, known); err != nil {
			return books.TreeBook{}, fmt.Errorf("%w: book %s: %v", books.ErrInvalid, b.Folder, err)
		}
		out.Nav = tree.CarryNavIDs(out.Nav, *b.Nav)
	}
	if b.InternalAreas != nil {
		out.InternalAreas = *b.InternalAreas
	}
	if b.Public != nil {
		out.Public = *b.Public
	}
	if !found && (out.Name == "" || out.Title == "") {
		return books.TreeBook{}, fmt.Errorf("%w: a new book %q needs a name and a title", books.ErrInvalid, b.Folder)
	}
	if fresh {
		if err := books.ValidateTree([]books.TreeBook{out}, nil, nil, nil); err != nil {
			return books.TreeBook{}, err
		}
		if err := s.Trees.CreateBookSet(ctx, id); err != nil && !errors.Is(err, books.ErrExists) {
			return books.TreeBook{}, err
		}
	}
	// An entry with no id gets a fresh one (books.md, "A book's settings").
	if tree.NavMissingIDs(out.Nav) {
		ids := newTreeIDs(ctx, s.Trees, id)
		nav, ok := tree.WithNavIDs(out.Nav, ids)
		if !ok {
			return books.TreeBook{}, ids.Err()
		}
		out.Nav = nav
	}
	if err := s.Trees.PutBook(ctx, id, out); err != nil {
		return books.TreeBook{}, err
	}
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: id}})
	}
	return out, nil
}
