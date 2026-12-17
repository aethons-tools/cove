package storetest

import (
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// runAppScopeConformance exercises the ScopeStore contract.
func runAppScopeConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	const u, v = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa"), ident.ID("usr_01j9q3bbbbbbbbbbbbbbbbbbbb")
	// withProjects is a fresh store holding the projects names.
	withProjects := func(t *testing.T, names ...string) jam.Store {
		t.Helper()
		s := newStore(t)
		for _, n := range names {
			if err := s.CreateProject(n); err != nil {
				t.Fatalf("CreateProject %s: %v", n, err)
			}
		}
		return s
	}
	want := func(t *testing.T, s jam.Store, user ident.ID, common bool, hidden ...string) {
		t.Helper()
		got := s.AppScope(user)
		if got.Common != common || !slices.Equal(got.Hidden, hidden) {
			t.Fatalf("AppScope = %+v, want common %v, hidden %q", got, common, hidden)
		}
	}
	t.Run("app_scope_absent_is_everything", func(t *testing.T) {
		s := withProjects(t, "acme")
		want(t, s, u, true)
	})
	t.Run("app_scope_put_get_replace", func(t *testing.T) {
		s := withProjects(t, "acme", "beta", "gamma")
		if err := s.PutAppScope(u, jam.AppScope{Common: false, Hidden: []string{"gamma", "acme"}}); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, false, "gamma", "acme")
		want(t, s, v, true)
		if err := s.PutAppScope(u, jam.AppScope{Common: true, Hidden: []string{"beta"}}); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, true, "beta")
		if err := s.PutAppScope(u, jam.AppScope{Common: true}); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, true)
	})
	t.Run("app_scope_drops_unknown_and_repeated_names", func(t *testing.T) {
		s := withProjects(t, "acme", "beta")
		if err := s.PutAppScope(u, jam.AppScope{Hidden: []string{"beta", "nope", "beta", "acme"}}); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, false, "beta", "acme")
	})
	t.Run("app_scope_follows_a_project_rename", func(t *testing.T) {
		s := withProjects(t, "acme", "beta")
		if err := s.PutAppScope(u, jam.AppScope{Common: true, Hidden: []string{"acme", "beta"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.RenameProject("acme", "apex"); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, true, "apex", "beta")
	})
	t.Run("app_scope_drops_a_removed_project", func(t *testing.T) {
		s := withProjects(t, "acme", "beta")
		if err := s.PutAppScope(u, jam.AppScope{Common: true, Hidden: []string{"acme", "beta"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveProject("acme"); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, true, "beta")
		// A new project under the removed one's name starts in scope.
		if err := s.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, true, "beta")
	})
	t.Run("app_scope_kept_when_the_user_is_removed", func(t *testing.T) {
		s := withProjects(t, "acme")
		a, err := s.CreateUser(jam.User{Name: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.PutAppScope(a.ID, jam.AppScope{Common: false, Hidden: []string{"acme"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveUser(a.ID); err != nil {
			t.Fatal(err)
		}
		want(t, s, a.ID, false, "acme")
	})
	t.Run("app_scope_is_a_copy", func(t *testing.T) {
		s := withProjects(t, "acme", "beta")
		hidden := []string{"acme", "beta"}
		if err := s.PutAppScope(u, jam.AppScope{Hidden: hidden}); err != nil {
			t.Fatal(err)
		}
		hidden[0] = "beta"
		got := s.AppScope(u)
		got.Hidden[1] = "mutated"
		want(t, s, u, false, "acme", "beta")
	})
}
