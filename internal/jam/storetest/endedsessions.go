package storetest

import (
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

// runEndedSessionConformance exercises the EndedSessionStore contract.
func runEndedSessionConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	t.Run("end_instance_keeps_it_gone", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutInstance(jam.Instance{ActorID: "ses_x", Phase: jam.PhaseLive, Mission: "Fix the login test"}); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.EndedSession("ses_x"); ok {
			t.Fatal("a live session has an ended record")
		}
		if err := s.EndInstance("ses_x"); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.GetInstance("ses_x"); ok {
			t.Fatal("instance still present after EndInstance")
		}
		got, ok := s.EndedSession("ses_x")
		if !ok || got.Phase != jam.PhaseGone || got.Mission != "Fix the login test" {
			t.Fatalf("EndedSession = %+v, %v", got, ok)
		}
		if l := s.ListEndedSessions(); len(l) != 1 || l[0].ActorID != "ses_x" {
			t.Fatalf("ListEndedSessions = %+v", l)
		}
	})
	t.Run("end_instance_absent", func(t *testing.T) {
		s := newStore(t)
		if err := s.EndInstance("ses_x"); err == nil {
			t.Fatal("EndInstance of no instance: want an error")
		}
		if l := s.ListEndedSessions(); len(l) != 0 {
			t.Fatalf("ListEndedSessions = %+v, want none", l)
		}
	})
	t.Run("end_instance_again_replaces", func(t *testing.T) {
		s := newStore(t)
		for _, mission := range []string{"first", "second"} {
			if err := s.PutInstance(jam.Instance{ActorID: "ses_x", Phase: jam.PhaseLive, Mission: mission}); err != nil {
				t.Fatal(err)
			}
			if err := s.EndInstance("ses_x"); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := s.EndedSession("ses_x"); got.Mission != "second" {
			t.Fatalf("EndedSession mission = %q, want the last end's", got.Mission)
		}
	})
}
