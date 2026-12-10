package jam

import (
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// AssistantSpecFor resolves session actorID's assistant spec through its
// role's model-spec (Role.ModelSpecName), at each call, so an edit to either
// spec applies to the next call: nil, nil when the model-spec names none (or
// isn't stored). A session that doesn't exist, or a model-spec naming an
// assistant spec that doesn't, is an error. The spec names its credential,
// never a value.
func AssistantSpecFor(store Store, actorID string) (*AssistantSpec, error) {
	inst, ok := store.GetInstance(actorID)
	if !ok {
		return nil, fmt.Errorf("session %q does not exist", actorID)
	}
	return assistantSpecOf(store, inst.Project, inst.Role)
}

// assistantSpecOf resolves the assistant spec of a session of role in
// project, as AssistantSpecFor does.
func assistantSpecOf(store Store, project, role string) (*AssistantSpec, error) {
	name := DefaultModelSpec
	if r, ok := store.GetRole(project, role); ok {
		name = r.ModelSpecName()
	}
	m, ok := store.GetModelSpec(name)
	if !ok || m.Assistant == "" {
		return nil, nil
	}
	a, ok := store.GetAssistantSpec(m.Assistant)
	if !ok {
		return nil, fmt.Errorf("assistant spec %q named by model-spec %q does not exist", m.Assistant, name)
	}
	return &a, nil
}

// SessionStamp labels inst's session events; the project by name (the
// instance holds its id).
func SessionStamp(store Store, inst Instance) sessionevents.Stamp {
	pid, _ := ProjectIDOf(store, inst.Project)
	return sessionevents.Stamp{Project: ProjectName(store, inst.Project), ProjectID: string(pid), OwnerID: string(inst.OwnerID), Role: inst.Role, Unit: inst.Unit, Owner: inst.Owner,
		SessionKind: inst.SessionKind, RaisedAt: inst.RaisedAt}
}

// AssistantRecorder records an assistant call's event as a session event of
// its session, in the session's Jam stream (the assistant client's Record).
func AssistantRecorder(store Store, in *sessionevents.Ingest) func(actorID string, at time.Time, raw []byte) error {
	return func(actorID string, at time.Time, raw []byte) error {
		inst, _ := store.GetInstance(actorID)
		_, err := in.Record(actorID, SessionStamp(store, inst), at, raw)
		return err
	}
}
