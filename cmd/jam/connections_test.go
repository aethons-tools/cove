package main

import (
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

func TestResolveServeConnection(t *testing.T) {
	demanded := func(n string) bool { return n == "lin-tok" }
	st := jam.NewMemStore()
	if _, err := st.CreateConnection(jam.Connection{Kind: "linear", Name: "linear-acme", CredName: "lin-tok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateConnection(jam.Connection{Kind: "github", Name: "nocred"}); err != nil {
		t.Fatal(err)
	}

	c, cred, err := resolveServeConnection(st, "runtime.requisitioner", "linear", "linear-acme", demanded)
	if err != nil || c.Name != "linear-acme" || cred != "lin-tok" {
		t.Fatalf("by name = %+v %q %v", c, cred, err)
	}
	if _, err := st.CreateConnection(jam.Connection{Kind: "github", Name: "gh-acme", CredName: "lin-tok"}); err != nil {
		t.Fatal(err)
	}
	if c, _, err := resolveServeConnection(st, "runtime.requisitioner", "github", "gh-acme", demanded); err != nil || c.Kind != "github" {
		t.Fatalf("github connection = %+v %v", c, err)
	}
	for name, tc := range map[string]struct{ kind, conn, want string }{
		"linear as github": {"github", "linear-acme", "is a linear connection, want github"},
		"unknown":          {"linear", "nope", "no connection"},
		"wrong kind":       {"gitlab", "linear-acme", "is a linear connection"},
		"no credential":    {"github", "nocred", "no credential"},
	} {
		if _, _, err := resolveServeConnection(st, "runtime.x", tc.kind, tc.conn, demanded); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if err := st.SetConnectionCred(mustConnID(t, st, "nocred"), "undeclared"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveServeConnection(st, "runtime.x", "github", "nocred", demanded); err == nil || !strings.Contains(err.Error(), "not a demanded credential") {
		t.Errorf("undeclared credential: err = %v", err)
	}
}

func mustConnID(t *testing.T, st jam.Store, name string) ident.ID {
	t.Helper()
	id, ok := st.LookupName(ident.Connection, name)
	if !ok {
		t.Fatalf("no connection %q", name)
	}
	return id
}
