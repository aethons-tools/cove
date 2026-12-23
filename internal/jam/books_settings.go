package jam

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// A project's books settings (ProjectBooks) are checked in two steps:
// normalize*, their syntax, the same for project.yml and the console; and
// booksProblems, against the project's roles, members and repos. Each
// problem is at its field in the admin API's wire names: importers, writers,
// reviewer, approvers, copies.<book>, copies.<book>.repo, copies.<book>.path.

// copyBooks is a deep copy of b.
func copyBooks(b ProjectBooks) ProjectBooks {
	b.Importers = slices.Clone(b.Importers)
	b.Writers = slices.Clone(b.Writers)
	b.Approvers = slices.Clone(b.Approvers)
	b.Copies = maps.Clone(b.Copies)
	return b
}

// BooksError is a 400 refusing the books settings for every problem in fe,
// each "books.<field>: <message>"; nil when fe is empty.
func BooksError(fe sessionctx.FieldErrors) error {
	if len(fe) == 0 {
		return nil
	}
	msgs := make([]string, len(fe))
	for i, e := range fe {
		msgs[i] = "books." + e.Field + ": " + e.Message
	}
	return &WriteError{Status: http.StatusBadRequest, Msg: strings.Join(msgs, "; "), Fields: fe}
}

func addBooksProblem(fe *sessionctx.FieldErrors, field, format string, a ...any) {
	*fe = append(*fe, sessionctx.FieldError{Field: field, Message: fmt.Sprintf(format, a...)})
}

// normalizeBookNames trims field's names (roles or users): each non-empty
// and listed once. An empty list comes back nil.
func normalizeBookNames(field string, names []string, fe *sessionctx.FieldErrors) []string {
	var out []string
	for i, n := range names {
		n = strings.TrimSpace(n)
		switch {
		case n == "":
			addBooksProblem(fe, field, "entry %d is empty", i+1)
		case slices.Contains(out, n):
			addBooksProblem(fe, field, "lists %s twice", n)
		default:
			out = append(out, n)
		}
	}
	return out
}

// normalizeBookCopies trims copies: each keyed by a book's folder, one clean
// folder name, with a repo, owner/name, and a path, a clean relative folder
// in it. An empty map comes back nil. That the repo is one of the project's
// is booksProblems' check.
func normalizeBookCopies(copies map[string]BookCopy, fe *sessionctx.FieldErrors) map[string]BookCopy {
	var out map[string]BookCopy
	for _, k := range slices.Sorted(maps.Keys(copies)) {
		book, c := strings.TrimSpace(k), copies[k]
		c.Repo, c.Path = strings.TrimSpace(c.Repo), strings.TrimSpace(c.Path)
		f := "copies." + book
		if _, dup := out[book]; dup {
			addBooksProblem(fe, f, "lists book %s twice", book)
			continue
		}
		if !books.CleanName(book) {
			addBooksProblem(fe, f, "%q is not a book's folder name", book)
			continue
		}
		if err := ticketkey.ValidRepo(c.Repo); err != nil {
			addBooksProblem(fe, f+".repo", "%v", err)
		}
		if !books.CleanPath(c.Path) {
			addBooksProblem(fe, f+".path", "%q is not a clean relative path", c.Path)
		}
		if out == nil {
			out = map[string]BookCopy{}
		}
		out[book] = c
	}
	return out
}

// normalizeBooks checks b's syntax (normalizeBookNames,
// normalizeBookCopies) and returns it trimmed. An approver listed twice is
// named by nameOf.
func normalizeBooks(b ProjectBooks, nameOf func(ident.ID) string) (ProjectBooks, sessionctx.FieldErrors) {
	var fe sessionctx.FieldErrors
	out := ProjectBooks{
		Importers: normalizeBookNames("importers", b.Importers, &fe),
		Writers:   normalizeBookNames("writers", b.Writers, &fe),
		Reviewer:  strings.TrimSpace(b.Reviewer),
		Copies:    normalizeBookCopies(b.Copies, &fe),
	}
	for _, id := range b.Approvers {
		if slices.Contains(out.Approvers, id) {
			addBooksProblem(&fe, "approvers", "lists %s twice", nameOf(id))
			continue
		}
		out.Approvers = append(out.Approvers, id)
	}
	return out, fe
}

// booksProblems checks normalized settings b against project p: each
// importer and writer, and the reviewer, a role of p; each approver a member
// of p; each copy's repo one of p's repos, and no two copies in one repo's
// folder. Caller holds mu.
func (m *memState) booksProblems(p Project, b ProjectBooks) sessionctx.FieldErrors {
	var fe sessionctx.FieldErrors
	role := func(field, r string) {
		if _, ok := m.roles[p.ID][r]; !ok {
			addBooksProblem(&fe, field, "%s is not a role of project %s", r, p.Name)
		}
	}
	for _, r := range b.Importers {
		role("importers", r)
	}
	for _, r := range b.Writers {
		role("writers", r)
	}
	if b.Reviewer != "" {
		role("reviewer", b.Reviewer)
	}
	for _, id := range b.Approvers {
		if _, ok := m.members[p.ID][id]; !ok {
			addBooksProblem(&fe, "approvers", "%s is not a member of project %s", m.approverName(id), p.Name)
		}
	}
	type place struct{ repo, path string }
	at := map[place]string{} // the first book at each repo's folder
	for _, book := range slices.Sorted(maps.Keys(b.Copies)) {
		c := b.Copies[book]
		repo, ok := projectRepo(p, c.Repo)
		if !ok {
			addBooksProblem(&fe, "copies."+book+".repo", "%s is not one of project %s's repos", c.Repo, p.Name)
			continue
		}
		k := place{repo, c.Path}
		if other, dup := at[k]; dup {
			addBooksProblem(&fe, "copies."+book+".path", "%s in %s is book %s's copy too", c.Path, repo, other)
			continue
		}
		at[k] = book
	}
	return fe
}

// approverName is an approver's user name, or its id when it isn't a user.
// Caller holds mu.
func (m *memState) approverName(id ident.ID) string {
	if n, ok := m.userNameOf(id); ok {
		return n
	}
	return string(id)
}

// projectRepo is p's own spelling of repo, matched ignoring case.
func projectRepo(p Project, repo string) (string, bool) {
	i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, repo) })
	if i < 0 {
		return "", false
	}
	return p.Repos[i].Repo, true
}

// CheckProjectBooks implements RegistryStore.
func (m *memState) CheckProjectBooks(project string, b ProjectBooks) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, err := m.prepareSetProjectBooks(project, b)
	return err
}

// prepareSetProjectBooks validates SetProjectBooks: the project (a live
// one) and b (normalizeBooks and booksProblems, every problem in one
// error). It returns the project
// to write, each copy's repo spelled as the project spells it. Caller
// holds mu.
func (m *memState) prepareSetProjectBooks(project string, b ProjectBooks) (Project, error) {
	p, ok := m.resolveProject(project)
	if !ok || p.Status == StatusRemoved {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	b, fe := normalizeBooks(b, m.approverName)
	// Every problem at once: booksProblems' too, but none at a copy's field
	// the syntax check already faulted.
	bad := map[string]bool{}
	for _, e := range fe {
		bad[e.Field] = true
	}
	for _, e := range m.booksProblems(p, b) {
		if !strings.HasPrefix(e.Field, "copies.") || !bad[e.Field] {
			fe = append(fe, e)
		}
	}
	if err := BooksError(fe); err != nil {
		return Project{}, err
	}
	for book, c := range b.Copies {
		c.Repo, _ = projectRepo(p, c.Repo)
		b.Copies[book] = c
	}
	p = copyProject(p)
	p.Books = b
	return p, nil
}
