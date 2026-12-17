package jam

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// Short ids (metafore/books/architecture/usage/jam/ids.md#short-ids): the
// store numbers each channel, session, account and app token of a kind as it
// inserts it, in the same transaction, and never reuses a number. The
// intercom's store does the same for attachments and whiteboards
// (intercom.ShortIDs). ResolveID and ShortID below go to whichever owns a kind.

// ShortIDStore reads the short ids of the kinds the store holds: channels,
// sessions, accounts and app tokens.
type ShortIDStore interface {
	// ResolveID takes a full id, of any kind, or a short id of a kind the
	// store holds, and returns the full id. A full id is returned as it is,
	// without a lookup: the caller looks the thing up by it. A short id, or a
	// grandfathered session id, no thing has is ErrNotFound.
	ResolveID(ctx context.Context, s string) (ident.ID, error)
	// ShortID is id's short id, such as "chn_aa0042"; ErrNotFound when the
	// store holds no thing with id that has one.
	ShortID(ctx context.Context, id ident.ID) (string, error)
	// ShortIDs is ShortID of many ids at once: each id the store holds a
	// short id for maps to it, and the others are left out.
	ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error)
}

// ResolveID takes a full id or a short id of any kind and returns the full id
// (ShortIDStore.ResolveID), asking lg for attachments and whiteboards.
func ResolveID(ctx context.Context, store ShortIDStore, lg intercom.ShortIDs, s string) (ident.ID, error) {
	if k, _, err := ident.ParseShort(s); err == nil && intercomShortKind(k) {
		id, err := lg.ResolveID(ctx, s)
		return id, intercomShortErr(err)
	}
	return store.ResolveID(ctx, s)
}

// ShortID is id's short id, of any kind (ShortIDStore.ShortID), asking lg for
// attachments and whiteboards.
func ShortID(ctx context.Context, store ShortIDStore, lg intercom.ShortIDs, id ident.ID) (string, error) {
	if intercomShortKind(id.Kind()) {
		s, err := lg.ShortID(ctx, id)
		return s, intercomShortErr(err)
	}
	return store.ShortID(ctx, id)
}

// ShortIDs is ShortID of many ids, of any kind, at once
// (ShortIDStore.ShortIDs): one lookup in the store, and one in lg for
// attachments and whiteboards. An id with no short id is left out; lg may be
// nil when there are no attachments or whiteboards to name.
func ShortIDs(ctx context.Context, store ShortIDStore, lg intercom.ShortIDs, ids []ident.ID) (map[ident.ID]string, error) {
	var mine, its []ident.ID
	for _, id := range ids {
		switch _, err := ident.Parse(string(id)); {
		case intercomShortKind(id.Kind()):
			its = append(its, id)
		case err != nil || ident.HasShort(id.Kind()): // a grandfathered session id, or a numbered kind
			mine = append(mine, id)
		}
	}
	out := map[ident.ID]string{}
	if len(mine) > 0 {
		got, err := store.ShortIDs(ctx, mine)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	if len(its) > 0 && lg != nil {
		got, err := lg.ShortIDs(ctx, its)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

// intercomShortErr is err from the intercom's store, ErrNotFound as well when
// it found nothing: a failed lookup stays an error of its own.
func intercomShortErr(err error) error {
	if errors.Is(err, intercom.ErrNoShortID) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// intercomShortKind reports whether the intercom's store numbers kind k.
func intercomShortKind(k ident.Kind) bool { return k == ident.Blob || k == ident.Board }

// storeShortKind reports whether this store numbers kind k: the kinds with
// short ids, but for the intercom's.
func storeShortKind(k ident.Kind) bool { return ident.HasShort(k) && !intercomShortKind(k) }

// resolveID is ResolveID over a store's lookups: byShort finds the thing with
// a kind's number, and known reports whether a grandfathered session id is
// stored.
func resolveID(s string, byShort func(ident.Kind, uint64) (ident.ID, bool, error), known func(ident.ID) (bool, error)) (ident.ID, error) {
	notFound := fmt.Errorf("%w: no thing with id %q", ErrNotFound, s)
	if k, n, err := ident.ParseShort(s); err == nil {
		if !storeShortKind(k) {
			return "", notFound
		}
		id, ok, err := byShort(k, n)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", notFound
		}
		return id, nil
	}
	if id, err := ident.Parse(s); err == nil {
		return id, nil
	}
	if s == "" {
		return "", notFound
	}
	ok, err := known(ident.ID(s))
	if err != nil {
		return "", err
	}
	if !ok {
		return "", notFound
	}
	return ident.ID(s), nil
}

// shortIDs is MemStore's numbering (PostgresStore's is in its tables). The
// memState of any other store has none, and its assign is a no-op.
type shortIDs struct {
	last  map[ident.Kind]uint64              // each kind's last number
	byID  map[ident.ID]shortRef              // each numbered thing's kind and number
	byNum map[ident.Kind]map[uint64]ident.ID // each kind's numbers' things
}

// shortRef is a thing's short id: its kind and number.
type shortRef struct {
	kind ident.Kind
	n    uint64
}

func newShortIDs() *shortIDs {
	return &shortIDs{last: map[ident.Kind]uint64{}, byID: map[ident.ID]shortRef{}, byNum: map[ident.Kind]map[uint64]ident.ID{}}
}

// assign numbers id in kind k, when k has short ids here and id has none yet.
func (s *shortIDs) assign(id ident.ID, k ident.Kind) {
	if s == nil || !storeShortKind(k) {
		return
	}
	if _, ok := s.byID[id]; ok {
		return
	}
	s.last[k]++
	n := s.last[k]
	s.byID[id] = shortRef{k, n}
	if s.byNum[k] == nil {
		s.byNum[k] = map[uint64]ident.ID{}
	}
	s.byNum[k][n] = id
}

// thing is the thing with kind k's number n; none on a nil receiver.
func (s *shortIDs) thing(k ident.Kind, n uint64) (ident.ID, bool) {
	if s == nil {
		return "", false
	}
	id, ok := s.byNum[k][n]
	return id, ok
}

// ref is id's kind and number; none on a nil receiver.
func (s *shortIDs) ref(id ident.ID) (shortRef, bool) {
	if s == nil {
		return shortRef{}, false
	}
	r, ok := s.byID[id]
	return r, ok
}

// forget drops a deleted thing's short id; its number stays used. Only an app
// token is deleted with its short id: the others' stay on participants.
func (s *shortIDs) forget(id ident.ID) {
	if s == nil {
		return
	}
	if r, ok := s.byID[id]; ok {
		delete(s.byNum[r.kind], r.n)
		delete(s.byID, id)
	}
}

func (fs *MemStore) ResolveID(_ context.Context, s string) (ident.ID, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	return resolveID(s,
		func(k ident.Kind, n uint64) (ident.ID, bool, error) {
			id, ok := fs.shorts.thing(k, n)
			return id, ok, nil
		},
		func(id ident.ID) (bool, error) {
			r, _ := fs.shorts.ref(id)
			return r.kind == ident.Session, nil
		})
}

func (fs *MemStore) ShortID(_ context.Context, id ident.ID) (string, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	r, ok := fs.shorts.ref(id)
	if !ok {
		return "", fmt.Errorf("%w: no short id for %q", ErrNotFound, id)
	}
	return ident.FormatShort(r.kind, r.n), nil
}

func (fs *MemStore) ShortIDs(_ context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	out := map[ident.ID]string{}
	for _, id := range ids {
		if r, ok := fs.shorts.ref(id); ok {
			out[id] = ident.FormatShort(r.kind, r.n)
		}
	}
	return out, nil
}
