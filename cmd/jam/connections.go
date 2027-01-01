package main

import (
	"fmt"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// resolveServeConnection resolves the connection named name that serve uses
// for a service of kind (field names the use in errors, e.g. "pull-requests
// connection acme"), and the demanded credential it authenticates with.
// Fails closed: an unknown connection, another kind, or a credential serve
// doesn't demand is an error. demanded is serve's full demand set
// (serveConfig.demandSet).
func resolveServeConnection(st jam.Store, field, kind, name string, demanded func(string) bool) (jam.Connection, string, error) {
	id, ok := st.LookupName(ident.Connection, name)
	if !ok {
		return jam.Connection{}, "", fmt.Errorf("%s.connection: no connection %q (add it to the config repo: connections/%s.yml)", field, name, name)
	}
	c, _ := st.GetConnection(id)
	if c.Kind != kind {
		return jam.Connection{}, "", fmt.Errorf("%s.connection: %q is a %s connection, want %s", field, name, c.Kind, kind)
	}
	if c.CredName == "" {
		return jam.Connection{}, "", fmt.Errorf("%s.connection: %q has no credential (set its cred in the config repo: connections/%s.yml)", field, name, name)
	}
	if !demanded(c.CredName) {
		return jam.Connection{}, "", fmt.Errorf("%s.connection: %q's credential %q is not a demanded credential", field, name, c.CredName)
	}
	return c, c.CredName, nil
}
