package adminui

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// The assistant-specs JSON API: Config › Assistant Specs, through the one
// validator (jam.ValidateAssistantSpec) and the store. Its writes are branch
// writes (branchPaths), like every config object's.

// assistantChoices are the form's selects: the credential names but the
// pool's (current, the stored principal, is kept even if no longer offered,
// so an edit never silently switches it; the validator refuses a bad one).
func (u specUI) assistantChoices(ctx context.Context, current string) AssistantSpecChoices {
	out := AssistantSpecChoices{Principals: []string{}, Providers: assistantspec.Providers()}
	for _, c := range u.credNames(ctx) {
		if c != u.poolCred && c != jam.PoolPrincipal {
			out.Principals = append(out.Principals, c)
		}
	}
	if current != "" && !slices.Contains(out.Principals, current) {
		out.Principals = append(out.Principals, current)
	}
	return out
}

// dutiesOf names a's duties that are on, in the manual's order.
func dutiesOf(d jam.AssistantDuties) []string {
	out := []string{}
	for _, x := range []struct {
		on   bool
		name string
	}{{d.Triage, assistantspec.DutyTriage}, {d.Focus, assistantspec.DutyFocus}, {d.Links, assistantspec.DutyLinks}} {
		if x.on {
			out = append(out, x.name)
		}
	}
	return out
}

func assistantFieldsOf(a jam.AssistantSpec) AssistantSpecFields {
	var env []string
	for _, k := range slices.Sorted(maps.Keys(a.ProviderEnv)) {
		env = append(env, k+"="+a.ProviderEnv[k])
	}
	return AssistantSpecFields{ModelID: a.Model.ID, Principal: a.Principal.Credential, Provider: a.Provider, ProviderEnv: strings.Join(env, "\n"),
		Triage: a.Duties.Triage, Focus: a.Duties.Focus, Links: a.Duties.Links,
		TriageTimeout: a.Timeouts.Triage, FocusTimeout: a.Timeouts.Focus, LinksTimeout: a.Timeouts.Links, Note: a.Note}
}

// assistantOf reads an assistant spec named name from its form fields. It
// only parses; jam.ValidateAssistantSpec owns the rules.
func assistantOf(f AssistantSpecFields, name string) (jam.AssistantSpec, error) {
	env, err := parseProviderEnv(f.ProviderEnv)
	if err != nil {
		return jam.AssistantSpec{}, err
	}
	return jam.AssistantSpec{
		Name:        name,
		Model:       assistantspec.Model{ID: strings.TrimSpace(f.ModelID)},
		Principal:   jam.AssistantPrincipal{Credential: strings.TrimSpace(f.Principal)},
		Provider:    strings.TrimSpace(f.Provider),
		ProviderEnv: env,
		Duties:      jam.AssistantDuties{Triage: f.Triage, Focus: f.Focus, Links: f.Links},
		Timeouts: assistantspec.Timeouts{Triage: strings.TrimSpace(f.TriageTimeout), Focus: strings.TrimSpace(f.FocusTimeout),
			Links: strings.TrimSpace(f.LinksTimeout)},
		Note: strings.TrimSpace(f.Note),
	}, nil
}

func assistantDetailOf(ctx context.Context, u specUI, a jam.AssistantSpec) AssistantSpecDetail {
	out := AssistantSpecDetail{Name: a.Name, Fields: assistantFieldsOf(a), Choices: u.assistantChoices(ctx, a.Principal.Credential),
		Duties: dutiesOf(a.Duties), ProviderEnvKeys: slices.Sorted(maps.Keys(a.ProviderEnv)), UsedBy: []string{}}
	if out.ProviderEnvKeys == nil {
		out.ProviderEnvKeys = []string{}
	}
	for _, m := range u.store.ListModelSpecs() { // sorted by name
		if m.Assistant == a.Name {
			out.UsedBy = append(out.UsedBy, m.Name)
		}
	}
	return out
}

func apiAssistantSpecs(api *http.ServeMux, u specUI, log *slog.Logger) {
	store := u.store
	validate := func(a jam.AssistantSpec) error { return jam.ValidateAssistantSpec(a, u.credExists, u.poolCred) }
	api.HandleFunc("GET "+apiPrefix+"assistant-specs", func(w http.ResponseWriter, r *http.Request) {
		out := AssistantSpecsResponse{Specs: []AssistantSpecRow{}, New: AssistantSpecFields{Provider: "anthropic", Triage: true, Focus: true, Links: true},
			Choices: u.assistantChoices(r.Context(), "")}
		for _, row := range jam.AssistantSpecRows(store) {
			out.Specs = append(out.Specs, AssistantSpecRow{Name: row.Name, ModelID: row.Model.ID, Provider: row.Provider, Duties: dutiesOf(row.Duties), UsedBy: row.UsedBy})
		}
		writeJSON(w, http.StatusOK, out)
	})
	api.HandleFunc("POST "+apiPrefix+"assistant-specs", func(w http.ResponseWriter, r *http.Request) {
		var body AssistantSpecFields
		if !decodeJSON(w, r, &body) {
			return
		}
		a, err := assistantOf(body, strings.TrimSpace(body.Name))
		if err == nil {
			err = validate(a)
		}
		if _, ok := store.GetAssistantSpec(a.Name); err == nil && ok {
			err = &jam.WriteError{Status: http.StatusConflict, Msg: "assistant spec " + a.Name + " already exists; edit it on its page"}
		}
		if err == nil {
			err = store.PutAssistantSpec(a)
		}
		if err != nil {
			apiFail(w, err, http.StatusInternalServerError)
			return
		}
		log.Info("ui assistant-spec created", "operator", jam.OperatorID(r), "name", a.Name)
		writeJSON(w, http.StatusCreated, Created{ID: a.Name, Path: "config/assistant-specs/" + url.PathEscape(a.Name)})
	})
	api.HandleFunc("GET "+apiPrefix+"assistant-specs/{name}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := store.GetAssistantSpec(r.PathValue("name"))
		if !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such assistant spec")
			return
		}
		writeJSON(w, http.StatusOK, assistantDetailOf(r.Context(), u, a))
	})
	api.HandleFunc("POST "+apiPrefix+"assistant-specs/{name}", func(w http.ResponseWriter, r *http.Request) {
		var body AssistantSpecFields
		if !decodeJSON(w, r, &body) {
			return
		}
		cur, ok := store.GetAssistantSpec(r.PathValue("name"))
		if !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such assistant spec")
			return
		}
		a, err := assistantOf(body, cur.Name)
		a.OperatorNotes = cur.OperatorNotes // not on the form: kept
		if err == nil {
			err = validate(a)
		}
		if err == nil {
			err = store.PutAssistantSpec(a)
		}
		if err != nil {
			apiFail(w, err, http.StatusInternalServerError)
			return
		}
		log.Info("ui assistant-spec updated", "operator", jam.OperatorID(r), "name", a.Name)
		writeJSON(w, http.StatusOK, assistantDetailOf(r.Context(), u, a))
	})
	api.HandleFunc("DELETE "+apiPrefix+"assistant-specs/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.RemoveAssistantSpec(r.PathValue("name")); err != nil {
			status := http.StatusNotFound
			if errors.Is(err, jam.ErrAssistantSpecInUse) {
				status = http.StatusConflict
			}
			writeAPIError(w, status, apiCode(status), err.Error())
			return
		}
		log.Info("ui assistant-spec deleted", "operator", jam.OperatorID(r), "name", r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	})
}
