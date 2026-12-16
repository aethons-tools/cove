package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

// TestShortIDsAndFullIDs: a verb takes a short id (account link), a table
// shows a thing without a name by its short id and a named thing by its name
// alone, and --full-ids shows full ids instead.
func TestShortIDsAndFullIDs(t *testing.T) {
	store := jam.NewMemStore()
	conn, err := store.CreateConnection(jam.Connection{Kind: "discord", Name: "discord"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertAccount(jam.Account{ConnectionID: conn.ID, ServiceUID: "123"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := store.CreateUser(jam.User{Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	h := jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ts := httptest.NewServer(h)
	defer ts.Close()
	exec := func(want int, argv ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(append(argv, "--admin-url", ts.URL), func(string) string { return "" }, &out, &errb); code != want {
			t.Fatalf("%v: exit=%d, want %d; stderr=%s", argv, code, want, errb.String())
		}
		return out.String()
	}

	exec(0, "account", "link", "ACC_AA0001", "alice")
	if a, _ := store.GetAccount(acc.ID); a.UserID != alice.ID {
		t.Fatalf("account link by short id: account = %+v", a)
	}
	exec(1, "account", "unlink", "acc_aa0002")

	if got, want := exec(0, "account", "list"), "account\tacc_aa0001\tdiscord\tuid=123\tuser=alice\n"; got != want {
		t.Errorf("account list = %q, want %q", got, want)
	}
	if got, want := exec(0, "--full-ids", "account", "list"), "account\t"+string(acc.ID)+"\tdiscord\tuid=123\tuser=alice\n"; got != want {
		t.Errorf("--full-ids account list = %q, want %q", got, want)
	}
	if got, want := exec(0, "user", "list"), "user\talice\n"; got != want {
		t.Errorf("user list = %q, want %q", got, want)
	}
	if got, want := exec(0, "--full-ids", "user", "list"), "user\talice\t"+string(alice.ID)+"\n"; got != want {
		t.Errorf("--full-ids user list = %q, want %q", got, want)
	}
	if got := exec(0, "connection", "list"); strings.Contains(got, string(conn.ID)) {
		t.Errorf("connection list = %q, want no full id", got)
	}

	exec(0, "account", "unlink", "acc_aa0001")
	if a, _ := store.GetAccount(acc.ID); a.UserID != "" {
		t.Fatalf("account unlink by short id: account = %+v", a)
	}
}
