//go:build integration

package jam

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// On Postgres, an append that re-keys a unit and moves it to another
// project re-keys and moves its work log in the same transaction: the
// registry shows it at once, and the database has it for the next start.
// When another live log has the new key the append succeeds, the log keeps
// its old key, and a warning names both channels.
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
	log, err := s.CreateChannel(Channel{ProjectID: acme.ID, Kind: SourceWork, Key: string(conn.ID) + "/ACME-7", Label: "ACME-7"})
	if err != nil {
		t.Fatal(err)
	}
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
		if !ok || ch.ID != log.ID || ch.Label != "OPS-3" {
			t.Fatalf("%s: log = %+v %v", what, ch, ok)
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

	// A key conflict: another live log has the new key.
	holder, err := s.CreateChannel(Channel{ProjectID: ops.ID, Kind: SourceWork, Key: string(conn.ID) + "/OPS-9", Label: "OPS-9"})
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
	if ch.Key != string(conn.ID)+"/OPS-3" {
		t.Fatalf("log after the conflict = %+v, want its old key", ch)
	}
	if w := warned.String(); !strings.Contains(w, string(log.ID)) || !strings.Contains(w, string(holder.ID)) {
		t.Fatalf("warning = %q", w)
	}

	// A clean re-key after the conflict takes the new key.
	last, key3 := later.Add(time.Second), "OPS-10"
	obs3 := NewUnitEvent("linear", last, IssueObservedData{Updated: last, Key: &key3})
	obs3.ID = ObservedEventID(string(conn.ID), "iss-7", last)
	if _, err := units.Append(ctx, u.ID, obs3); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.GetChannel(log.ID); ch.Key != string(conn.ID)+"/OPS-10" {
		t.Fatalf("log after a clean re-key = %+v", ch)
	}

	// A log recorded on its unit is brought in step with it: one made from
	// the unit as it was before its re-keys takes its key.
	stale, err := s.CreateChannel(Channel{ProjectID: ops.ID, Kind: SourceWork, Key: string(conn.ID) + "/ACME-7", Label: "ACME-7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveChannel(log.ID); err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, u.ID, stale.ID); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.GetChannel(stale.ID); ch.Key != string(conn.ID)+"/OPS-10" {
		t.Fatalf("log set from a stale unit = %+v", ch)
	}
}
