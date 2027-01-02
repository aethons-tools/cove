//go:build integration

package jam

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// 0058_units_key_one_index.sql, run as an upgrade does: units.key keeps one
// index, the unique units_key on text_pattern_ops, which a key's equality
// and its prefix range both use, and which still refuses a second unit of
// one key.
func TestPgUnitsKeyOneIndexMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	// Undo 0058, as the store was before it.
	for _, q := range []string{
		`DROP INDEX units_key`,
		`CREATE UNIQUE INDEX units_key ON units (key) WHERE key IS NOT NULL`,
		`CREATE INDEX units_key_pattern ON units (key text_pattern_ops) WHERE key IS NOT NULL`,
		`DELETE FROM schema_migrations WHERE version = 58`,
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	units, err := NewPgUnitStore(ctx, s.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	units.KeyPrefixes(func(ident.ID) (string, bool) { return "ACME", true })
	before, err := units.Create(ctx, p.ID, UnitFields{Title: "before"}, "")
	if err != nil {
		t.Fatal(err)
	}

	m, err := NewPostgresStore(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	rows, err := m.Pool().Query(ctx, `SELECT indexname || ' ' || indexdef FROM pg_indexes
		WHERE tablename = 'units' AND indexdef ~ '\(key[ )]' ORDER BY indexname`)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 1 || !strings.HasPrefix(idx[0], "units_key CREATE UNIQUE INDEX") || !strings.Contains(idx[0], "text_pattern_ops") {
		t.Fatalf("indexes on units.key = %q, want the unique units_key on text_pattern_ops", idx)
	}

	units, err = NewPgUnitStore(ctx, m.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	units.KeyPrefixes(func(ident.ID) (string, bool) { return "ACME", true })
	if u, err := units.Create(ctx, p.ID, UnitFields{Title: "after"}, ""); err != nil || u.UnitKey != "ACME-2" {
		t.Errorf("Create = %q, %v; want ACME-2 after %s", u.UnitKey, err, before.UnitKey)
	}
	if _, err := m.Pool().Exec(ctx, `UPDATE units SET key = $1 WHERE key = 'ACME-2'`, before.UnitKey); !isKeyViolation(err) {
		t.Errorf("a second unit of %s: err = %v, want a units_key violation", before.UnitKey, err)
	}

	// Both the key's equality and its prefix range read the one index.
	tx, err := m.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT id FROM units WHERE key = 'ACME-1'`,
		`SELECT id FROM units WHERE key ~>=~ 'ACME-' AND key ~<~ 'ACME.'`,
		`SELECT id FROM units WHERE key LIKE 'ACME-%'`,
	} {
		rows, err := tx.Query(ctx, `EXPLAIN `+q)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "units_key") }) {
			t.Errorf("%s: plan reads no units_key:\n%s", q, strings.Join(plan, "\n"))
		}
	}
}

// isKeyViolation reports whether err is Postgres refusing a second unit of a
// key, by the index name isRefViolation reads.
func isKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return isRefViolation(err) && errors.As(err, &pgErr) && pgErr.ConstraintName == "units_key"
}
