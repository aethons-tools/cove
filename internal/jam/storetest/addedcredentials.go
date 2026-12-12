package storetest

import (
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

// runAddedCredentialConformance exercises the AddedCredentialStore contract.
func runAddedCredentialConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	t.Run("added_credentials", func(t *testing.T) {
		s := newStore(t)
		if got := s.AddedCredentials(); len(got) != 0 {
			t.Fatalf("AddedCredentials = %q, want none", got)
		}
		for _, n := range []string{"sentry-token", "a-key", "sentry-token"} {
			if err := s.AddCredentialName(n); err != nil {
				t.Fatalf("AddCredentialName(%q): %v", n, err)
			}
		}
		if got := s.AddedCredentials(); !slices.Equal(got, []string{"a-key", "sentry-token"}) {
			t.Fatalf("AddedCredentials = %q", got)
		}
		if err := s.AddCredentialName(""); err == nil {
			t.Fatal("AddCredentialName(\"\") = nil, want an error")
		}
	})
}
