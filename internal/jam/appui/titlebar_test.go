package appui_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
)

func titlebarFor(t *testing.T, p appui.Principal, current string) appui.Titlebar {
	t.Helper()
	var got appui.Titlebar
	probe := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = appui.TitlebarFor(r, current) })
	sh := appui.Shell{Brand: "Acme Jam", SignOut: true, AdminBadges: func(*http.Request) map[string]appui.Badge {
		return map[string]appui.Badge{"health": {N: 2, Red: true, Title: "2 red"}}
	}}
	r := appui.WithPrincipal(httptest.NewRequest(http.MethodGet, "/app/", nil), p)
	appui.WithShell(probe, sh).ServeHTTP(httptest.NewRecorder(), r)
	return got
}

func keys(tb appui.Titlebar) []string {
	var k []string
	for _, tab := range tb.Tabs {
		k = append(k, tab.Key)
	}
	return k
}

var adminKeys = []string{"dashboard", "config", "agents", "health"}

// The admin tabs open the admin app's pages (the user area shows them too).
func TestTitlebarAdminHrefs(t *testing.T) {
	tb := titlebarFor(t, appui.Principal{Admin: true, Operator: jam.Operator{ID: "op"}}, "")
	got := map[string]string{}
	for _, tab := range tb.Tabs {
		got[tab.Key] = tab.Href
	}
	want := map[string]string{"dashboard": "/app/admin/", "config": "/app/admin/config/tracking", "agents": "/app/admin/agents", "health": "/app/admin/health"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hrefs = %v", got)
	}
}

func TestTitlebarTabsAndRoles(t *testing.T) {
	u := &jam.Participant{Name: "Ada"}
	op := jam.Operator{ID: "op"}
	cases := []struct {
		name  string
		p     appui.Principal
		keys  []string
		roles string
		out   bool
	}{
		{"member", appui.Principal{User: u}, []string{"inbox"}, "member", true},
		{"admin", appui.Principal{Admin: true, Operator: op}, adminKeys, "admin", true},
		{"both", appui.Principal{User: u, Admin: true, Operator: op}, append([]string{"inbox"}, adminKeys...), "member · admin", true},
		{"local", appui.Principal{Admin: true, Local: true}, adminKeys, "admin", false},
	}
	for _, c := range cases {
		tb := titlebarFor(t, c.p, "")
		if !reflect.DeepEqual(keys(tb), c.keys) || tb.Roles != c.roles || tb.SignOut != c.out || tb.Brand != "Acme Jam" {
			t.Errorf("%s: %v %q %v %q", c.name, keys(tb), tb.Roles, tb.SignOut, tb.Brand)
		}
	}
	if tb := titlebarFor(t, cases[3].p, ""); tb.Name != "Local admin" {
		t.Errorf("name = %q", tb.Name)
	}
}

func TestTitlebarCurrentAndBadges(t *testing.T) {
	tb := titlebarFor(t, appui.Principal{Admin: true, Operator: jam.Operator{ID: "op"}}, "agents")
	for _, tab := range tb.Tabs {
		if tab.Current != (tab.Key == "agents") {
			t.Errorf("%s current = %v", tab.Key, tab.Current)
		}
		if tab.Key == "health" && (tab.Badge != appui.Badge{N: 2, Red: true, Title: "2 red"}) {
			t.Errorf("health badge = %+v", tab.Badge)
		}
		if tab.Key != "health" && tab.Badge.N != 0 {
			t.Errorf("%s badge = %+v", tab.Key, tab.Badge)
		}
	}
}

func TestTitlebarBrandFallbackAndEmptyName(t *testing.T) {
	r := appui.WithPrincipal(httptest.NewRequest(http.MethodGet, "/app/", nil), appui.Principal{User: &jam.Participant{}})
	tb := appui.TitlebarFor(r, "") // no shell at all
	if tb.Brand != "Jam" {
		t.Errorf("brand = %q", tb.Brand)
	}
	if tb.Initial != "?" {
		t.Errorf("empty name's initial = %q", tb.Initial)
	}
}

// A member of a project has a Status and a Books tab, opening their first
// project's status view and Books view; a member of none has neither.
func TestTitlebarStatusTab(t *testing.T) {
	tb := titlebarFor(t, appui.Principal{User: &jam.Participant{Name: "Ada", Projects: []string{"my app", "other"}}}, "books")
	if got := keys(tb); !reflect.DeepEqual(got, []string{"inbox", "status", "books"}) {
		t.Fatalf("keys = %v", got)
	}
	if href := tb.Tabs[1].Href; href != "/app/user/p/my%20app/status" {
		t.Errorf("status href = %q", href)
	}
	if b := tb.Tabs[2]; b.Label != "Books" || b.Href != "/app/user/p/my%20app/books" || !b.Current {
		t.Errorf("books tab = %+v", b)
	}
	none := titlebarFor(t, appui.Principal{User: &jam.Participant{Name: "Bo"}}, "")
	if got := keys(none); !reflect.DeepEqual(got, []string{"inbox"}) {
		t.Errorf("a member of no project: keys = %v", got)
	}
}

// The Status tab opens the member's first project in their app scope; with
// none of theirs in scope, or no scope saved, their first project.
func TestTitlebarStatusTabFollowsScope(t *testing.T) {
	u := &jam.Participant{UserID: "u1", Name: "Ada", Projects: []string{"alpha", "beta", "gamma"}}
	scoped := func(hidden ...string) func(ident.ID) jam.AppScope {
		return func(user ident.ID) jam.AppScope {
			if user != "u1" {
				t.Errorf("scope of %q", user)
			}
			return jam.AppScope{Common: true, Hidden: hidden}
		}
	}
	cases := []struct {
		name  string
		scope func(ident.ID) jam.AppScope
		want  string
	}{
		{"in scope", scoped("alpha", "other"), "beta"},
		{"none in scope", scoped("alpha", "beta", "gamma"), "alpha"},
		{"no row", jam.NewMemStore().AppScope, "alpha"},
		{"no scope source", nil, "alpha"},
	}
	for _, c := range cases {
		var got appui.Titlebar
		probe := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = appui.TitlebarFor(r, "") })
		r := appui.WithPrincipal(httptest.NewRequest(http.MethodGet, "/app/", nil), appui.Principal{User: u})
		appui.WithShell(probe, appui.Shell{Scope: c.scope}).ServeHTTP(httptest.NewRecorder(), r)
		if href := got.Tabs[1].Href; href != "/app/user/p/"+c.want+"/status" {
			t.Errorf("%s: status href = %q", c.name, href)
		}
		if href := got.Tabs[2].Href; href != "/app/user/p/"+c.want+"/books" {
			t.Errorf("%s: books href = %q", c.name, href)
		}
	}
}
