package jam

import (
	"fmt"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// RemovePageBasesKind is the condition kind open for each project whose
// remove-page bases MoveRemovePageBases could not move off page paths.
const RemovePageBasesKind = "books.remove-page-bases"

// RemovePageBasesConditions opens books.remove-page-bases:<project> for each
// project err (MoveRemovePageBases' answer) names, and clears every other
// open one: a project that moved, or has nothing left to move, is fine. An
// error that names no project (the projects could not be listed) leaves
// them all as they are.
func RemovePageBasesConditions(t *condition.Tracker, err error) {
	failed := removePageBasesFailures(err)
	if err != nil && len(failed) == 0 {
		return
	}
	open := map[string]bool{}
	for _, f := range failed {
		key := condition.Key(RemovePageBasesKind, f.Project)
		open[key] = true
		t.Raise(condition.Condition{Key: key, Severity: condition.Warning,
			Summary: fmt.Sprintf("books: project %s's remove-page bases could not be moved off page paths", f.Project),
			Detail:  f.Err.Error(),
			Fix:     "fix the cause in Jam's log (books: moving remove-page bases off page paths); Jam tries again at its next start"})
	}
	for _, key := range t.OpenKeys(RemovePageBasesKind) {
		if !open[key] {
			t.Clear(key)
		}
	}
}

// removePageBasesFailures lists the RemovePageBasesErrors err joins.
func removePageBasesFailures(err error) []*RemovePageBasesError {
	if e, ok := err.(*RemovePageBasesError); ok {
		return []*RemovePageBasesError{e}
	}
	var out []*RemovePageBasesError
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, err := range j.Unwrap() {
			out = append(out, removePageBasesFailures(err)...)
		}
	}
	return out
}
