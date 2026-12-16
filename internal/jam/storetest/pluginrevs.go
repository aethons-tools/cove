package storetest

import (
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// runPluginRevConformance exercises the PluginRevStore contract.
func runPluginRevConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	t.Run("plugin_rev_absent", func(t *testing.T) {
		s := newStore(t)
		if c, ok := s.PluginRev("protophor@aethons-tools"); ok || c != "" {
			t.Fatalf("PluginRev = %q, %v; want none", c, ok)
		}
		if all := s.PluginRevs(); len(all) != 0 {
			t.Fatalf("PluginRevs = %+v; want none", all)
		}
	})
	t.Run("plugin_rev_put_get_replace", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: "aaaa", ResolvedAt: at}); err != nil {
			t.Fatal(err)
		}
		if c, ok := s.PluginRev("protophor@aethons-tools"); !ok || c != "aaaa" {
			t.Fatalf("PluginRev = %q, %v", c, ok)
		}
		later := at.Add(15 * time.Minute)
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: "bbbb", ResolvedAt: later}); err != nil {
			t.Fatal(err)
		}
		if c, _ := s.PluginRev("protophor@aethons-tools"); c != "bbbb" {
			t.Fatalf("PluginRev after replace = %q; want bbbb", c)
		}
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "a@claude-plugins-official", Commit: "cccc", ResolvedAt: at}); err != nil {
			t.Fatal(err)
		}
		want := []jam.PluginRev{
			{Plugin: "a@claude-plugins-official", Commit: "cccc", ResolvedAt: at},
			{Plugin: "protophor@aethons-tools", Commit: "bbbb", ResolvedAt: later},
		}
		if got := s.PluginRevs(); !reflect.DeepEqual(got, want) {
			t.Fatalf("PluginRevs = %+v; want %+v", got, want)
		}
	})
	t.Run("plugin_rev_refuses_empty", func(t *testing.T) {
		s := newStore(t)
		for _, r := range []jam.PluginRev{{Commit: "aaaa", ResolvedAt: at}, {Plugin: "p@m", ResolvedAt: at}} {
			if err := s.PutPluginRev(r); err == nil {
				t.Errorf("PutPluginRev(%+v) = nil; want an error", r)
			}
		}
		if all := s.PluginRevs(); len(all) != 0 {
			t.Fatalf("PluginRevs = %+v; want none", all)
		}
	})
}
