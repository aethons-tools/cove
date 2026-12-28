package adminui

//go:generate sh -c "cd ../../.. && go tool tygo generate"

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/browserauth"
	"github.com/aethons-tools/cove/internal/jam/uiassets"
	"github.com/aethons-tools/cove/internal/jam/webapp"
)

// appMount is where the admin area of the Jam app (web/app) is served
// (docs/superpowers/specs/2026-10-28-admin-spa-design.md); an old page's
// path redirects to its page here (redirectOld).
const appMount = "/app/admin/"

// apiPrefix is the admin app's JSON API.
const apiPrefix = "/app/admin/api/"

// fetchers is the admin app's git access: kits for the kit pages, config
// for the Config page's followed repo.
type fetchers struct{ kits, config jam.KitFetcher }

// registerApp mounts the admin app's pages and its JSON API on mux. The API
// refuses cross-origin writes before any of its handlers runs.
func registerApp(mux *http.ServeMux, src frameSource, msgs SquawkReader, ra roleAPI, su specUI, aa agentAPI, da dashAPI, dp dispatchAPI, trustedOrigins []string, f fetchers, env jam.ConfigEnv, branches *jam.ConfigBranches, builds *jam.KitDraftBuilds, creds *credentialPage, log *slog.Logger) {
	api := http.NewServeMux()
	api.HandleFunc("GET "+apiPrefix+"bootstrap", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, adminBootstrap(r, src.items()))
	})
	api.HandleFunc("GET "+apiPrefix+"tree", treeHandler(src))
	apiUsers(api, src, log)
	apiTracking(api, src.store, f.config, env, log)
	apiProjects(api, src, msgs, workAPI{units: dp.units, unitKeyProjects: env.UnitKeyProjects}, log)
	apiDispatch(api, src.store, dp, log)
	apiRoles(api, src, ra, log)
	apiSpecs(api, src, su, ra.credExists, log)
	apiAssistantSpecs(api, su, log)
	apiKits(api, src, f.kits, log)
	apiKitDraft(api, src.store, log)
	apiKitDraftFiles(api, src.store, log)
	apiKitDraftBuild(api, src.store, builds, log)
	apiAgents(api, src, aa, log)
	apiSession(api, aa.sess, aa.hub, log)
	apiDash(api, src, msgs, da, log)
	apiOperatorNotes(api, src.store, log)
	if creds != nil {
		apiCredentials(api, *creds, log)
	}
	if branches != nil {
		apiConfigBranches(api, branches, log)
	}
	api.HandleFunc(apiPrefix, func(w http.ResponseWriter, r *http.Request) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such API route")
	})
	mux.Handle(apiPrefix, sameOriginAPI(trustedOrigins, api))
	app := webapp.Handler(webapp.Config{
		Prefix: appMount, FS: uiassets.AppFS(), Name: "the Jam app", Head: appui.HeadMeta,
		Bootstrap: func(r *http.Request) (any, error) {
			if _, ok := appui.PrincipalFrom(r); !ok {
				return nil, errors.New("adminui: no principal on the request (mount the handler behind the admin gate)")
			}
			return adminBootstrap(r, src.items()), nil
		},
	})
	// Every method, so the API's prefix (any method) stays the more specific
	// pattern; a write here is an old page's form, which is gone.
	mux.Handle(appMount, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		case !redirectOld(w, r):
			app.ServeHTTP(w, r)
		}
	}))
}

// adminBootstrap is the admin app's bootstrap for r's principal; items are
// every attention item (the tabs' badges).
func adminBootstrap(r *http.Request, items []attnItem) Bootstrap {
	tb := appui.TitlebarFor(r, "")
	p, _ := appui.PrincipalFrom(r)
	b := Bootstrap{Brand: tb.Brand, Name: tb.Name, Initial: tb.Initial, Roles: tb.Roles, Member: p.User != nil, SignOut: tb.SignOut, Manual: tb.Manual, Tabs: []NavTab{}}
	badges := appTabBadges(items) // the admin tabs' (the Inbox has none here)
	for _, t := range tb.Tabs {
		bd := badges[t.Key]
		b.Tabs = append(b.Tabs, NavTab{Key: t.Key, Label: t.Label, Href: t.Href, Badge: bd.N, BadgeRed: bd.Red, BadgeTitle: bd.Title})
	}
	return b
}

// sameOriginAPI is browserauth.RequireSameOrigin answering in the API's JSON
// envelope, so the app shows the refusal (a non-JSON 403 reads as an expired
// sign-in).
func sameOriginAPI(trustedOrigins []string, next http.Handler) http.Handler {
	trusted := map[string]bool{}
	for _, o := range trustedOrigins {
		trusted[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			// An app token has no cookie to forge (appui.Principal.Bearer).
			if p, _ := appui.PrincipalFrom(r); !p.Bearer && !browserauth.SameOrigin(r, trusted) {
				writeAPIError(w, http.StatusForbidden, "forbidden", "cross-origin request refused")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// decodeJSON reads a write's JSON body (at most 1 MiB) into v; false
// (answered) when the body isn't JSON.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONMax(w, r, v, 1<<20)
}

// decodeJSONMax is decodeJSON for a body of at most limit bytes.
func decodeJSONMax(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "bad_request", "send JSON (Content-Type: application/json)")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

// apiCode is the error code for an API status.
func apiCode(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnsupportedMediaType:
		return "bad_request"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusPreconditionFailed:
		return "stale"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	}
	return "internal"
}

// apiFail answers a write's error: its status from a jam.WriteError or a
// registry error, else fallback; a WriteError's field errors as Errors.
func apiFail(w http.ResponseWriter, err error, fallback int) {
	status := jam.WriteStatus(registryErr(err), fallback)
	out := APIError{Error: err.Error(), Code: apiCode(status)}
	if we, ok := errors.AsType[*jam.WriteError](err); ok {
		for _, f := range we.Fields {
			out.Errors = append(out.Errors, FieldError{Field: f.Field, Message: f.Message})
		}
	}
	writeJSON(w, status, out)
}

// writeJSON writes v as an API response (never cached, never sniffed).
func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeAPIError writes the API's error envelope.
func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, APIError{Error: msg, Code: code})
}
