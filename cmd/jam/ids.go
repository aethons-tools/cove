package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/aethons-tools/cove/internal/cli"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/adminclient"
	"github.com/aethons-tools/cove/internal/textesc"
)

// Ids on the command line (metafore/books/architecture/usage/jam/ids.md): an
// argument or flag that takes an id takes a short id too, which Jam resolves;
// a table shows a thing by its name or short id, or by its full id under
// --full-ids.

// resolveIDArg is s as a full id when it is a short id, such as
// "acc_aa0042", resolved through c; anything else, a name or a full id, is
// returned as it is.
func resolveIDArg(c *adminclient.Client, s string) (string, error) {
	if !ident.IsShort(s) {
		return s, nil
	}
	v, err := c.ResolveID(s)
	if err != nil {
		return "", err
	}
	return string(v.ID), nil
}

// idShower shows the ids in a table: a thing's short id, or its full id when
// it has none or under --full-ids.
type idShower struct {
	full  bool
	short map[ident.ID]string
}

// newIDShower looks up the short ids of ids through c, unless g asks for full
// ids. A Jam that has no short ids yet (404) shows full ids; on any other
// error it returns the error and a shower of full ids.
func newIDShower(c *adminclient.Client, g cli.Globals, ids ...string) (idShower, error) {
	s := idShower{full: g.FullIDs}
	if s.full || len(ids) == 0 {
		return s, nil
	}
	want := make([]ident.ID, len(ids))
	for i, id := range ids {
		want[i] = ident.ID(id)
	}
	short, err := c.ShortIDs(want)
	if errors.Is(err, adminclient.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.short = short
	return s, nil
}

// newIDShowerAfterChange is newIDShower for a change that has succeeded: a
// failed lookup warns on stderr and shows full ids, so the command still
// exits 0 and a script doesn't retry a change that happened.
func newIDShowerAfterChange(c *adminclient.Client, g cli.Globals, stderr io.Writer, ids ...string) idShower {
	s, err := newIDShower(c, g, ids...)
	if err != nil {
		fmt.Fprintln(stderr, "jam: warning: cannot look up the short id, so this shows the full id:", textesc.Escape(err.Error(), false))
	}
	return s
}

// id is id as the table shows it: its short id, or the full id.
func (s idShower) id(id string) string {
	if v, ok := s.short[ident.ID(id)]; ok && !s.full {
		return v
	}
	return id
}

// named is the id column of a thing the table shows by its name: a tab and
// the full id under --full-ids, else nothing.
func (s idShower) named(id string) string {
	if s.full {
		return "\t" + id
	}
	return ""
}
