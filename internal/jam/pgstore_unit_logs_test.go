//go:build integration

package jam

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/jackc/pgx/v5"
)

// On Postgres, an append that re-keys a unit and moves it to another
// project re-keys, re-binds, and moves its work log in the same
// transaction, and a room that held the old key's binding holds the new
// key's: the registry shows it at once, and the database has it for the
// next start. On a binding conflict the append succeeds, the log keeps its
// old key's binding, and a warning names both channels.
func TestPgUnitLogFollowsItsUnit(t *testing.T) {
	s := openPgForUnits(t)
	ctx := context.Background()
	for _, name := range []string{"acme", "ops"} {
		if err := s.CreateProject(name); err != nil {
			t.Fatal(err)
		}
	}
	acme, _ := s.GetProject("acme")
	ops, _ := s.GetProject("ops")
	conn, err := s.CreateConnection(Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	log, err := s.CreateChannel(Channel{ProjectID: acme.ID, Kind: SourceWork, Key: string(conn.ID) + "/ACME-7", Label: "ACME-7",
		Bindings: []Binding{{ConnectionID: conn.ID, Ref: "ACME-7", Mode: BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}
	// A room bound to the issue, as an older Jam stored it: a room binds
	// nothing now, so no store write can bind one.
	room, err := s.CreateChannel(Channel{ProjectID: acme.ID, Kind: SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	room.Bindings = []Binding{{ConnectionID: conn.ID, Ref: "ACME-7", Mode: BindEgress}}
	if err := s.registryTx("seed", func(ctx context.Context, tx pgx.Tx) error { return putChannelTx(ctx, tx, room) }); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.applyPutChannel(room)
	s.mu.Unlock()
	warned := &bytes.Buffer{}
	units, err := NewPgUnitStore(ctx, s.Pool(), nil, nil, slog.New(slog.NewTextHandler(warned, nil)))
	if err != nil {
		t.Fatal(err)
	}
	units.KeepLogs(s)
	u, err := units.CreateRef(ctx, acme.ID, &UnitRef{Connection: string(conn.ID), Key: "ACME-7", Issue: "iss-7"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, u.ID, log.ID); err != nil {
		t.Fatal(err)
	}

	now, key := time.Now(), "OPS-3"
	obs := NewUnitEvent("linear", now, IssueObservedData{Updated: now, Key: &key})
	obs.ID = ObservedEventID(string(conn.ID), "iss-7", now)
	moved := NewUnitEvent("linear", now, UnitMovedData{Project: ops.ID, From: acme.ID})
	if _, err := units.Append(ctx, u.ID, obs, moved); err != nil {
		t.Fatal(err)
	}

	wantLog := func(s *PostgresStore, what string) {
		t.Helper()
		ch, ok := s.ChannelByKey(ops.ID, SourceWork, string(conn.ID)+"/OPS-3")
		if !ok || ch.ID != log.ID || ch.Label != "OPS-3" ||
			!slices.Equal(ch.Bindings, []Binding{{ConnectionID: conn.ID, Ref: "OPS-3", Mode: BindBoth}}) {
			t.Fatalf("%s: log = %+v %v", what, ch, ok)
		}
		if got, ok := s.ChannelByBinding(conn.ID, "OPS-3"); !ok || got.ID != log.ID {
			t.Fatalf("%s: OPS-3's ingress = %+v %v", what, got, ok)
		}
		if r, _ := s.GetChannel(room.ID); len(r.Bindings) != 0 {
			t.Fatalf("%s: room bindings = %+v, want none: a room gives up its issue's binding", what, r.Bindings)
		}
	}
	wantLog(s, "the registry")
	again, err := NewPostgresStore(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	wantLog(again, "the database")
	var project string
	if err := s.Pool().QueryRow(ctx, `SELECT project_id FROM channels WHERE id = $1`, log.ID).Scan(&project); err != nil || project != string(ops.ID) {
		t.Fatalf("channels.project_id = %q, %v; want %s", project, err, ops.ID)
	}
	if st, ok := units.UnitByKey([]ident.ID{ops.ID}, "ACME-7"); !ok || st.ID != u.ID || st.Log != log.ID || st.Project != ops.ID {
		t.Fatalf("by the old key: %+v %v", st, ok)
	}

	// A binding conflict: the new key's binding is another channel's.
	holder, err := s.CreateChannel(Channel{ProjectID: ops.ID, Kind: SourceWork, Key: "stray", Label: "stray",
		Bindings: []Binding{{ConnectionID: conn.ID, Ref: "OPS-9", Mode: BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}
	later, key2 := now.Add(time.Second), "OPS-9"
	obs2 := NewUnitEvent("linear", later, IssueObservedData{Updated: later, Key: &key2})
	obs2.ID = ObservedEventID(string(conn.ID), "iss-7", later)
	if _, err := units.Append(ctx, u.ID, obs2); err != nil {
		t.Fatal(err)
	}
	ch, _ := s.GetChannel(log.ID)
	if ch.Key != string(conn.ID)+"/OPS-9" || !slices.Equal(ch.Bindings, []Binding{{ConnectionID: conn.ID, Ref: "OPS-3", Mode: BindBoth}}) {
		t.Fatalf("log after the conflict = %+v", ch)
	}
	if got, _ := s.ChannelByBinding(conn.ID, "OPS-9"); got.ID != holder.ID {
		t.Fatalf("OPS-9's ingress moved to %s", got.ID)
	}
	if w := warned.String(); !strings.Contains(w, string(log.ID)) || !strings.Contains(w, string(holder.ID)) {
		t.Fatalf("warning = %q", w)
	}

	// A clean re-key after the conflict binds the log to the new key alone.
	last, key3 := later.Add(time.Second), "OPS-10"
	obs3 := NewUnitEvent("linear", last, IssueObservedData{Updated: last, Key: &key3})
	obs3.ID = ObservedEventID(string(conn.ID), "iss-7", last)
	if _, err := units.Append(ctx, u.ID, obs3); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.GetChannel(log.ID); ch.Key != string(conn.ID)+"/OPS-10" ||
		!slices.Equal(ch.Bindings, []Binding{{ConnectionID: conn.ID, Ref: "OPS-10", Mode: BindBoth}}) {
		t.Fatalf("log after a clean re-key = %+v", ch)
	}

	// A log recorded on its unit is brought in step with it: one made from
	// the unit as it was before its re-keys takes its key and binding.
	stale, err := s.CreateChannel(Channel{ProjectID: ops.ID, Kind: SourceWork, Key: string(conn.ID) + "/ACME-7", Label: "ACME-7",
		Bindings: []Binding{{ConnectionID: conn.ID, Ref: "ACME-7", Mode: BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveChannel(log.ID); err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, u.ID, stale.ID); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.GetChannel(stale.ID); ch.Key != string(conn.ID)+"/OPS-10" ||
		!slices.Equal(ch.Bindings, []Binding{{ConnectionID: conn.ID, Ref: "OPS-10", Mode: BindBoth}}) {
		t.Fatalf("log set from a stale unit = %+v", ch)
	}
}
