package jam

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/aethons-tools/cove/internal/books"
)

// WithBooksAdmin mounts the operator routes for the block model (books.md,
// "The block model"), under the /admin/* gate:
//
//	POST /admin/books/{project}/switch         body {"apply": bool} → 200 TreeSwitchReport;
//	                                           409 + the report on ErrSwitchProblems or ErrModel; 404 on ErrNotFound
//	PUT  /admin/books/{project}/books/{folder} body BookPut (the folder is the path's) → 200 TreeBook;
//	                                           409 errNotTreeText on a marks project; 422 on ErrInvalid
func WithBooksAdmin(store Store, sw *BooksSwitch, set *BookSettings) AdminOption {
	log := slog.Default()
	if sw != nil && sw.Log != nil {
		log = sw.Log
	}
	return func(mux *adminMux) {
		mux.HandleFunc("POST /admin/books/{project}/switch", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Apply bool `json:"apply"`
			}
			if !decode(w, r, &body) {
				return
			}
			project := r.PathValue("project")
			rep, err := sw.Switch(r.Context(), project, body.Apply)
			switch {
			case err == nil:
				log.Info("admin books switch", "operator", OperatorID(r), "project", project, "apply", body.Apply, "switched", rep.Switched)
				writeJSON(w, http.StatusOK, rep)
			case errors.Is(err, books.ErrNotFound):
				http.Error(w, err.Error(), http.StatusNotFound)
			case errors.Is(err, ErrSwitchProblems), errors.Is(err, books.ErrModel):
				rep.Project = project
				writeJSON(w, http.StatusConflict, rep)
			default:
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		})
		mux.HandleFunc("PUT /admin/books/{project}/books/{folder}", func(w http.ResponseWriter, r *http.Request) {
			var b BookPut
			if !decode(w, r, &b) {
				return
			}
			b.Folder = r.PathValue("folder")
			p, ok := store.GetProject(r.PathValue("project"))
			if !ok {
				http.Error(w, "project not found", http.StatusNotFound)
				return
			}
			out, err := set.Put(r.Context(), p, b)
			switch {
			case err == nil:
				log.Info("admin book put", "operator", OperatorID(r), "project", r.PathValue("project"), "folder", b.Folder)
				// Whether a book is published, and its team-only areas, are an
				// operator's alone: each change of either is logged.
				if b.Public != nil || b.InternalAreas != nil {
					log.Info("admin book visibility", "operator", OperatorID(r), "project", r.PathValue("project"), "folder", b.Folder,
						"public", out.Public, "internalAreas", out.InternalAreas)
				}
				writeJSON(w, http.StatusOK, out)
			case errors.Is(err, books.ErrModel):
				http.Error(w, errNotTreeText, http.StatusConflict)
			case errors.Is(err, books.ErrInvalid):
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			default:
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		})
	}
}
