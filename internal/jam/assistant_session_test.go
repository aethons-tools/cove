package jam

import (
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// A session's assistant spec comes from its role's model-spec, read again at
// each call.
func TestAssistantSpecFor(t *testing.T) {
	st := NewMemStore()
	must(t, st.PutAssistantSpec(validAssistant()))
	m := validSpec()
	m.Name = "coder-spec"
	m.Assistant = "haiku-assistant"
	must(t, st.PutModelSpec(m))
	must(t, st.PutRole(DefaultProject, Role{Name: "coder", ModelSpec: m.Name}))
	must(t, st.PutRole(DefaultProject, Role{Name: "plain"}))
	must(t, st.PutInstance(Instance{ActorID: "w1", Project: DefaultProject, Role: "coder"}))
	must(t, st.PutInstance(Instance{ActorID: "w2", Project: DefaultProject, Role: "plain"}))

	a, err := AssistantSpecFor(st, "w1")
	if err != nil || a == nil || a.Name != "haiku-assistant" {
		t.Fatalf("AssistantSpecFor = %+v, %v", a, err)
	}
	if a, err := AssistantSpecFor(st, "w2"); a != nil || err != nil { // claude-default isn't stored
		t.Fatalf("a role on an unstored default: %+v, %v", a, err)
	}
	m.Assistant = ""
	must(t, st.PutModelSpec(m))
	if a, err := AssistantSpecFor(st, "w1"); a != nil || err != nil {
		t.Fatalf("after the model-spec dropped its assistant: %+v, %v", a, err)
	}
	if _, err := AssistantSpecFor(st, "gone"); err == nil || !strings.Contains(err.Error(), `session "gone"`) {
		t.Fatalf("an unknown session: err = %v", err)
	}
}

func TestAssistantRecorderStampsTheSession(t *testing.T) {
	st := NewMemStore()
	must(t, st.PutInstance(Instance{ActorID: "w1", Project: DefaultProject, Role: "coder", Unit: "COV-1"}))
	evs := sessionevents.NewMemStore()
	rec := AssistantRecorder(st, sessionevents.NewIngest(evs, sessionevents.NewHub(), nil))
	must(t, rec("w1", time.Unix(5, 0), []byte(`{"type":"cove","subtype":"assistant","duty":"focus","cost_usd":0.001}`)))
	got, _ := evs.List(sessionevents.Filter{ActorID: "w1", StreamID: sessionevents.JamStreamID("w1")})
	if len(got) != 1 || got[0].Stamp.Role != "coder" || got[0].Stamp.Unit != "COV-1" || got[0].Index.CostUSD != 0.001 {
		t.Fatalf("recorded %+v", got)
	}
}
