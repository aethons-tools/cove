//go:build integration

package jam_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// freshSchemaDSN is JAM_TEST_POSTGRES_DSN in a new, empty schema of its own,
// dropped when t ends.
func freshSchemaDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "jam_test_" + hex.EncodeToString(b)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(admin.Close)
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	return dsn + " search_path=" + schema
}

// TestPostgresShortIDMigration: the migration that adds short ids numbers the
// channels, sessions, accounts and app tokens already stored, each kind in id
// order, and the store's next insert of a kind carries on after them.
func TestPostgresShortIDMigration(t *testing.T) {
	ctx := context.Background()
	dsn := freshSchemaDSN(t)
	if err := jam.MigrateUpToForTest(ctx, dsn, 36); err != nil {
		t.Fatalf("migrate to 36: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const (
		prj = "prj_01j9q3aaaaaaaaaaaaaaaaaaaa"
		usr = "usr_01j9q3aaaaaaaaaaaaaaaaaaaa"
		con = "con_01j9q3aaaaaaaaaaaaaaaaaaaa"
		// Inserted out of id order: the migration numbers by id.
		chn1, chn2, chn3 = "chn_01j9q3aaaaaaaaaaaaaaaaaaaa", "chn_01j9q3bbbbbbbbbbbbbbbbbbbb", "chn_01j9q3cccccccccccccccccccc"
		acc1, acc2       = "acc_01j9q3aaaaaaaaaaaaaaaaaaaa", "acc_01j9q3bbbbbbbbbbbbbbbbbbbb"
		// A live session, an ended one, one that is only a channel member,
		// and a grandfathered (pre-registry) id.
		ses1, ses2, ses3 = "ses_01j9q3aaaaaaaaaaaaaaaaaaaa", "ses_01j9q3bbbbbbbbbbbbbbbbbbbb", "ses_01j9q3cccccccccccccccccccc"
		legacy           = "jam-legacy-session"
		apt1, apt2       = "apt_01j9q3aaaaaaaaaaaaaaaaaaaa", "apt_01j9q3bbbbbbbbbbbbbbbbbbbb"
	)
	channel := func(id, key string) string {
		return fmt.Sprintf(`INSERT INTO channels (id, project_id, kind, key, status, doc) VALUES ('%s', '%s', 'room', '%s', 'live',
			'{"id":"%s","project_id":"%s","kind":"room","key":"%s","label":"%s","status":"live"}')`, id, prj, key, id, prj, key, key)
	}
	account := func(id, uid string) string {
		return fmt.Sprintf(`INSERT INTO accounts (id, connection_id, service_uid, status, doc) VALUES ('%s', '%s', '%s', 'live',
			'{"id":"%s","connection_id":"%s","service_uid":"%s","status":"live"}')`, id, con, uid, id, con, uid)
	}
	token := func(id, hash string) string {
		return fmt.Sprintf(`INSERT INTO app_tokens (id, user_id, token_hash, label, created_at, last_used_at, expires_at)
			VALUES ('%s', '%s', '%s', 'VS Code', now(), now(), now() + interval '1 day')`, id, usr, hash)
	}
	for _, stmt := range []string{
		`INSERT INTO participants (id, kind) VALUES ('` + prj + `', 'prj'), ('` + usr + `', 'usr'), ('` + con + `', 'con'),
			('` + chn3 + `', 'chn'), ('` + chn1 + `', 'chn'), ('` + chn2 + `', 'chn'), ('` + acc2 + `', 'acc'), ('` + acc1 + `', 'acc'),
			('` + ses3 + `', 'ses')`,
		`INSERT INTO projects (name, id, doc) VALUES ('acme', '` + prj + `', '{"name":"acme","id":"` + prj + `"}')`,
		`INSERT INTO users (id, name, status, doc) VALUES ('` + usr + `', 'alice', 'live', '{"id":"` + usr + `","name":"alice","status":"live"}')`,
		`INSERT INTO connections (id, kind, name, status, doc) VALUES ('` + con + `', 'linear', 'linear', 'live',
			'{"id":"` + con + `","kind":"linear","name":"linear","status":"live"}')`,
		channel(chn3, "c"), channel(chn1, "a"), channel(chn2, "b"),
		account(acc2, "2"), account(acc1, "1"),
		`INSERT INTO channel_members (channel_id, participant_id, joined_seq) VALUES ('` + chn1 + `', '` + ses3 + `', 1)`,
		`INSERT INTO instances (actor_id, doc) VALUES ('` + ses1 + `', '{"actor_id":"` + ses1 + `"}'), ('` + legacy + `', '{"actor_id":"` + legacy + `"}')`,
		`INSERT INTO ended_sessions (actor_id, doc) VALUES ('` + ses2 + `', '{"actor_id":"` + ses2 + `"}')`,
		token(apt2, "h2"), token(apt1, "h1"),
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	s, err := jam.NewPostgresStore(ctx, dsn, nil)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	t.Cleanup(s.Close)
	for id, want := range map[string]string{
		chn1: "chn_aa0001", chn2: "chn_aa0002", chn3: "chn_aa0003",
		acc1: "acc_aa0001", acc2: "acc_aa0002",
		// The grandfathered id sorts first: "j" < "s".
		legacy: "ses_aa0001", ses1: "ses_aa0002", ses2: "ses_aa0003", ses3: "ses_aa0004",
		apt1: "apt_aa0001", apt2: "apt_aa0002",
	} {
		if got, err := s.ShortID(ctx, ident.ID(id)); err != nil || got != want {
			t.Errorf("ShortID(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
	for _, id := range []ident.ID{prj, usr, con} {
		if got, err := s.ShortID(ctx, id); err == nil {
			t.Errorf("ShortID(%s) = %q; want none", id, got)
		}
	}

	p, _ := s.GetProject("acme")
	ch, err := s.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceRoom, Key: "d", Label: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ShortID(ctx, ch.ID); err != nil || got != "chn_aa0004" {
		t.Fatalf("new channel's ShortID = %q, %v; want chn_aa0004", got, err)
	}
	at := time.Now().UTC()
	tok := jam.AppToken{ID: ident.New(ident.AppToken), UserID: usr, Hash: "h3", Label: "VS Code", CreatedAt: at, LastUsedAt: at, ExpiresAt: at.Add(time.Hour)}
	if _, err := s.PutAppToken(tok); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ShortID(ctx, tok.ID); err != nil || got != "apt_aa0003" {
		t.Fatalf("new app token's ShortID = %q, %v; want apt_aa0003", got, err)
	}
}

// TestPostgresShortIDsAcrossStores: two stores on one database (two Jam
// processes) inserting at once never take the same short id: the number
// comes from short_id_seq, in each insert's transaction.
func TestPostgresShortIDsAcrossStores(t *testing.T) {
	ctx := context.Background()
	dsn := freshSchemaDSN(t)
	open := func() *jam.PostgresStore {
		s, err := jam.NewPostgresStore(ctx, dsn, nil)
		if err != nil {
			t.Fatalf("NewPostgresStore: %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}
	a := open()
	// One user per store: each stays under MaxAppTokensPerUser.
	var users []ident.ID
	for _, name := range []string{"alice", "bob"} {
		u, err := a.CreateUser(jam.User{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, u.ID)
	}
	b := open()
	const each = 15
	at := time.Now().UTC()
	var wg sync.WaitGroup
	for i, s := range []*jam.PostgresStore{a, b} {
		for j := range each {
			wg.Go(func() {
				tok := jam.AppToken{ID: ident.New(ident.AppToken), UserID: users[i], Hash: fmt.Sprintf("h-%d-%d", i, j), Label: "x",
					CreatedAt: at, LastUsedAt: at, ExpiresAt: at.Add(time.Hour)}
				if _, err := s.PutAppToken(tok); err != nil {
					t.Errorf("PutAppToken: %v", err)
				}
			})
			wg.Go(func() {
				if err := s.PutInstance(jam.Instance{ActorID: string(ident.New(ident.Session))}); err != nil {
					t.Errorf("PutInstance: %v", err)
				}
			})
		}
	}
	wg.Wait()
	var tokens, sessions int
	if err := a.Pool().QueryRow(ctx, `SELECT count(DISTINCT short_id) FROM app_tokens`).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if err := a.Pool().QueryRow(ctx, `SELECT count(DISTINCT short_id) FROM participants WHERE kind = 'ses'`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if tokens != 2*each || sessions != 2*each {
		t.Fatalf("distinct short ids: %d app tokens, %d sessions; want %d each", tokens, sessions, 2*each)
	}
}
