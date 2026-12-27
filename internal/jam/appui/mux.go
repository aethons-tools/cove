package appui

import (
	"io/fs"
	"log"
	"net/http"

	"github.com/aethons-tools/cove/internal/jam/browserauth"
	"github.com/aethons-tools/cove/internal/jam/uiassets"
	"github.com/aethons-tools/cove/internal/jam/webapp"
)

// Deps are the parts of the browser app Handler composes.
type Deps struct {
	Gate       browserauth.Gate
	AuthRoutes http.Handler // /app/auth/*; nil = no browser login
	// AppTokenRoutes serves the app-token consent and exchange
	// (/app/auth/app-token, ungated like the login); nil = none.
	AppTokenRoutes http.Handler
	User           http.Handler // serves /app/user/*; nil = none
	Admin          http.Handler // serves /app/admin/*
	TrustedOrigins []string
	Shell          Shell // title-bar context for the pages
	App            fs.FS // the Jam app bundle (its assets/ at /app/assets/); nil = uiassets.AppFS()
	Manual         fs.FS // the customer manual site (/app/manual/); nil = uiassets.ManualFS()
	// ManualBook is the help export (a jam.PublicBookExport as JSON) served at
	// /app/manual/; nil = uiassets.ManualBook().
	ManualBook []byte
	// Bearer authenticates /app/user requests carrying an app token; nil =
	// bearers go through the cookie gate like any request.
	Bearer BearerFunc
	// SessionCookies are the session cookie names a bearer request must not
	// also carry.
	SessionCookies []string
}

// legacy maps the pre-/app browser prefixes to their new homes; the longest
// prefix wins (ServeMux). Delete one release after slice 2 ships.
var legacy = []struct{ from, to string }{
	{"/ui/auth/", "/app/auth/"}, {"/me/auth/", "/app/auth/"},
	{"/ui/static/", "/app/static/"}, {"/me/static/", "/app/static/"},
	{"/ui/", "/app/admin/"}, {"/me/", "/app/user/"},
}

// Handler returns the browser mux: callers may add more routes (cmd adds /me/studios/).
func Handler(d Deps) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /app/static/", uiassets.Handler("/app/static/"))
	// The Jam app's hashed bundle files, for both areas: code, not data.
	app := d.App
	if app == nil {
		app = uiassets.AppFS()
	}
	mux.Handle("GET "+webapp.AssetsPrefix, webapp.Assets(app))
	// Installable-app files are public (the browser fetches them without
	// credentials); exact paths, so nothing else under /app/ but the static
	// and bundle assets is ungated.
	mux.Handle("GET /app/manifest.webmanifest", manifestHandler(d.Shell.Brand))
	mux.Handle("GET /app/sw.js", serviceWorker())
	manual := d.Manual
	if manual == nil {
		manual = uiassets.ManualFS()
	}
	// An injected Manual stands for the whole manual: its book.json, not the
	// binary's own, so a test's fixture holds whatever this build embeds.
	book := d.ManualBook
	if book == nil && d.Manual == nil {
		book, _ = uiassets.ManualBook()
	} else if book == nil {
		book, _ = fs.ReadFile(d.Manual, "book.json")
	}
	var manualH http.Handler
	if book == nil {
		d.Shell.Manual = manualBuilt(manual)
		manualH = manualHandler(manual)
	} else if h, err := manualTree(book, app, d.Shell.Brand); err != nil {
		// No ? in the title bar: there is no manual behind it.
		log.Printf("appui: the embedded manual export is unusable, so the manual isn't served: %v", err)
		d.Shell.Manual = false
		manualH = manualHandler(noManual{})
	} else {
		d.Shell.Manual = true
		manualH = h
	}
	mux.Handle("GET /app/manual/", d.Gate.Wrap(RequireSignedIn(manualH)))
	if d.AuthRoutes != nil {
		mux.Handle("/app/auth/", d.AuthRoutes)
	}
	if d.AppTokenRoutes != nil {
		mux.Handle("/app/auth/app-token", d.AppTokenRoutes)
		mux.Handle("/app/auth/app-token/", d.AppTokenRoutes)
	}
	if d.User != nil {
		user := WithShell(d.User, d.Shell)
		mux.Handle("/app/user/", withBearer(d.Bearer, d.SessionCookies,
			refuseOnBearer(bearerRefusedPaths, RequireUser(user)),
			d.Gate.Wrap(RequireUser(browserauth.RequireSameOrigin(d.TrustedOrigins, user)))))
	}
	// The Jam app's pre-cutover home: the same path, now under /app/user/.
	mux.Handle("/app/next/", LegacyRedirect("/app/next/", "/app/user/"))
	if d.Admin != nil {
		admin := WithShell(d.Admin, d.Shell)
		cookie := d.Gate.Wrap(RequireAdmin(admin))
		mux.Handle("/app/admin/", RefuseBearer(cookie))
		// The admin API also takes an app token with admin access
		// (the architecture book's app-tokens.md#bearer-scope).
		mux.Handle("/app/admin/api/", withBearer(d.Bearer, d.SessionCookies, requireAdminAPI(admin), cookie))
	}
	mux.Handle("GET /app/{$}", d.Gate.Wrap(WithShell(http.HandlerFunc(landing), d.Shell)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/", http.StatusFound)
	})
	for _, l := range legacy {
		mux.Handle(l.from, LegacyRedirect(l.from, l.to))
	}
	return mux
}

// noManual is an empty manual: manualHandler answers that it isn't built.
type noManual struct{}

func (noManual) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

// landing sends a member to the Inbox, an admin who is not one to the console.
func landing(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r)
	switch {
	case p.User != nil:
		http.Redirect(w, r, "/app/user/", http.StatusFound)
	case p.Admin:
		http.Redirect(w, r, "/app/admin/", http.StatusFound)
	default:
		forbidNeither(w, r)
	}
}
