package storetest

import (
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// runSessionRecordConformance exercises the SessionRecordStore contract.
func runSessionRecordConformance(t *testing.T, newStore func(t *testing.T) jam.Store) {
	rec := jam.SessionRecord{
		CommitSeq: 42, CommitCursor: "m42", Focus: "fixing tests", FocusBy: "assistant", EscalationCategory: "infra",
		Report: &jam.TicketReport{State: jam.ReportInReview, PR: "https://x/pr/1"},
		Alarms: []jam.Alarm{{Name: "check", Schedule: "*/5 * * * *", Note: "look", NextAt: time.Unix(2000, 0).UTC()}},
	}
	t.Run("session_record_absent", func(t *testing.T) {
		s := newStore(t)
		if r, ok := s.SessionRecord("ses_x"); ok || !reflect.DeepEqual(r, jam.SessionRecord{}) {
			t.Fatalf("SessionRecord = %+v, %v; want none", r, ok)
		}
		if err := s.RemoveSessionRecord("ses_x"); err != nil {
			t.Fatalf("RemoveSessionRecord of none = %v", err)
		}
	})
	t.Run("session_record_put_get_remove", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutSessionRecord("ses_x", jam.SessionRecord{Focus: "old"}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutSessionRecord("ses_x", rec); err != nil {
			t.Fatal(err)
		}
		if r, ok := s.SessionRecord("ses_x"); !ok || !reflect.DeepEqual(r, rec) {
			t.Fatalf("SessionRecord = %+v, %v; want %+v", r, ok, rec)
		}
		if err := s.RemoveSessionRecord("ses_x"); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.SessionRecord("ses_x"); ok {
			t.Fatal("record still kept after RemoveSessionRecord")
		}
	})
	t.Run("session_record_outlives_instance", func(t *testing.T) {
		s := newStore(t)
		if err := s.PutInstance(jam.Instance{ActorID: "ses_x"}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutSessionRecord("ses_x", rec); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveInstance("ses_x"); err != nil {
			t.Fatal(err)
		}
		if r, ok := s.SessionRecord("ses_x"); !ok || !reflect.DeepEqual(r, rec) {
			t.Fatalf("after RemoveInstance: %+v, %v", r, ok)
		}
	})
}
