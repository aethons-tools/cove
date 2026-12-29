package jam

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aethons-tools/cove/internal/ident"
)

// PrefWorkTree is the Work tab's saved grouping and sorting
// (the architecture book's member tabs page, The work tree).
const PrefWorkTree = "work-tree"

// UserPrefStore is the Store's user_prefs table: each person's saved
// preferences, one JSON value per name, shared by every client they use.
// Kept when the person is removed, like their rail order.
type UserPrefStore interface {
	// UserPref is user's saved value of pref name (ok=false: none saved).
	UserPref(user ident.ID, name string) (json.RawMessage, bool)
	// PutUserPref replaces user's value of name; an error for an empty name
	// or a value that isn't JSON.
	PutUserPref(user ident.ID, name string, value json.RawMessage) error
}

func checkUserPref(name string, value json.RawMessage) error {
	if name == "" {
		return fmt.Errorf("user pref: no name")
	}
	if !json.Valid(value) {
		return fmt.Errorf("user pref %q: value isn't JSON", name)
	}
	return nil
}

func (m *memState) UserPref(user ident.ID, name string) (json.RawMessage, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.userPrefs[user][name]
	return slices.Clone(v), ok
}

// putUserPrefLocked is PutUserPref's state change; the caller holds mu.
func (m *memState) putUserPrefLocked(user ident.ID, name string, value json.RawMessage) {
	if m.userPrefs[user] == nil {
		m.userPrefs[user] = map[string]json.RawMessage{}
	}
	m.userPrefs[user][name] = slices.Clone(value)
}

func (fs *MemStore) PutUserPref(user ident.ID, name string, value json.RawMessage) error {
	if err := checkUserPref(name, value); err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.putUserPrefLocked(user, name, value)
	return nil
}
