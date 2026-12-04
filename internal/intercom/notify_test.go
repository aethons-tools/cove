package intercom

import (
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

const (
	notifyChan = "chn_01j9q3aaaaaaaaaaaaaaaaaaaa"
	notifyUser = "usr_01j9q3aaaaaaaaaaaaaaaaaaaa"
	notifySes  = "ses_01j9q3aaaaaaaaaaaaaaaaaaaa"
)

func hi() Squawk {
	return Squawk{Channel: notifyChan, From: notifyUser, Body: "hi"}
}

func TestNotifierPublishesEachAppend(t *testing.T) {
	bus := signaltest.Bus(t)
	ch, cancel := bus.Subscribe(signal.Filter{})
	defer cancel()
	n := NewNotifier(NewMemLog(nil), bus, func(c ident.ID) (string, string) {
		if c != notifyChan {
			t.Errorf("described %s", c)
		}
		return "work", "COV-1"
	})
	got, err := n.Append(hi(), []ident.ID{notifyUser, notifySes, notifySes})
	if err != nil {
		t.Fatal(err)
	}
	s := signaltest.Recv(t, ch)
	want := signal.Intercom{Channel: notifyChan, Message: got.ID, Kind: "work", Sessions: []string{notifySes}, Unit: "COV-1"}
	if s.Source != signal.SourceIntercom || s.ID != "intercom:"+got.ID || s.Intercom == nil ||
		s.Intercom.Channel != want.Channel || s.Intercom.Message != want.Message || s.Intercom.Kind != want.Kind ||
		s.Intercom.Unit != want.Unit || !slices.Equal(s.Intercom.Sessions, want.Sessions) {
		t.Fatalf("signal = %+v %+v, want %+v", s, s.Intercom, want)
	}
	// The wrapped store really got the message.
	if got := n.ListSince(0, 0); len(got) != 1 {
		t.Fatalf("store has %d messages, want 1", len(got))
	}
}

func TestNotifierSkipsFailedAppend(t *testing.T) {
	bus := signaltest.Bus(t)
	ch, cancel := bus.Subscribe(signal.Filter{})
	defer cancel()
	n := NewNotifier(NewMemLog(nil), bus, nil)
	if _, err := n.Append(Squawk{From: notifyUser}, nil); err == nil {
		t.Fatal("invalid squawk should fail")
	}
	signaltest.None(t, ch, 100*time.Millisecond)
}
