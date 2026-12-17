package storetest

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// runPluginRevConformance exercises the PluginRevStore contract.
func runPluginRevConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	commitA, commitB, commitC := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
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
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: commitA, ResolvedAt: at}); err != nil {
			t.Fatal(err)
		}
		if c, ok := s.PluginRev("protophor@aethons-tools"); !ok || c != commitA {
			t.Fatalf("PluginRev = %q, %v", c, ok)
		}
		later := at.Add(15 * time.Minute)
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "protophor@aethons-tools", Commit: commitB, ResolvedAt: later}); err != nil {
			t.Fatal(err)
		}
		if c, _ := s.PluginRev("protophor@aethons-tools"); c != commitB {
			t.Fatalf("PluginRev after replace = %q; want %s", c, commitB)
		}
		// Inserted out of order, so a store that lists in insertion (or
		// reverse) order fails.
		for _, p := range []string{"zeta@m", "a@claude-plugins-official", "m@m"} {
			if err := s.PutPluginRev(jam.PluginRev{Plugin: p, Commit: commitC, ResolvedAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		want := []jam.PluginRev{
			{Plugin: "a@claude-plugins-official", Commit: commitC, ResolvedAt: at},
			{Plugin: "m@m", Commit: commitC, ResolvedAt: at},
			{Plugin: "protophor@aethons-tools", Commit: commitB, ResolvedAt: later},
			{Plugin: "zeta@m", Commit: commitC, ResolvedAt: at},
		}
		if got := s.PluginRevs(); !reflect.DeepEqual(got, want) {
			t.Fatalf("PluginRevs = %+v; want %+v", got, want)
		}
	})
	t.Run("plugin_rev_truncates_to_microseconds", func(t *testing.T) {
		s := newStore(t)
		local := at.Add(1500 * time.Nanosecond).In(time.FixedZone("x", 3600))
		if err := s.PutPluginRev(jam.PluginRev{Plugin: "p@m", Commit: commitA, ResolvedAt: local}); err != nil {
			t.Fatal(err)
		}
		want := []jam.PluginRev{{Plugin: "p@m", Commit: commitA, ResolvedAt: at.Add(time.Microsecond)}}
		if got := s.PluginRevs(); !reflect.DeepEqual(got, want) {
			t.Fatalf("PluginRevs = %+v; want %+v (UTC, truncated to the microsecond)", got, want)
		}
	})
	t.Run("plugin_rev_refuses_bad", func(t *testing.T) {
		s := newStore(t)
		for _, r := range []jam.PluginRev{
			{Commit: commitA, ResolvedAt: at},
			{Plugin: "p@m", ResolvedAt: at},
			{Plugin: "p@m", Commit: "aaaa", ResolvedAt: at},
			{Plugin: "p@m", Commit: strings.Repeat("A", 40), ResolvedAt: at},
			{Plugin: "p@m", Commit: strings.Repeat("g", 40), ResolvedAt: at},
			{Plugin: "p@m", Commit: strings.Repeat("a", 41), ResolvedAt: at},
		} {
			if err := s.PutPluginRev(r); err == nil {
				t.Errorf("PutPluginRev(%+v) = nil; want an error", r)
			}
		}
		if all := s.PluginRevs(); len(all) != 0 {
			t.Fatalf("PluginRevs = %+v; want none", all)
		}
	})
}
