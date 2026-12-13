package jam

import (
	"context"
	"strconv"
	"sync"

	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// StoreFailThreshold is how many failed reads in a row of one secret store
// raise secret-store:<store>.
const StoreFailThreshold = 3

// storeConditionKind is the kind of a secret store's condition.
const storeConditionKind = "secret-store"

// StoreHealth turns a secret store's failures into the secret-store:<store>
// warning (metafore/books/architecture/usage/jam/secret-stores.md): raised
// after StoreFailThreshold failed reads in a row, or while its file doesn't
// load; cleared by the next good read or load. Only a store's own failures
// count: a file store's read error is one entry's source failing (the file
// loaded), which cred.unavailable:<name> reports, so WatchStores doesn't
// record a file store's reads. Stores report before the
// conditions tracker exists (serve reads its credentials first), so it holds
// their state until Attach. A read error's text is never copied: it may carry
// a value. A load error is (the file store redacts it).
type StoreHealth struct {
	fix func(store string) string

	mu     sync.Mutex
	t      *condition.Tracker
	stores map[string]*storeState
}

type storeState struct {
	fails   int    // failed reads in a row
	loadErr string // the file's load error; "" when it loads
}

func (s *storeState) failing() bool { return s.fails >= StoreFailThreshold || s.loadErr != "" }

// NewStoreHealth builds a StoreHealth. fix returns the remedy for a store; nil means none.
func NewStoreHealth(fix func(store string) string) *StoreHealth {
	if fix == nil {
		fix = func(string) string { return "" }
	}
	return &StoreHealth{fix: fix, stores: map[string]*storeState{}}
}

// Attach starts raising conditions on t: it raises those already due, and
// clears a secret-store condition reloaded from before a restart whose store
// is not failing now.
func (h *StoreHealth) Attach(t *condition.Tracker) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.t = t
	for _, k := range t.OpenKeys(storeConditionKind) {
		failing := false
		for name, s := range h.stores {
			if condition.Key(storeConditionKind, name) == k && s.failing() {
				failing = true
			}
		}
		if !failing {
			t.Clear(k)
		}
	}
	for name := range h.stores {
		h.updateLocked(name)
	}
}

// Read records one read of store: err nil for a good one (the store had the
// name or didn't), else a failed one.
func (h *StoreHealth) Read(store string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.stateLocked(store)
	if err == nil {
		s.fails = 0
	} else {
		s.fails++
	}
	h.updateLocked(store)
}

// Load records a load of store's file: err nil once it loads. It is the
// stores' secretstore.Deps.Report.
func (h *StoreHealth) Load(store string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.stateLocked(store)
	s.loadErr = ""
	if err != nil {
		s.loadErr = err.Error()
	}
	h.updateLocked(store)
}

func (h *StoreHealth) stateLocked(store string) *storeState {
	s, ok := h.stores[store]
	if !ok {
		s = &storeState{}
		h.stores[store] = s
	}
	return s
}

func (h *StoreHealth) updateLocked(store string) {
	if h.t == nil {
		return
	}
	key := condition.Key(storeConditionKind, store)
	s := h.stores[store]
	if !s.failing() {
		h.t.Clear(key)
		return
	}
	// The threshold, not the count: the summary stays the same while the
	// failures go on, so the condition isn't rewritten at each one.
	summary := "secret store " + store + " failed " + strconv.Itoa(StoreFailThreshold) + " or more reads in a row; credentials it supplies may be unavailable"
	if s.loadErr != "" {
		summary = "secret store " + store + " does not load (Jam keeps its last contents): " + s.loadErr
	}
	h.t.Raise(condition.Condition{Key: key, Severity: condition.Warning, Summary: summary, Fix: h.fix(store)})
}

// WatchStores wraps each store of chain so its reads are recorded in h, a
// file store's excepted (StoreHealth). The returned chain asks the same
// stores in the same order.
func WatchStores(chain secretstore.Chain, h *StoreHealth) secretstore.Chain {
	out := make(secretstore.Chain, len(chain))
	for i, st := range chain {
		out[i] = watchedStore{Store: st, h: h}
	}
	return out
}

// watchedStore records each Lookup of its Store in a StoreHealth.
type watchedStore struct {
	secretstore.Store
	h *StoreHealth
}

func (w watchedStore) Lookup(ctx context.Context, name string) (secretstore.Secret, bool, error) {
	s, ok, err := w.Store.Lookup(ctx, name)
	if w.Kind() != secretstore.KindFile {
		w.h.Read(w.Name(), err)
	}
	return s, ok, err
}

// Unwrap is the store it watches.
func (w watchedStore) Unwrap() secretstore.Store { return w.Store }
