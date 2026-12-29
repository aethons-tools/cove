package appui

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// Badge is a count pill on a tab; N == 0 renders nothing.
type Badge struct {
	N     int
	Red   bool
	Title string
}

// Tab is one title-bar link.
type Tab struct {
	Key, Label, Href string
	Current          bool
	Badge            Badge
}

// Titlebar is a principal's title bar: what both areas' bootstraps carry.
type Titlebar struct {
	Brand   string // "{display name} Jam", else "Jam"
	Tabs    []Tab
	Name    string // Principal.DisplayName()
	Initial string // first letter of Name for the avatar; "?" when empty
	Roles   string // "member", "admin" or "member · admin"
	SignOut bool   // false for a Local admin or with no browser login
	Manual  bool   // the ? button: /app/manual/ serves the customer manual
}

// Shell is what the gate puts on the context for the title bar.
type Shell struct {
	Brand       string
	SignOut     bool                                 // browser login configured
	Manual      bool                                 // set by Handler: /app/manual/ serves a manual
	AdminBadges func(*http.Request) map[string]Badge // nil = none
	// Scope is a user's app scope, for the Map tab; nil = everything
	// in scope (the architecture book's app-scope.md).
	Scope func(user ident.ID) jam.AppScope
}

type shellKey struct{}

// WithShell carries s on each request to next.
func WithShell(next http.Handler, s Shell) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), shellKey{}, s)))
	})
}

// workTab and commsTab follow a member's Map and Books tabs, which open a
// project (the architecture book's member-tabs.md, The tabs).
var (
	workTab  = Tab{Key: "work", Label: "Work", Href: "/app/user/work"}
	commsTab = Tab{Key: "comms", Label: "Comms", Href: "/app/user/"}
)

// adminTabs are the admin app's title-bar tabs, in both areas.
var adminTabs = []Tab{
	{Key: "dashboard", Label: "Dashboard", Href: "/app/admin/"},
	{Key: "config", Label: "Config", Href: "/app/admin/config/tracking"},
	{Key: "agents", Label: "Agents", Href: "/app/admin/agents"},
	{Key: "health", Label: "Health", Href: "/app/admin/health"},
}

// TitlebarFor builds the title bar for r's principal, marking current (a tab
// key) as the open page.
func TitlebarFor(r *http.Request, current string) Titlebar {
	p, _ := PrincipalFrom(r)
	sh, _ := r.Context().Value(shellKey{}).(Shell)
	tb := Titlebar{Brand: brandOr(sh.Brand), Name: p.DisplayName(), SignOut: sh.SignOut && !p.Local, Manual: sh.Manual}
	tb.Initial = "?"
	if c, _ := utf8.DecodeRuneInString(tb.Name); c != utf8.RuneError {
		tb.Initial = strings.ToUpper(string(c))
	}
	var roles []string
	if p.User != nil {
		roles = append(roles, "member")
		// Map (the status view) and Books open the same project.
		if project := statusProject(*p.User, sh.Scope); project != "" {
			at := "/app/user/p/" + url.PathEscape(project)
			tb.Tabs = append(tb.Tabs, Tab{Key: "map", Label: "Map", Href: at + "/status"}, Tab{Key: "books", Label: "Books", Href: at + "/books"})
		}
		tb.Tabs = append(tb.Tabs, workTab, commsTab)
	}
	if p.Admin {
		roles = append(roles, "admin")
		var badges map[string]Badge
		if sh.AdminBadges != nil {
			badges = sh.AdminBadges(r)
		}
		for _, t := range adminTabs {
			t.Badge = badges[t.Key]
			tb.Tabs = append(tb.Tabs, t)
		}
	}
	tb.Roles = strings.Join(roles, " · ")
	for i := range tb.Tabs {
		tb.Tabs[i].Current = tb.Tabs[i].Key == current
	}
	return tb
}

// statusProject is the project the Map and Books tabs open: the user's first
// project in their scope, else their first project; "" with none.
func statusProject(u jam.Participant, scope func(ident.ID) jam.AppScope) string {
	if len(u.Projects) == 0 {
		return ""
	}
	if scope == nil {
		return u.Projects[0]
	}
	hidden := scope(u.UserID).Hidden
	for _, name := range u.Projects {
		if !slices.Contains(hidden, name) {
			return name
		}
	}
	return u.Projects[0]
}
