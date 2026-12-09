package jam

import (
	"net/http"
	"slices"
)

// AssistantSpecRow is one row of GET /admin/assistant-specs: the spec and the
// model-specs that name it, sorted.
type AssistantSpecRow struct {
	AssistantSpec
	UsedBy []string `json:"used_by"`
}

// AssistantSpecRows lists every assistant spec (sorted by name) with the
// model-specs naming each.
func AssistantSpecRows(store Store) []AssistantSpecRow {
	specs := store.ListModelSpecs() // sorted by name
	out := []AssistantSpecRow{}
	for _, a := range store.ListAssistantSpecs() {
		row := AssistantSpecRow{AssistantSpec: a, UsedBy: []string{}}
		for _, m := range specs {
			if m.Assistant == a.Name {
				row.UsedBy = append(row.UsedBy, m.Name)
			}
		}
		slices.Sort(row.UsedBy)
		out = append(out, row)
	}
	return out
}

// WithAssistantSpecs mounts the assistant-spec admin API (under the /admin/*
// operator gate, like every AdminOption route):
//
//	GET    /admin/assistant-specs         list (sorted by name), with used_by
//	GET    /admin/assistant-specs/{name}  show (404 if absent)
//
// Assistant specs change only in git.
func WithAssistantSpecs(store Store) AdminOption {
	return func(mux *adminMux) {
		mux.HandleFunc("GET /admin/assistant-specs", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, AssistantSpecRows(store))
		})
		mux.HandleFunc("GET /admin/assistant-specs/{name}", func(w http.ResponseWriter, r *http.Request) {
			a, ok := store.GetAssistantSpec(r.PathValue("name"))
			if !ok {
				http.Error(w, "assistant spec not found", http.StatusNotFound)
				return
			}
			writeJSON(w, http.StatusOK, a)
		})
	}
}
