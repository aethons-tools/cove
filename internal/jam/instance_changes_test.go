package jam

import (
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

func TestInstanceChangesPublishesCardFieldsOnly(t *testing.T) {
	bus := signaltest.Bus(t)
	ch, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceStudio}})
	defer cancel()
	c := NewInstanceChanges(NewMemStore(), bus)
	inst := Instance{ActorID: "a", Project: "p", Role: "coder", Unit: "COV-1", Phase: PhaseLive, Activity: ActivityRunning}
	put := func() {
		t.Helper()
		if err := c.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
	put()
	s := signaltest.Recv(t, ch)
	if st := s.Studio; st == nil || st.Session != "a" || st.Project != "p" || st.Role != "coder" || st.Unit != "COV-1" ||
		st.Phase != string(PhaseLive) || st.Activity != string(ActivityRunning) || !slices.Equal(st.Changed, []string{"phase", "activity"}) {
		t.Fatalf("a new instance = %+v", s.Studio)
	}
	inst.LastSeen = inst.LastSeen.Add(1)
	inst.CommitSeq = 9
	put()
	signaltest.None(t, ch, 50*time.Millisecond)
	// In order: asking needs a person only once the session waits.
	for _, c := range []struct {
		name    string
		change  func()
		changed []string
	}{
		{"phase", func() { inst.Phase = PhaseIdled }, []string{"phase"}},
		{"activity", func() { inst.Activity = ActivityWaiting }, []string{"activity"}},
		{"asked", func() { inst.EscalationAsked = true }, []string{"asks"}},
		{"mission", func() { inst.Mission = "m" }, []string{"mission"}},
		{"focus", func() { inst.Focus = "f" }, []string{"focus"}},
		{"focus by", func() { inst.FocusBy = "assistant" }, []string{"focus"}},
		{"asks", func() { inst.OpenAsks = 1 }, []string{"asks"}},
		{"alarms", func() { inst.Alarms = []Alarm{{Name: "x"}} }, []string{"alarms"}},
		{"exposures", func() { inst.Exposures = []Exposure{{Name: "p"}} }, []string{"previews"}},
		{"kept", func() { inst.KeptProcesses = 2 }, []string{"kept"}},
		{"name", func() { inst.Name = "n" }, nil},
	} {
		c.change()
		put()
		if s := signaltest.Recv(t, ch); !slices.Equal(s.Studio.Changed, c.changed) {
			t.Errorf("%s change: changed = %v, want %v", c.name, s.Studio.Changed, c.changed)
		}
	}
	if err := c.RemoveInstance("a"); err != nil {
		t.Fatal(err)
	}
	if s := signaltest.Recv(t, ch); s.Studio.Phase != string(PhaseGone) || !slices.Equal(s.Studio.Changed, []string{"phase"}) || s.Studio.Unit != "COV-1" {
		t.Fatalf("a removal = %+v", s.Studio)
	}
	if _, ok := c.GetInstance("a"); ok {
		t.Fatal("reads pass through to the store")
	}
}
