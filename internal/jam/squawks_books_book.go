package jam

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
)

// MaxBooksBookBytes caps book_put's body: a book's settings are a few KiB.
const MaxBooksBookBytes = 1 << 20

// BooksBook serves POST /squawks/books/book: book_put, a writer session's
// change to one of its project's books on the block model. It sets a book's
// name, title, label and nav; whether a book is public, and its internal
// areas, are an operator's (PUT /admin/books/{project}/books/{folder}).
type BooksBook struct {
	Store    Store
	Trees    books.TreeReader
	Settings *BookSettings
}

// Handle serves POST /squawks/books/book for inst's session.
func (b *BooksBook) Handle(w http.ResponseWriter, r *http.Request, inst Instance) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	refuse := func(code int, format string, args ...any) {
		writeJSON(w, code, BookRequestRefusal{Error: fmt.Sprintf(format, args...)})
	}
	p, ok := b.Store.GetProject(orDefaultProject(inst.Project))
	if !ok || p.Status == StatusRemoved {
		refuse(http.StatusForbidden, "no project %q", inst.Project)
		return
	}
	if !slices.Contains(p.Books.Writers, inst.Role) {
		refuse(http.StatusForbidden, "role %s may not change project %s's books: its books.writers doesn't list it", inst.Role, p.Name)
		return
	}
	model, err := b.Trees.Model(r.Context(), string(p.ID))
	switch {
	case errors.Is(err, books.ErrNotFound):
		refuse(http.StatusConflict, "this project has no books in Jam yet: an operator starts them with jam books put-book")
		return
	case err != nil:
		WriteBookRequestError(w, err)
		return
	case model != books.ModelTree:
		refuse(http.StatusConflict, "%s", errNotTreeText)
		return
	}
	var keys map[string]json.RawMessage
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBooksBookBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			refuse(http.StatusRequestEntityTooLarge, "the body is over %d MiB", MaxBooksBookBytes>>20)
			return
		}
		refuse(http.StatusBadRequest, "invalid book: %v", err)
		return
	}
	var put BookPut
	if err := json.Unmarshal(body, &keys); err != nil {
		refuse(http.StatusBadRequest, "invalid book: %v", err)
		return
	}
	// encoding/json matches field names without regard to case, so the check does too.
	for k := range keys {
		if strings.EqualFold(k, "public") || strings.EqualFold(k, "internalAreas") {
			refuse(http.StatusForbidden, "only an operator may change a book's public or internalAreas: jam books put-book")
			return
		}
	}
	if err := json.Unmarshal(body, &put); err != nil {
		refuse(http.StatusBadRequest, "invalid book: %v", err)
		return
	}
	put.Public, put.InternalAreas = nil, nil
	out, err := b.Settings.Put(r.Context(), p, put)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, books.ErrModel):
		refuse(http.StatusConflict, "%s", errNotTreeText)
	case errors.Is(err, books.ErrInvalid):
		refuse(http.StatusUnprocessableEntity, "%v", err)
	case errors.Is(err, errLockWait):
		refuse(http.StatusServiceUnavailable, "stopped %v", err)
	default:
		WriteBookRequestError(w, err)
	}
}
