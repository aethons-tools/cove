package userui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/jam"
)

// The map editor's routes (the architecture book's status page, "Editing
// the map"): a member reads the project's map as YAML, and an approver
// (books.approvers) saves it through jam.MapSaver, as map_edit does.

func (h *handler) mapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/user/api/projects/{project}/map", h.apiMap)
	mux.HandleFunc("PUT /app/user/api/projects/{project}/map", h.apiMapSave)
}

// apiMap is GET api/projects/{project}/map: ProjectMap, the map as written,
// or, with no map, starterMap at the version a save adds one at.
func (h *handler) apiMap(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	ctx, project := r.Context(), string(proj.ID)
	var out ProjectMap
	err := h.d.Books.View(ctx, project, func(rd books.Reader) error {
		m, err := rd.Map(ctx, project)
		if errors.Is(err, books.ErrNotFound) {
			v, err := rd.MapVersion(ctx, project)
			out = ProjectMap{YAML: starterMap(proj.Name), Version: v}
			return err
		}
		out = ProjectMap{YAML: string(m.YAML), Version: m.Version}
		return err
	})
	if err != nil {
		h.booksFailed(w, proj.Name, "books", err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// starterMap is the map the editor opens on a project with no map: the
// project's name as its title, and one district.
func starterMap(project string) string {
	title, _ := json.Marshal(project) // a JSON string is a YAML one
	return fmt.Sprintf("title: %s\ndistricts:\n  - id: main\n    name: Main\n    at: [0, 0]\n    size: [4, 3]\n", title)
}

// apiMapSave is PUT api/projects/{project}/map: a ProjectMap saved by an
// approver, answered with ProjectMapSaved or a ProjectMapRefusal.
func (h *handler) apiMapSave(w http.ResponseWriter, r *http.Request) {
	var req ProjectMap
	if !decodeJSONMax(w, r, &req, jam.MaxBooksMapBytes) {
		return
	}
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	p, _ := jam.ParticipantFrom(r)
	if !slices.Contains(proj.Books.Approvers, p.UserID) {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("only project %s's approvers (books.approvers) may change its map", proj.Name))
		return
	}
	if h.d.Maps == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable", "saving the map is off on this Jam")
		return
	}
	m, err := h.d.Maps.SaveMap(r.Context(), proj, []byte(req.YAML), req.Version)
	if m.Version > 0 {
		// Stored, even when its Check failed after.
		h.lg.Info("books map changed", "project", proj.Name, "user", p.Name, "version", m.Version)
	}
	if mr, ok := errors.AsType[*jam.MapRefusal](err); ok {
		out := ProjectMapRefusal{Error: mr.Msg, Code: refusalCode(mr.Status), Version: mr.Version, Findings: bookFindings(mr.Findings)}
		if errors.Is(err, books.ErrVersion) {
			out.Stale = true
			out.Error += ": someone saved the map since you opened it"
		}
		h.writeJSON(w, r, mr.Status, out)
		return
	}
	if err != nil {
		h.bookRefused(w, r, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, ProjectMapSaved{Version: m.Version})
}
