package adminui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// booksOf fills out's books settings from p, each approver by user name (a
// removed user by id), and the Books page's repo options.
func booksOf(store jam.Store, p jam.Project, out *ProjectDetail) {
	b := p.Books
	out.Importers = append(out.Importers, b.Importers...)
	out.Writers = append(out.Writers, b.Writers...)
	out.Reviewer = b.Reviewer
	for _, id := range b.Approvers {
		n := string(id)
		if u, ok := store.GetUser(id); ok {
			n = u.Name
		}
		out.Approvers = append(out.Approvers, n)
	}
	for book, c := range b.Copies {
		out.Copies[book] = BookCopyRow{Repo: c.Repo, Path: c.Path}
	}
	for _, r := range p.Repos {
		out.RepoNames = append(out.RepoNames, r.Repo)
	}
	slices.Sort(out.RepoNames)
}

// setProjectBooks replaces project's books settings with f, each approver
// a user by name; a name that isn't a user is refused at approvers, along
// with the other fields' problems, and every other rule is the store's
// (jam.ProjectBooks).
func setProjectBooks(store jam.Store, project string, f ProjectBooksSave) error {
	b := jam.ProjectBooks{Importers: f.Importers, Writers: f.Writers, Reviewer: f.Reviewer}
	for book, c := range f.Copies {
		if b.Copies == nil {
			b.Copies = map[string]jam.BookCopy{}
		}
		b.Copies[book] = jam.BookCopy{Repo: c.Repo, Path: c.Path}
	}
	var fe sessionctx.FieldErrors
	for i, n := range f.Approvers {
		n = strings.TrimSpace(n)
		id, ok := store.LookupName(ident.User, n)
		switch {
		case n == "":
			fe = append(fe, sessionctx.FieldError{Field: "approvers", Message: fmt.Sprintf("entry %d is empty", i+1)})
		case !ok:
			fe = append(fe, sessionctx.FieldError{Field: "approvers", Message: n + " is not a user"})
		default:
			b.Approvers = append(b.Approvers, id)
		}
	}
	if len(fe) > 0 {
		var we *jam.WriteError
		if err := store.CheckProjectBooks(project, b); errors.As(err, &we) {
			fe = append(fe, we.Fields...)
		} else if err != nil {
			return err
		}
		return jam.BooksError(fe)
	}
	return store.SetProjectBooks(project, b)
}
