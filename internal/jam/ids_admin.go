package jam

import (
	"errors"
	"net/http"

	"github.com/aethons-tools/cove/internal/ident"
)

// Ids in the admin plane (metafore/books/architecture/usage/jam/ids.md): the
// `jam` command resolves a short id it is given, and looks up the short ids of
// the things its tables show. Only the store's kinds: the command shows no
// attachment or whiteboard.

// IDView is a thing's full id and, when it has one, its short id.
type IDView struct {
	ID      ident.ID `json:"id"`
	ShortID string   `json:"short_id,omitempty"`
}

// ShortIDsBody asks for the short ids of IDs.
type ShortIDsBody struct {
	IDs []ident.ID `json:"ids"`
}

// ShortIDsResult maps each asked-for id that has a short id to it; an id with
// none is left out.
type ShortIDsResult struct {
	ShortIDs map[ident.ID]string `json:"short_ids"`
}

// registerIDs mounts GET /admin/ids/{id}, which resolves a full id or a short
// id (Store.ResolveID), and POST /admin/ids/short, which looks up many ids'
// short ids at once.
func registerIDs(mux *http.ServeMux, store Store) {
	mux.HandleFunc("GET /admin/ids/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := store.ResolveID(r.Context(), r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), WriteStatus(err, http.StatusInternalServerError))
			return
		}
		v := IDView{ID: id}
		if v.ShortID, err = shortIDOrNone(r, store, id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /admin/ids/short", func(w http.ResponseWriter, r *http.Request) {
		var b ShortIDsBody
		if !decode(w, r, &b) {
			return
		}
		out := ShortIDsResult{ShortIDs: map[ident.ID]string{}}
		for _, id := range b.IDs {
			s, err := shortIDOrNone(r, store, id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if s != "" {
				out.ShortIDs[id] = s
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
}

// shortIDOrNone is id's short id, or "" when it has none.
func shortIDOrNone(r *http.Request, store Store, id ident.ID) (string, error) {
	s, err := store.ShortID(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	return s, err
}
