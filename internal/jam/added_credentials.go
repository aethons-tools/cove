package jam

import (
	"fmt"
	"slices"
)

// AddedCredentialStore is the Store's added_credentials table: the credential
// names added from the console's Credentials page
// (metafore/books/architecture/usage/jam/ui-credentials.md), which the page
// lists while nothing demands them. Names only, never values.
type AddedCredentialStore interface {
	// AddedCredentials is the added names, sorted.
	AddedCredentials() []string
	// AddCredentialName records name; adding it again is a no-op.
	AddCredentialName(name string) error
}

func checkAddedCredential(name string) error {
	if name == "" {
		return fmt.Errorf("added credential: empty name")
	}
	return nil
}

func (m *memState) AddedCredentials() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.addedCreds))
	for n := range m.addedCreds {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func (fs *MemStore) AddCredentialName(name string) error {
	if err := checkAddedCredential(name); err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.addedCreds[name] = true
	return nil
}
