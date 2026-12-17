package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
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

// TestShortIDLookupFailsAfterAChange: when the short-id lookup fails after
// studio raise or account add has succeeded, the command still exits 0 and
// shows the full id, so a script doesn't retry a change that happened; it
// warns on stderr that the lookup failed.
func TestShortIDLookupFailsAfterAChange(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/admin/coves":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(jam.CoveRaiseResult{ID: "ses_1", Label: "w1", Phase: "live"})
		case "/admin/accounts":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(jam.Account{ID: "acc_1", ConnectionID: "con_1", ServiceUID: "456"})
		default:
			// A proxy's error page: lines and an escape code.
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "<html>\n\x1b[31mBad Gateway\x1b[0m\n</html>\n")
		}
	}))
	defer ts.Close()
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"studio", "raise", "--id", "w1", "--role", "guest"}, "raised w1 as session ses_1 (phase=live)\n"},
		{[]string{"account", "add", "--connection", "discord", "--uid", "456"}, "account\tacc_1\t"},
	} {
		var out, errb bytes.Buffer
		if code := run(append(tc.argv, "--admin-url", ts.URL), func(string) string { return "" }, &out, &errb); code != 0 {
			t.Fatalf("%v: exit=%d, want 0; stderr=%s", tc.argv, code, errb.String())
		}
		if !strings.HasPrefix(out.String(), tc.want) {
			t.Errorf("%v = %q, want prefix %q", tc.argv, out.String(), tc.want)
		}
		if got := errb.String(); !strings.HasPrefix(got, "jam: warning: cannot look up the short id") || strings.Count(got, "\n") != 1 || strings.Contains(got, "\x1b") {
			t.Errorf("%v stderr = %q, want a one-line warning, escaped", tc.argv, got)
		}
	}
}
