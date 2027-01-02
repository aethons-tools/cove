//go:build integration

package conditionpg

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the conditionpg integration tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	s, err := New(context.Background(), pool, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `TRUNCATE attention_conditions`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return s
}

func TestConditionpgRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	open := condition.Condition{Key: "cred.unavailable:x", Severity: condition.Critical, Summary: "s", Fix: "f", Since: now.Add(-time.Hour), LastSeen: now}
	if err := s.Save(ctx, open); err != nil {
		t.Fatal(err)
	}
	open.LastSeen = now.Add(time.Minute) // upsert same occurrence
	if err := s.Save(ctx, open); err != nil {
		t.Fatal(err)
	}
	r1 := now.Add(-48 * time.Hour)
	old := now.Add(-10 * 24 * time.Hour)
	for _, c := range []condition.Condition{
		{Key: "k:recent", Severity: condition.Warning, Summary: "r", Since: r1.Add(-time.Hour), LastSeen: r1, ResolvedAt: &r1},
		{Key: "k:old", Severity: condition.Warning, Summary: "o", Since: old.Add(-time.Hour), LastSeen: old, ResolvedAt: &old},
	} {
		if err := s.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load(ctx, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Load = %d rows, want open + recent", len(got))
	}
	for _, c := range got {
		if c.Key == "cred.unavailable:x" && (!c.Since.Equal(open.Since) || !c.LastSeen.Equal(open.LastSeen)) {
			t.Fatalf("open occurrence not upserted: %+v", c)
		}
	}
	if err := s.Prune(ctx, now.Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Load(ctx, time.Time{})
	if len(all) != 2 {
		t.Fatalf("after prune = %d rows, want 2 (old pruned)", len(all))
	}
}

func TestConditionpgLoadSkipsUndecodableRows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	good := condition.Condition{Key: "k:good", Severity: condition.Warning, Summary: "g", Since: now, LastSeen: now}
	if err := s.Save(ctx, good); err != nil {
		t.Fatal(err)
	}
	// Valid JSON (the column is jsonb) that does not decode into a Condition.
	if _, err := s.pool.Exec(ctx, `INSERT INTO attention_conditions (key, since, doc) VALUES ('k:bad', $1, '{"key": 5}')`, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(ctx, time.Time{})
	if err != nil {
		t.Fatalf("Load failed on an undecodable row: %v", err)
	}
	if len(got) != 1 || got[0].Key != "k:good" {
		t.Fatalf("Load = %+v, want only k:good", got)
	}
}

func TestConditionpgSaveResolvesTheSameOccurrence(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	c := condition.Condition{Key: "k:a", Severity: condition.Warning, Summary: "a", Since: now.Add(-time.Hour), LastSeen: now}
	if err := s.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ResolvedAt = &now
	if err := s.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ResolvedAt == nil || !got[0].ResolvedAt.Equal(now) {
		t.Fatalf("Load = %+v, want the one occurrence, resolved at %v", got, now)
	}
	// The resolved_at column follows the doc: Load's filter drops it.
	if got, _ := s.Load(ctx, now.Add(time.Second)); len(got) != 0 {
		t.Fatalf("Load after the resolution = %+v, want none", got)
	}
}

func TestConditionpgKeepsEachOccurrence(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	r := now.Add(-time.Hour)
	first := condition.Condition{Key: "k:a", Severity: condition.Critical, Summary: "a", Since: now.Add(-2 * time.Hour), LastSeen: r, ResolvedAt: &r}
	second := condition.Condition{Key: "k:a", Severity: condition.Critical, Summary: "a", Since: now, LastSeen: now}
	for _, c := range []condition.Condition{first, second} {
		if err := s.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var open, resolved int
	for _, c := range got {
		if c.Key != "k:a" {
			t.Fatalf("unexpected row %+v", c)
		}
		if c.IsOpen() {
			open++
		} else {
			resolved++
		}
	}
	if open != 1 || resolved != 1 {
		t.Fatalf("Load = %d open, %d resolved; want one of each (keyed by key and since)", open, resolved)
	}
}

func TestConditionpgLoadIncludesTheCutoff(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cut := time.Now().UTC().Truncate(time.Microsecond)
	before := cut.Add(-time.Microsecond)
	for _, c := range []condition.Condition{
		{Key: "k:at", Severity: condition.Info, Summary: "at", Since: cut.Add(-time.Hour), LastSeen: cut, ResolvedAt: &cut},
		{Key: "k:before", Severity: condition.Info, Summary: "before", Since: cut.Add(-time.Hour), LastSeen: before, ResolvedAt: &before},
	} {
		if err := s.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load(ctx, cut)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Key != "k:at" {
		t.Fatalf("Load(cut) = %+v, want only k:at (resolved at the cutoff)", got)
	}
}

func TestConditionpgPruneKeepsOpenAndRecent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	cut := now.Add(-time.Hour)
	old := cut.Add(-time.Microsecond)
	for _, c := range []condition.Condition{
		{Key: "k:open", Severity: condition.Warning, Summary: "o", Since: now.Add(-30 * 24 * time.Hour), LastSeen: now},
		{Key: "k:at", Severity: condition.Warning, Summary: "at", Since: cut.Add(-time.Hour), LastSeen: cut, ResolvedAt: &cut},
		{Key: "k:old", Severity: condition.Warning, Summary: "old", Since: old.Add(-time.Hour), LastSeen: old, ResolvedAt: &old},
	} {
		if err := s.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Prune(ctx, cut); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, c := range got {
		keys[c.Key] = true
	}
	if len(got) != 2 || !keys["k:open"] || !keys["k:at"] {
		t.Fatalf("after Prune(cut) = %v, want k:open (however old) and k:at (resolved at the cutoff)", keys)
	}
}

func TestConditionpgNewIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := s.Save(ctx, condition.Condition{Key: "k:a", Severity: condition.Info, Summary: "a", Since: now, LastSeen: now}); err != nil {
		t.Fatal(err)
	}
	s2, err := New(ctx, s.pool, nil)
	if err != nil {
		t.Fatalf("second New: %v", err)
	}
	if got, err := s2.Load(ctx, time.Time{}); err != nil || len(got) != 1 {
		t.Fatalf("Load after a second New = %d rows, %v; want the row kept", len(got), err)
	}
}

func TestConditionpgErrorsArePrefixed(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	dead := &Store{pool: pool, log: s.log}
	pool.Close() // every call now fails
	now := time.Now().UTC()
	for name, err := range map[string]error{
		"Save":  dead.Save(ctx, condition.Condition{Key: "k:a", Severity: condition.Info, Summary: "a", Since: now, LastSeen: now}),
		"Load":  func() error { _, err := dead.Load(ctx, now); return err }(),
		"Prune": dead.Prune(ctx, now),
	} {
		if err == nil || !strings.HasPrefix(err.Error(), "conditionpg: ") {
			t.Errorf("%s on a closed pool: %v, want a conditionpg: error", name, err)
		}
	}
}
