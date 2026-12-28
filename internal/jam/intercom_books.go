package jam

import (
	"context"
	"fmt"
	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// A request's conversation is its parent unit's work log
// (the architecture book's books-lifecycle.md, "The
// conversation"): Jam posts each move there, and calls the reviewer in.

// BookTalk is a request's conversation, as BookRequests posts in it:
// *Intercom.
type BookTalk interface {
	// PostToUnit posts m in u's work log, trusted, making the log when u
	// has none yet.
	PostToUnit(u UnitState, m intercom.Squawk) error
	// CallIntoUnit calls session into u's work log, as from: it joins from
	// the log's tail, woken when named, and the log hears the call-in
	// notice. Calling in a member is a no-op.
	CallIntoUnit(u UnitState, from, session ident.ID) error
}

// unitLogFor is u's work log, made when it has none yet.
func (ic *Intercom) unitLogFor(u UnitState) (Channel, error) {
	ch, ok, err := ic.unitTicketChannel(Instance{}, u, true)
	if err != nil {
		return Channel{}, err
	}
	if !ok {
		return Channel{}, fmt.Errorf("unit %s has no work log", u.ID)
	}
	return ch, nil
}

// PostToUnit implements BookTalk.
func (ic *Intercom) PostToUnit(u UnitState, m intercom.Squawk) error {
	ch, err := ic.unitLogFor(u)
	if err != nil {
		return err
	}
	_, err = ic.PostTrusted(ch, m)
	return err
}

// CallIntoUnit implements BookTalk: Jam acting for the project's books
// settings, so no addressing applies.
func (ic *Intercom) CallIntoUnit(u UnitState, from, session ident.ID) error {
	ch, err := ic.unitLogFor(u)
	if err != nil {
		return err
	}
	if ic.isMemberOf(ch, session) {
		return nil
	}
	if err := ic.store.JoinChannel(ch.ID, session, ic.tail()); err != nil {
		return err
	}
	if w, ok := ic.wakeOf(ch.ID, session); ok && w != WakeNamed {
		if err := ic.store.SetChannelWake(ch.ID, session, WakeNamed); err != nil {
			return err
		}
	}
	note := intercom.Squawk{ID: fmt.Sprintf("callin:%s:%s:%d", ch.ID, session, time.Now().UnixNano()), From: from,
		Body: ic.label(from) + " called in " + ic.label(session), ContentType: intercom.ContentPlain}
	_, err = ic.PostTrusted(ch, note)
	return err
}

// SetBooks sets the trees a switched project's page links read: its book
// pages link to the Books view. nil: every project's pages are on the book
// site.
func (ic *Intercom) SetBooks(trees books.TreeReader) { ic.trees = trees }

// bookPageLinks resolves a page path in project's books to its route in the
// Books view: "<folder>/<path>.md", or a path within a book, that names
// exactly one page. nil when the project isn't on the block model. A path
// in two books, or in none, stays plain.
func (ic *Intercom) bookPageLinks(project Project) func(path string) (string, bool) {
	ctx := context.Background()
	id := string(project.ID)
	if model, err := BooksModel(ctx, ic.trees, id); err != nil || model != books.ModelTree {
		return nil
	}
	return func(path string) (string, bool) {
		bs, err := ic.trees.TreeBooks(ctx, id)
		if err != nil {
			return "", false
		}
		var hit tree.Page
		n := 0
		for _, b := range bs {
			pages, err := ic.trees.TreePages(ctx, id, b.Folder)
			if err != nil {
				return "", false
			}
			for _, p := range pages {
				if p.Book+"/"+p.Path == path || p.Path == path {
					hit = p
					n++
				}
			}
		}
		if n != 1 {
			return "", false
		}
		return BookPageRoute(project.Name, hit.Book, hit.ID, hit.Title), true
	}
}
