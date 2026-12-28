package dispatcher

import (
	"context"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/jam"
)

type fakeRaiser struct {
	specs []jam.RaiseSpec
	err   error
}

func (f *fakeRaiser) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	f.specs = append(f.specs, spec)
	if f.err != nil {
		return jam.Instance{}, "", "", f.err
	}
	return jam.Instance{ActorID: spec.ActorID}, "tok", "sec", nil
}

type fakeRegistry struct{ insts []jam.Instance }

func (f *fakeRegistry) GetInstance(actorID string) (jam.Instance, bool) {
	for _, i := range f.insts {
		if i.ActorID == actorID {
			return i, true
		}
	}
	return jam.Instance{}, false
}
func (f *fakeRegistry) ListInstances() []jam.Instance { return f.insts }

// fakeAdmitter grants the first `allow` calls, then denies (or always grants when
// `grant` is set) — standing in for the Allocator so Requisitioner tests exercise
// grant-before-raise admission without a registry-derived cap. It records the
// reservation IDs it granted and the ones passed to RecordRelease so tests can
// assert grant ordering and compensation on post-grant failure.
type fakeAdmitter struct {
	allow    int  // grant the first `allow` Grant calls, then deny
	grant    bool // when true, always grant (ignores allow)
	calls    int
	granted  []string
	requests []allocator.Request
	released []string
	grantErr error
}

func (f *fakeAdmitter) Grant(_ context.Context, req allocator.Request) (bool, error) {
	f.calls++
	f.requests = append(f.requests, req)
	if f.grantErr != nil {
		return false, f.grantErr
	}
	ok := f.grant || f.calls <= f.allow
	if ok {
		f.granted = append(f.granted, req.ReservationID)
	}
	return ok, nil
}

func (f *fakeAdmitter) RecordRelease(_ context.Context, project, role, reservationID string) error {
	f.released = append(f.released, reservationID)
	return nil
}

func TestTurnEndProtocolNoExitOnQuestion(t *testing.T) {
	for _, want := range []string{"`call_in`", "only once your work has landed"} {
		if !strings.Contains(turnEndProtocol, want) {
			t.Errorf("turnEndProtocol missing %q", want)
		}
	}
	if strings.Contains(turnEndProtocol, "ask with `send` and end your turn") {
		t.Error("turnEndProtocol still tells a stuck session to end its turn after a send")
	}
}
