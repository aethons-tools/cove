package jam

import "github.com/aethons-tools/cove/internal/ident"

// Connections in use (intercom slice 1a-4): which connection serves a kind.

// connectionOfKind is "the connection of kind k": the live connection named k
// if there is one (the implicit connection 1a-3a created), else the
// lowest-id live connection of kind k. Caller holds mu.
func (m *memState) connectionOfKind(k string) (Connection, bool) {
	if c, ok := m.liveConnectionNamed(k); ok && c.Kind == k {
		return c, true
	}
	var best Connection
	found := false
	for _, c := range m.connections {
		if c.Kind == k && c.Status == StatusLive && (!found || c.ID < best.ID) {
			best, found = c, true
		}
	}
	return best, found
}

// ConnectionOfKind is the store's connection of kind k (see connectionOfKind).
func (m *memState) ConnectionOfKind(k string) (Connection, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connectionOfKind(k)
}

func (m *memState) prepareSetConnectionCred(id ident.ID, cred string) (Connection, error) {
	c, err := m.liveConnection(id)
	if err != nil {
		return Connection{}, err
	}
	c.CredName = cred
	return c, nil
}
