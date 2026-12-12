package secretstore

import (
	"context"
	"fmt"
)

// Chain is the ordered list of stores Jam asks for a credential.
type Chain []Store

// Lookup asks the stores in order. The first store that has name supplies it,
// and from is that store. ok is false, with no error, when no store has name.
// A store's error ends the lookup: Lookup never goes on to a later store, so an
// outage never lets a later store's value stand in for an earlier one's.
func (c Chain) Lookup(ctx context.Context, name string) (s Secret, from Store, ok bool, err error) {
	for _, st := range c {
		s, ok, err := st.Lookup(ctx, name)
		if err != nil {
			return Secret{}, st, false, fmt.Errorf("secret store %q: credential %q: %w", st.Name(), name, err)
		}
		if ok {
			return s, st, true, nil
		}
	}
	return Secret{}, nil, false, nil
}

// Names returns the stores' names in order, for an error that lists the
// stores Jam asked.
func (c Chain) Names() []string {
	ns := make([]string, len(c))
	for i, st := range c {
		ns[i] = st.Name()
	}
	return ns
}
