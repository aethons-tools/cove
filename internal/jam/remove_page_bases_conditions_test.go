package jam

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// A project whose move fails opens books.remove-page-bases:<project>, naming
// it, at each failing start; a start where it moves clears it, and an error
// that names no project leaves the open ones as they are.
func TestRemovePageBasesConditions(t *testing.T) {
	tr := condition.New(condition.Options{})
	a, b := condition.Key(RemovePageBasesKind, "prj_a"), condition.Key(RemovePageBasesKind, "prj_b")
	failed := func(projects ...string) error {
		var errs []error
		for _, p := range projects {
			errs = append(errs, &RemovePageBasesError{Project: p, Err: errors.New("tree: bad edits")})
		}
		return errors.Join(errs...)
	}

	RemovePageBasesConditions(tr, failed("prj_a", "prj_b"))
	c, ok := tr.Get(a)
	if !ok || c.Severity != condition.Warning || !strings.Contains(c.Summary, "prj_a") || c.Detail != "tree: bad edits" {
		t.Fatalf("after a failing move: %+v, open %v; want a warning naming prj_a", c, ok)
	}
	if !tr.IsOpen(b) {
		t.Fatalf("prj_b's condition is not open")
	}

	RemovePageBasesConditions(tr, errors.New("pgstore: books: projects to move remove-page bases in: down"))
	if !tr.IsOpen(a) || !tr.IsOpen(b) {
		t.Fatalf("an error naming no project cleared conditions: %v", tr.OpenKeys(RemovePageBasesKind))
	}

	RemovePageBasesConditions(tr, failed("prj_b"))
	if tr.IsOpen(a) || !tr.IsOpen(b) {
		t.Fatalf("after prj_a moved: open %v; want only prj_b", tr.OpenKeys(RemovePageBasesKind))
	}

	RemovePageBasesConditions(tr, nil)
	if open := tr.OpenKeys(RemovePageBasesKind); len(open) != 0 {
		t.Fatalf("after a move that succeeded: open %v; want none", open)
	}
}

// removePageBasesFailures finds each project in an error built as
// MoveRemovePageBases builds it: the joined RemovePageBasesErrors, each over
// the store's wrapped failure, for one failing project or several.
func TestRemovePageBasesFailures(t *testing.T) {
	built := func(projects ...string) error {
		var errs []error
		for _, p := range projects {
			err := fmt.Errorf("pgstore: books: %s: %w", "move remove-page bases", errors.New("tree: bad edits"))
			errs = append(errs, &RemovePageBasesError{Project: p, Err: err})
		}
		return errors.Join(errs...)
	}
	for _, want := range [][]string{{"prj_a"}, {"prj_a", "prj_b"}} {
		var got []string
		for _, f := range removePageBasesFailures(built(want...)) {
			got = append(got, f.Project)
		}
		if !slices.Equal(got, want) {
			t.Errorf("removePageBasesFailures = %v; want %v", got, want)
		}
	}
	if got := removePageBasesFailures(nil); len(got) != 0 {
		t.Errorf("removePageBasesFailures(nil) = %v; want none", got)
	}
}
