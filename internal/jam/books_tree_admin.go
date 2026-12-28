package jam

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/codehost"
)

// WithBooksAdmin mounts the operator routes for the block model (books.md,
// "The block model"), under the /admin/* gate:
//
//	POST /admin/books/{project}/switch         body {"apply": bool} → 200 TreeSwitchReport;
//	                                           409 + the report on ErrSwitchProblems or ErrModel; 404 on ErrNotFound
//	PUT  /admin/books/{project}/books/{folder} body BookPut (the folder is the path's) → 200 TreeBook;
//	                                           409 errNotTreeText on a marks project; 422 on ErrInvalid
//	POST /admin/books/{project}/books/{folder}/publish → 200 {"asset": "<owner/repo> books-export <folder>.json", "pages": n};
//	                                           409 not on trees, not public, no repos: entry, or no publish: connection;
//	                                           404 unknown project or book; 502 GitHub's refusal, its status and message
//	GET  /admin/books/{project}/books/{folder}/export  → 200 PublicBookExport (what publish would send; any book);
//	                                           409 not on trees; 404 unknown
//
// With a nil pub the two publishing routes aren't mounted.
func WithBooksAdmin(store Store, sw *BooksSwitch, set *BookSettings, pub *ManualPublisher) AdminOption {
	log := slog.Default()
	if sw != nil && sw.Log != nil {
		log = sw.Log
	}
	return func(mux *adminMux) {
		if pub != nil {
			mountBooksPublish(mux, store, pub, log)
		}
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
			var raw map[string]json.RawMessage
			var b BookPut
			body, err := io.ReadAll(r.Body)
			if err != nil || json.Unmarshal(body, &raw) != nil || json.Unmarshal(body, &b) != nil {
				http.Error(w, "invalid JSON body", http.StatusBadRequest)
				return
			}
			// internalAreas is gone (books.md, "Pages without paths"): say so,
			// rather than store nothing and answer 200. encoding/json matches
			// names without regard to case, so the check does too.
			for k := range raw {
				if strings.EqualFold(k, "internalAreas") {
					http.Error(w, "internalAreas is gone: mark each team-only page internal: true in its front matter", http.StatusBadRequest)
					return
				}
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
				// Whether a book is published is an operator's alone: each
				// change is logged.
				if b.Public != nil {
					log.Info("admin book visibility", "operator", OperatorID(r), "project", r.PathValue("project"), "folder", b.Folder,
						"public", out.Public)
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

// mountBooksPublish mounts the publish and export routes of WithBooksAdmin.
func mountBooksPublish(mux *adminMux, store Store, pub *ManualPublisher, log *slog.Logger) {
	refuse := func(w http.ResponseWriter, err error) {
		var ge *GitHubError
		var rl *codehost.RateLimitError
		var re *BookRequestError
		switch {
		case errors.Is(err, books.ErrNotFound):
			http.Error(w, "no such book", http.StatusNotFound)
		case errors.As(err, &re):
			http.Error(w, re.Msg, re.Status)
		case errors.Is(err, errNotPublic), errors.Is(err, errNoRepo), errors.Is(err, errNoPublish), errors.Is(err, errRepoConnection):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.As(err, &ge), errors.As(err, &rl):
			http.Error(w, err.Error(), http.StatusBadGateway)
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
	mux.HandleFunc("POST /admin/books/{project}/books/{folder}/publish", func(w http.ResponseWriter, r *http.Request) {
		p, ok := store.GetProject(r.PathValue("project"))
		if !ok {
			http.Error(w, "project not found", http.StatusNotFound)
			return
		}
		folder := r.PathValue("folder")
		asset, n, err := pub.publish(r.Context(), p, folder)
		if err != nil {
			log.Info("admin book publish refused", "operator", OperatorID(r), "project", p.Name, "folder", folder, "error", err.Error())
			refuse(w, err)
			return
		}
		log.Info("admin book publish", "operator", OperatorID(r), "project", p.Name, "folder", folder, "pages", n)
		writeJSON(w, http.StatusOK, map[string]any{"asset": p.Repos[0].Repo + " " + ExportBranch + " " + asset, "pages": n})
	})
	mux.HandleFunc("GET /admin/books/{project}/books/{folder}/export", func(w http.ResponseWriter, r *http.Request) {
		p, ok := store.GetProject(r.PathValue("project"))
		if !ok {
			http.Error(w, "project not found", http.StatusNotFound)
			return
		}
		exp, err := pub.Export(r.Context(), p, r.PathValue("folder"))
		if err != nil {
			refuse(w, err)
			return
		}
		writeJSON(w, http.StatusOK, exp)
	})
}
