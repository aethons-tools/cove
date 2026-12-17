package adminui

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/aethons-tools/cove/internal/jam"
)

// WithCredentialNames supplies the configured credential names the type-ahead
// offers for credential fields, without WithCredentials (with it, the
// suggestions are the Credentials page's names). Names are references, never
// values.
func WithCredentialNames(names ...string) Option {
	return func(o *options) { o.credNames = append(o.credNames, names...) }
}

// suggestKinds maps a type-ahead kind to its suggestions; project scopes the
// kinds that live in a project (blank = default).
func suggestKinds(store jam.Store, credNames func(context.Context) []string) map[string]func(ctx context.Context, project string) []string {
	return map[string]func(context.Context, string) []string{
		"projects": func(context.Context, string) []string { return projectChoices(store) },
		"roles": func(_ context.Context, p string) []string {
			var out []string
			for _, r := range store.ListRoles(orDefaultProject(p)) {
				out = append(out, r.Name)
			}
			return out
		},
		"kits": func(context.Context, string) []string {
			var out []string
			for _, k := range store.ListKits() {
				out = append(out, k.Name)
			}
			return out
		},
		"model-specs": func(context.Context, string) []string {
			var out []string
			for _, m := range store.ListModelSpecs() {
				out = append(out, m.Name)
			}
			return out
		},
		"destinations": func(context.Context, string) []string {
			var out []string
			for _, d := range store.ListDestinations() {
				out = append(out, d.Name)
			}
			return out
		},
		"credentials": func(ctx context.Context, _ string) []string { return credNames(ctx) },
		// targets: a project's addressable roster, plus the per-kind globs.
		"targets": func(_ context.Context, p string) []string {
			out := []string{"user:*", "channel:*"}
			if pr, ok := store.GetProject(orDefaultProject(p)); ok {
				for _, m := range jam.MembersOf(store, pr.ID) {
					out = append(out, "user:"+m.User.Name)
				}
				for _, c := range store.ListChannels(pr.ID, jam.SourceRoom) {
					out = append(out, "channel:"+c.Key)
				}
			}
			return out
		},
		// tier-targets: who an escalation tier can name — people only, as the
		// engine skips a room.
		"tier-targets": func(_ context.Context, p string) []string {
			out := []string{}
			if pr, ok := store.GetProject(orDefaultProject(p)); ok {
				for _, m := range jam.MembersOf(store, pr.ID) {
					out = append(out, "user:"+m.User.Name)
				}
			}
			return out
		},
		// participants: who a squawk in the channel log can be from and where
		// it can be — people and sessions, live or ended, by name, accounts by
		// handle, and sessions, accounts and channels by short id
		// (ids.md#names-on-screen).
		"participants": func(ctx context.Context, _ string) []string {
			var out []string
			ids := newShortIDs(ctx, store)
			for _, u := range store.ListUsers() {
				out = append(out, u.Name)
			}
			for _, i := range store.ListInstances() {
				out = appendSession(out, ids, i)
			}
			for _, i := range store.ListEndedSessions() {
				out = appendSession(out, ids, i)
			}
			for _, c := range store.ListConnections() {
				for _, a := range store.ListAccounts(c.ID) {
					if a.Handle != "" {
						out = append(out, a.Handle)
					}
					if s := ids.of(string(a.ID)); s != "" {
						out = append(out, s)
					}
				}
			}
			for _, name := range store.ListProjects() {
				p, _ := store.GetProject(name)
				for _, k := range []jam.SourceKind{jam.SourceWork, jam.SourceRoom, jam.SourceDM, jam.SourceGroup} {
					for _, c := range store.ListChannels(p.ID, k) {
						if s := ids.of(string(c.ID)); s != "" {
							out = append(out, s)
						}
					}
				}
			}
			return out
		},
		// legacy-participants: the legacy log's kind:ref forms — live
		// sessions' actor:<full id>, members' user:<name>, rooms'
		// channel:<key>.
		"legacy-participants": func(context.Context, string) []string {
			var out []string
			for _, i := range store.ListInstances() {
				out = append(out, "actor:"+i.ActorID)
			}
			for _, name := range store.ListProjects() {
				p, _ := store.GetProject(name)
				for _, m := range jam.MembersOf(store, p.ID) {
					out = append(out, "user:"+m.User.Name)
				}
				for _, c := range store.ListChannels(p.ID, jam.SourceRoom) {
					out = append(out, "channel:"+c.Key)
				}
			}
			return out
		},
		"users": func(context.Context, string) []string {
			var out []string
			for _, u := range store.ListUsers() {
				out = append(out, u.Name)
			}
			return out
		},
		"services": func(context.Context, string) []string {
			return slices.Clone(jam.ChatKinds)
		},
	}
}

// appendSession adds session i's label and short id (or its id, when it has
// none) to out.
func appendSession(out []string, ids *shortIDs, i jam.Instance) []string {
	if i.Name != "" {
		out = append(out, i.Name)
	}
	return append(out, ids.orID(i.ActorID))
}

func registerSuggest(mux *http.ServeMux, store jam.Store, credNames func(context.Context) []string) {
	kinds := suggestKinds(store, credNames)
	mux.HandleFunc("GET /app/admin/suggest", func(w http.ResponseWriter, r *http.Request) {
		f, ok := kinds[r.URL.Query().Get("kind")]
		if !ok {
			http.Error(w, "unknown suggestion kind", http.StatusBadRequest)
			return
		}
		out := slices.Compact(slices.Sorted(slices.Values(f(r.Context(), r.URL.Query().Get("project")))))
		if out == nil {
			out = []string{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
}
