package jam

import (
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// A request's conversation is its parent unit's work log
// (metafore/books/architecture/usage/jam/books-lifecycle.md, "The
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
