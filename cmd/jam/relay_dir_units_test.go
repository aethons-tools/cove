package main

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/relay"
)

// withUnits gives k's intercom and directory a unit store that keeps its
// units' work logs, with ACME-7's unit, which k's ticket session works on;
// it returns the store, the unit, and the session's log.
func (k *relayKit) withUnits() (*jam.MemUnitStore, jam.UnitState, jam.Channel) {
	k.t.Helper()
	units := jam.NewMemUnitStore(nil, nil)
	units.KeepLogs(k.st, nil)
	acme, _ := jam.ProjectIDOf(k.st, "acme")
	u, err := units.CreateRef(context.Background(), acme, &jam.UnitRef{Connection: string(k.linear.ID), Key: "ACME-7", Issue: "iss-7"}, false)
	if err != nil {
		k.t.Fatal(err)
	}
	k.ic.SetUnits(units)
	k.dir.units = units
	k.ticket.UnitID = u.ID
	if err := k.st.PutInstance(k.ticket); err != nil {
		k.t.Fatal(err)
	}
	log, err := k.ticketChannel()
	if err != nil {
		k.t.Fatal(err)
	}
	if u, _ = units.Unit(u.ID); u.Log != log.ID {
		k.t.Fatalf("the unit records log %q, want the session's %s", u.Log, log.ID)
	}
	return units, u, log
}

// rekey appends the observation that ACME-7 is OPS-3 now: a Linear team move.
func rekey(t *testing.T, units *jam.MemUnitStore, u jam.UnitState) {
	t.Helper()
	now, key := time.Now(), "OPS-3"
	obs := jam.NewUnitEvent("linear", now, jam.IssueObservedData{Updated: now, Key: &key})
	obs.ID = jam.ObservedEventID(u.Ref.Connection, "iss-7", now)
	if _, err := units.Append(context.Background(), u.ID, obs); err != nil {
		t.Fatal(err)
	}
}

// A Linear team move while a session runs: comments on the issue's new key,
// and on its old one, reach the session's log through the unit, and the
// log's posts go to the new key.
func TestRouteLinearFollowsTheUnitsKey(t *testing.T) {
	k := newRelayKit(t)
	units, u, log := k.withUnits()
	rekey(t, units, u)
	for _, surface := range []string{"OPS-3", "ACME-7"} {
		ev := relay.Event{ForeignID: "c-" + surface, Surface: surface, Author: "Ann", AuthorID: "lin-ann", Body: "hi"}
		r, ok := k.trk.Route("linear", "acme", ev)
		if !ok || r.Channel != log.ID {
			t.Fatalf("a comment on %s routed to %+v %v, want the log", surface, r, ok)
		}
		if err := k.dir.Post(r, intercom.Squawk{ID: "in:linear:" + ev.ForeignID, From: r.From, Body: ev.Body, Origin: r.Origin, OriginRef: r.OriginRef}); err != nil {
			t.Fatal(err)
		}
	}
	if got := k.lg.InboxSince(ident.ID(k.ticket.ActorID), 0, 0); len(got) != 2 {
		t.Fatalf("the session hears %d comments, want 2", len(got))
	}
	m := k.send(k.ticket, "", "on it")
	wantSurfaces(t, "the log's post", k.trk.Surfaces("linear", m), map[string]string{"linear:OPS-3": ""})
}

// On a binding conflict the issue's comments still reach the unit's log,
// found through the unit, not the channel that holds the new key's binding.
func TestRouteLinearBindingConflict(t *testing.T) {
	k := newRelayKit(t)
	units, u, log := k.withUnits()
	acme, _ := jam.ProjectIDOf(k.st, "acme")
	holder, err := k.st.CreateChannel(jam.Channel{ProjectID: acme, Kind: jam.SourceWork, Key: "stray", Label: "stray",
		Bindings: []jam.Binding{{ConnectionID: k.linear.ID, Ref: "OPS-3", Mode: jam.BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}
	rekey(t, units, u)
	ev := relay.Event{ForeignID: "c1", Surface: "OPS-3", Author: "Ann", AuthorID: "lin-ann", Body: "hi"}
	if r, ok := k.trk.Route("linear", "acme", ev); !ok || r.Channel != log.ID {
		t.Fatalf("routed to %+v %v, want the unit's log, not %s", r, ok, holder.ID)
	}
}

// Once the unit's log has ended, the issue's comments go to the channel
// holding its binding, as before units.
func TestRouteLinearPastAnEndedLog(t *testing.T) {
	k := newRelayKit(t)
	_, _, log := k.withUnits()
	if err := k.st.ArchiveChannel(log.ID); err != nil {
		t.Fatal(err)
	}
	acme, _ := jam.ProjectIDOf(k.st, "acme")
	next, err := k.st.CreateChannel(jam.Channel{ProjectID: acme, Kind: jam.SourceRoom, Key: "eng", Label: "eng",
		Bindings: []jam.Binding{{ConnectionID: k.linear.ID, Ref: "ACME-7", Mode: jam.BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}
	ev := relay.Event{ForeignID: "c1", Surface: "ACME-7", Author: "Ann", AuthorID: "lin-ann", Body: "hi"}
	if r, ok := k.trk.Route("linear", "acme", ev); !ok || r.Channel != next.ID {
		t.Fatalf("routed to %+v %v, want %s, not the ended log", r, ok, next.ID)
	}
}
