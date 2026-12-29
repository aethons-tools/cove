package storetest

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// runUserPrefConformance exercises the UserPrefStore contract. Values
// compare as JSON, not bytes: Postgres keeps them as jsonb.
func runUserPrefConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	const u, v = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa"), ident.ID("usr_01j9q3bbbbbbbbbbbbbbbbbbbb")
	want := func(t *testing.T, s jam.Store, user ident.ID, name, value string) {
		t.Helper()
		got, ok := s.UserPref(user, name)
		if !ok {
			t.Fatalf("UserPref(%s, %s): none saved, want %s", user, name, value)
		}
		var g, w any
		if err := json.Unmarshal(got, &g); err != nil {
			t.Fatalf("UserPref(%s, %s) = %s: %v", user, name, got, err)
		}
		_ = json.Unmarshal([]byte(value), &w)
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("UserPref(%s, %s) = %s, want %s", user, name, got, value)
		}
	}
	t.Run("user_pref_absent", func(t *testing.T) {
		s := newStore(t)
		if got, ok := s.UserPref(u, jam.PrefWorkTree); ok {
			t.Fatalf("UserPref = %s, want none", got)
		}
	})
	t.Run("user_pref_put_get_replace", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutUserPref(u, jam.PrefWorkTree, json.RawMessage(`{"group":"project","sort":"key"}`)); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, jam.PrefWorkTree, `{"group":"project","sort":"key"}`)
		if err := s.PutUserPref(u, jam.PrefWorkTree, json.RawMessage(`{"group":"none","sort":"changed"}`)); err != nil {
			t.Fatal(err)
		}
		want(t, s, u, jam.PrefWorkTree, `{"group":"none","sort":"changed"}`)
	})
	t.Run("user_pref_per_user_and_name", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutUserPref(u, jam.PrefWorkTree, json.RawMessage(`{"group":"state"}`)); err != nil {
			t.Fatal(err)
		}
		if err := s.PutUserPref(u, "other", json.RawMessage(`[1,2]`)); err != nil {
			t.Fatal(err)
		}
		if got, ok := s.UserPref(v, jam.PrefWorkTree); ok {
			t.Fatalf("another user's UserPref = %s", got)
		}
		want(t, s, u, jam.PrefWorkTree, `{"group":"state"}`)
		want(t, s, u, "other", `[1,2]`)
	})
	t.Run("user_pref_refused", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutUserPref(u, "", json.RawMessage(`{}`)); err == nil {
			t.Fatal("PutUserPref with no name succeeded")
		}
		if err := s.PutUserPref(u, jam.PrefWorkTree, json.RawMessage(`{not json`)); err == nil {
			t.Fatal("PutUserPref with a value that isn't JSON succeeded")
		}
		if got, ok := s.UserPref(u, jam.PrefWorkTree); ok {
			t.Fatalf("a refused PutUserPref saved %s", got)
		}
	})
	t.Run("user_pref_is_a_copy", func(t *testing.T) {
		s := newStore(t)
		val := json.RawMessage(`{"a":1}`)
		if err := s.PutUserPref(u, "copy", val); err != nil {
			t.Fatal(err)
		}
		val[2] = 'b'
		got, _ := s.UserPref(u, "copy")
		got[2] = 'c'
		want(t, s, u, "copy", `{"a":1}`)
	})
}
