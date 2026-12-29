package jam

import (
	"context"
	"errors"

	"github.com/aethons-tools/cove/internal/books"
)

// SwitchRemaining moves every project still on the marks model onto block
// trees, as Jam starts (books.md, "The block model"). A project with no
// book set is skipped, and one already on trees has its nav entries given
// ids (giveNavIDs) and its map's globs turned into ids (mapGlobsToIDs). A
// conversion that fails is logged and left on marks, read-only; the loop
// goes on. It returns an error only when ctx is done, and logs no project's
// failure that ctx's end caused. Switch takes each project's books lock and
// publishes the books signal itself.
func (s *BooksSwitch) SwitchRemaining(ctx context.Context) error {
	for _, name := range s.Store.ListProjects() {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, ok := s.Store.GetProject(name)
		if !ok {
			continue
		}
		// A cheap unlocked pre-check; Switch rechecks under the lock.
		if model, err := s.Trees.Model(ctx, string(p.ID)); err != nil {
			if !errors.Is(err, books.ErrNotFound) && ctx.Err() == nil {
				s.log().Error("books switch at start: reading the model failed", "project", name, "error", err.Error())
			}
			continue
		} else if model != books.ModelMarks {
			s.navIDs(ctx, name, string(p.ID))
			continue
		}
		rep, err := s.Switch(ctx, name, true)
		switch {
		case err == nil, errors.Is(err, books.ErrModel), errors.Is(err, books.ErrNotFound):
			// Switched, or switched or gone since the pre-check: nothing to say.
		case ctx.Err() != nil:
			// Stopped: SwitchRemaining returns ctx's error.
		case errors.Is(err, ErrSwitchProblems):
			var problems []string
			for _, pr := range rep.Problems {
				if pr.Level == "error" {
					problems = append(problems, pr.Code+" "+pr.Page+": "+pr.Message)
				}
			}
			s.log().Error("books switch at start: the conversion has errors; the project stays on marks", "project", name, "problems", problems)
		default:
			s.log().Error("books switch at start failed; the project stays on marks", "project", name, "error", err.Error())
		}
	}
	return ctx.Err()
}
