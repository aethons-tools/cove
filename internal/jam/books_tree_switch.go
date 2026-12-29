package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
)

// BooksSwitch moves a project's books from marks onto block trees, once
// (books.md, "The block model").
type BooksSwitch struct {
	Store Store
	Books books.Store
	Trees books.TreeStore
	Locks *BooksLocks
	Bus   signal.Bus
	Log   *slog.Logger
}

// TreeSwitchReport is what a switch, or its dry run, found.
type TreeSwitchReport struct {
	Project  string         `json:"project"`
	Switched bool           `json:"switched"`
	Pages    int            `json:"pages"`
	Requests int            `json:"requests"` // open requests converted
	Edits    int            `json:"edits"`
	Problems []tree.Problem `json:"problems"`
}

// ErrSwitchProblems is a switch refused for the conversion's error problems.
var ErrSwitchProblems = errors.New("the conversion has errors: the project stays on marks")

func (s *BooksSwitch) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Switch converts project (a name) under its books lock and, when apply is
// set and the conversion has no error problems, stores it. An unknown
// project, or one with no books, is books.ErrNotFound; one already on the
// block model is books.ErrModel; a conversion with errors is
// ErrSwitchProblems, with the report; so is a set the store refuses as
// invalid (ValidateTree's failure is one of the report's error problems).
func (s *BooksSwitch) Switch(ctx context.Context, project string, apply bool) (TreeSwitchReport, error) {
	p, ok := s.Store.GetProject(project)
	if !ok {
		return TreeSwitchReport{}, fmt.Errorf("%w: project %q", books.ErrNotFound, project)
	}
	id := string(p.ID)
	rep := TreeSwitchReport{Project: project}
	unlock, err := s.Locks.Lock(ctx, id)
	if err != nil {
		return rep, err
	}
	defer unlock()

	if model, err := s.Trees.Model(ctx, id); err != nil {
		return rep, err
	} else if model == books.ModelTree {
		return rep, books.ErrModel
	}
	set, err := books.StoredSetAll(ctx, s.Books, id)
	if err != nil {
		return rep, err
	}
	// A marks project holds no tree ids, so the counter starts at zero;
	// SwitchToTree sets the project's next id past the result's.
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	// The store refuses what ValidateTree refuses: the dry run reports it.
	if err := books.ValidateTree(ts.Books, ts.Pages, ts.Files, ts.Requests); err != nil {
		problems = append(problems, tree.Problem{Level: "error", Code: "invalid-tree", Message: err.Error()})
	}
	rep.Problems = problems
	rep.Pages = len(ts.Pages)
	var findings []books.Finding
	states := map[string]status.Request{}
	for _, r := range ts.Requests {
		if r.State.Open() {
			rep.Requests++
		}
		rep.Edits += len(r.Edits)
		findings = append(findings, r.Findings...)
		if r.Check != nil {
			states[r.ID] = *r.Check
		}
	}
	if !apply {
		return rep, nil
	}
	for _, pr := range problems {
		if pr.Level == "error" {
			return rep, ErrSwitchProblems
		}
	}
	if err := s.Trees.SwitchToTree(ctx, id, ts.Books, ts.Pages, ts.Files, ts.Requests, ts.Aliases); err != nil {
		if errors.Is(err, books.ErrInvalid) || errors.Is(err, books.ErrExists) {
			rep.Problems = append(rep.Problems, tree.Problem{Level: "error", Code: "invalid-tree", Message: err.Error()})
			return rep, fmt.Errorf("%w: %w", ErrSwitchProblems, err)
		}
		return rep, err
	}
	rep.Switched = true
	// The switch has landed: a signal now mustn't leave the project with
	// no stored Check.
	post := context.WithoutCancel(ctx)
	if _, err := giveNavIDs(post, s.Trees, id); err != nil {
		s.log().Error("books switch: giving nav entries ids failed; the next start gives them", "project", project, "error", err.Error())
	}
	if err := s.Trees.SetTreeCheck(post, id, findings, states); err != nil {
		s.log().Error("books switch: storing Check failed", "project", project, "error", err.Error())
	}
	if _, err := mapGlobsToIDs(ctx, s.Trees, s.Books, id); err != nil && ctx.Err() == nil {
		s.log().Error("books switch: turning the map's globs into ids failed; the next start does", "project", project, "error", err.Error())
	}
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: id}})
	}
	s.log().Info("books switched to the block model", "project", project, "pages", rep.Pages, "requests", rep.Requests, "edits", rep.Edits)
	return rep, nil
}
