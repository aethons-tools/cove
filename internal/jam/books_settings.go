package jam

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// A project's books settings (ProjectBooks) are checked in two steps:
// normalize*, their syntax, the same for project.yml and the console; and
// booksProblems, against the project's roles and members. Each problem is at
// its field in the admin API's wire names: writers, reviewer, approvers.

// copyBooks is a deep copy of b.
func copyBooks(b ProjectBooks) ProjectBooks {
	b.Writers = slices.Clone(b.Writers)
	b.Approvers = slices.Clone(b.Approvers)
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

// normalizeBooks checks b's syntax (normalizeBookNames) and returns it
// trimmed. An approver listed twice is
// named by nameOf.
func normalizeBooks(b ProjectBooks, nameOf func(ident.ID) string) (ProjectBooks, sessionctx.FieldErrors) {
	var fe sessionctx.FieldErrors
	out := ProjectBooks{
		Writers:  normalizeBookNames("writers", b.Writers, &fe),
		Reviewer: strings.TrimSpace(b.Reviewer),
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
// writer, and the reviewer, a role of p; each approver a member of p. Caller
// holds mu.
func (m *memState) booksProblems(p Project, b ProjectBooks) sessionctx.FieldErrors {
	var fe sessionctx.FieldErrors
	role := func(field, r string) {
		if _, ok := m.roles[p.ID][r]; !ok {
			addBooksProblem(&fe, field, "%s is not a role of project %s", r, p.Name)
		}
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

// CheckProjectBooks implements RegistryStore.
func (m *memState) CheckProjectBooks(project string, b ProjectBooks) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, err := m.prepareSetProjectBooks(project, b)
	return err
}

// prepareSetProjectBooks validates SetProjectBooks: the project (a live
// one) and b (normalizeBooks and booksProblems, every problem in one
// error). It returns the project to write. Caller holds mu.
func (m *memState) prepareSetProjectBooks(project string, b ProjectBooks) (Project, error) {
	p, ok := m.resolveProject(project)
	if !ok || p.Status == StatusRemoved {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	b, fe := normalizeBooks(b, m.approverName)
	fe = append(fe, m.booksProblems(p, b)...)
	if err := BooksError(fe); err != nil {
		return Project{}, err
	}
	p = copyProject(p)
	p.Books = b
	return p, nil
}
