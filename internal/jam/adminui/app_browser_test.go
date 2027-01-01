//go:build browser

package adminui_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/browsertest"
	"github.com/aethons-tools/cove/internal/jam/uiassets"
	"github.com/aethons-tools/cove/internal/kittree/kittreetest"
)

// The admin app loads under its CSP for a loopback admin (no user), deep-links
// into the Config tree, and the tree's links and the back button navigate
// (admin SPA slice 1).
func TestBrowserAdminTree(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		if err := st.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		if err := st.PutRole("acme", jam.Role{Name: "coder"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateUser(jam.User{Name: "alice"}); err != nil {
			t.Fatal(err)
		}
	})
	srv := branchServer(t, e)

	var problems browsertest.Problems
	coder := chromedp.CSS(`nav[aria-label="Config"] a[href="/app/admin/config/projects/acme/agents/coder"][aria-current="page"]`)
	users := chromedp.CSS(`nav[aria-label="Config"] a[href="/app/admin/config/users"]`)
	var atUsers, back string
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/projects/acme/agents/coder"+onEditBranch),
		chromedp.WaitVisible(coder),
		chromedp.Click(users),
		chromedp.WaitVisible(chromedp.CSS(`nav[aria-label="Config"] a[href="/app/admin/config/users"][aria-current="page"]`)),
		browsertest.Into(&atUsers, chromedp.Location()),
		chromedp.NavigateBack(),
		chromedp.WaitVisible(coder),
		browsertest.Into(&back, chromedp.Location()),
	)
	if err != nil {
		t.Fatalf("%v (at %q; problems %v)", err, atUsers, problems.All())
	}
	if !strings.HasSuffix(atUsers, "/app/admin/config/users") || !strings.HasSuffix(back, "/agents/coder") {
		t.Errorf("locations = %q then %q", atUsers, back)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// A user rename from the user's page reaches the store and the Config tree
// (admin SPA slice 2).
func TestBrowserAdminUserRename(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		if _, err := st.CreateUser(jam.User{Name: "alice"}); err != nil {
			t.Fatal(err)
		}
	})
	alice, ok := e.Store().LookupName(ident.User, "alice")
	if !ok {
		t.Fatal("no alice on the branch")
	}
	srv := branchServer(t, e)

	var problems browsertest.Problems
	nameInput := chromedp.CSS(`input[value="alice"]`)
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/users/"+string(alice)+onEditBranch),
		chromedp.WaitVisible(nameInput),
		browsertest.SetInput(`input[value="alice"]`, "alicia"),
		browsertest.ClickText("button", "Rename"),
		browsertest.WaitText("h2", "alicia"),
		// The open page's branch (Users) is open; the tree refetches after the write.
		browsertest.WaitText(`nav[aria-label="Config"] a`, "alicia"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if u, _ := e.Store().GetUser(alice); u.Name != "alicia" {
		t.Errorf("stored name = %q", u.Name)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// A project rename moves the page to the new name and the tree follows
// (admin SPA slice 3).
func TestBrowserAdminProjectRename(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		if err := st.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
	})
	srv := branchServer(t, e)
	var problems browsertest.Problems
	var at string
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/projects/acme"+onEditBranch),
		chromedp.WaitVisible(chromedp.CSS(`input[aria-label="New name"]`)),
		browsertest.SetInput(`input[aria-label="New name"]`, "acme2"),
		browsertest.ClickText("button", "Rename"),
		browsertest.WaitText("h2", "acme2"),
		browsertest.WaitText(`nav[aria-label="Config"] a`, "acme2"),
		browsertest.Into(&at, chromedp.Location()),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if !strings.HasSuffix(at, "/app/admin/config/projects/acme2") {
		t.Errorf("location = %q", at)
	}
	if _, ok := e.Store().GetProject("acme2"); !ok {
		t.Error("the branch has no acme2")
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// A role's scope edit from its page reaches the store (admin SPA slice 4).
func TestBrowserAdminRoleScope(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		if err := st.CreateProject("acme"); err != nil {
			t.Fatal(err)
		}
		if err := st.PutRole("acme", jam.Role{Name: "coder", Scope: jam.Scope{TTL: time.Hour}}); err != nil {
			t.Fatal(err)
		}
	})
	srv := branchServer(t, e)
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/projects/acme/agents/coder"+onEditBranch),
		browsertest.ClickText("summary", "Edit scope"),
		chromedp.WaitVisible(chromedp.CSS(`input[value="1h"]`)),
		browsertest.SetInput(`input[value="1h"]`, "2h"),
		browsertest.ClickText("button", "Save scope"),
		browsertest.WaitText("p", "TTL 2h"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if r, _ := e.Store().GetRole("acme", "coder"); r.Scope.TTL != 2*time.Hour {
		t.Errorf("stored TTL = %v", r.Scope.TTL)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// A destination's edit from its page reaches the store (admin SPA slice 5).
func TestBrowserAdminDestinationNote(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		if err := st.AddDestination(jam.Destination{Name: "gh", Endpoints: []jam.Endpoint{{Name: "gh", Route: "/gh/", Upstream: "https://api.github.com", IdentityIn: jam.ApplyBearer, Apply: jam.ApplyBearer}}}); err != nil {
			t.Fatal(err)
		}
	})
	srv := branchServer(t, e)
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/destinations/gh"+onEditBranch),
		browsertest.ClickText(`button[data-action="edit"]`, "Edit"),
		browsertest.SetLabeledInput("Note", "use gh for GitHub"),
		browsertest.ClickText("button", "Save destination"),
		browsertest.WaitText("div", "use gh for GitHub"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	note := "(no destination gh)"
	for _, d := range e.Store().ListDestinations() {
		if d.Name == "gh" {
			note = d.Note
		}
	}
	if note != "use gh for GitHub" {
		t.Errorf("stored note = %q", note)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// Pinning an older kit version from the rail makes it current (admin SPA
// slice 6a).
func TestBrowserAdminKitPin(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	e.Edit(func(st jam.Store) {
		for _, p := range []string{"one", "two"} {
			if _, err := st.PushKit("k", "kind: studio\nprompt: "+p+"\n"); err != nil {
				t.Fatal(err)
			}
		}
	})
	srv := branchServer(t, e)
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/kits/k"+onEditBranch),
		browsertest.ClickText(`nav[aria-label="Versions"] button`, "Pin"),
		browsertest.ClickText(`[role="dialog"] button`, "Pin"),
		browsertest.WaitText(".mantine-Badge-label", "current v1"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if k, _ := e.Store().GetKit("k"); k.Current != 1 {
		t.Errorf("current = %d", k.Current)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// A kit's draft, opened, edited and published from its page (admin SPA
// slice 6b).
func TestBrowserAdminKitDraft(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	// A Jam with a manager that builds drafts: the Build card reads its last build.
	builds := jam.NewKitDraftBuilds(t.Context(), newStore(t), jam.OneDraftManager("local", logBuilder{}), nil)
	e := editOn(t, editSetup{opts: []adminui.Option{adminui.WithKitDraftBuilds(builds)}})
	e.Edit(func(st jam.Store) {
		if _, _, err := jam.PushKitFiles(st, "k", kittreetest.Files("kit.yml", "kind: studio\nprompt: one\n")); err != nil {
			t.Fatal(err)
		}
	})
	srv := branchServer(t, e)
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/config/kits/k"+onEditBranch),
		browsertest.ClickText("button", "Open draft"),
		browsertest.ClickText(`table[aria-label="Draft files"] a`, "kit.yml"),
		chromedp.WaitVisible(chromedp.CSS(`textarea[aria-label="kit.yml"]`)),
		browsertest.SetInput(`textarea[aria-label="kit.yml"]`, "kind: studio\nprompt: two\n"),
		browsertest.ClickText("button", "Save"),
		browsertest.WaitText(".mantine-Notification-description", "saved kit.yml"),
		browsertest.ClickText("button", "Publish"),
		browsertest.ClickText(`[role="dialog"] button`, "Publish"),
		browsertest.WaitText("h4", "Published v2"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if k, _ := e.Store().GetKit("k"); k.Current != 2 {
		t.Errorf("current = %d", k.Current)
	}
	if v, _ := jam.LoadKitVersion(e.Store(), "k", 2); !strings.Contains(string(v.KitYML), "prompt: two") {
		t.Errorf("v2 kit.yml = %q", v.KitYML)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// An enrollment from the Agents tab mints the actor and shows its token
// once (admin SPA slice 7).
func TestBrowserAdminEnroll(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	store := jam.NewMemStore()
	if err := store.CreateProject("default"); err != nil && !errors.Is(err, jam.ErrProjectExists) {
		t.Fatal(err)
	}
	if err := store.PutRole("default", jam.Role{Name: "coder"}); err != nil {
		t.Fatal(err)
	}
	srv := adminServer(t, store)
	// The open form's inputs, in order: Agent id, Role, Project, Destination overrides.
	in := func(n int) string {
		return fmt.Sprintf(`details[open] form .mantine-InputWrapper-root:nth-of-type(%d) input`, n)
	}
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/agents"),
		browsertest.ClickText("summary", "Enroll agent"),
		chromedp.WaitVisible(chromedp.CSS(in(1))),
		browsertest.SetInput(in(1), "bot-1"),
		browsertest.SetInput(in(2), "coder"),
		browsertest.ClickText("button", "Enroll"),
		browsertest.WaitText("b", "Enrolled bot-1."),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	var got *jam.Actor
	for _, a := range store.ListActors() {
		if a.ID == "bot-1" {
			got = &a
		}
	}
	if got == nil || len(got.Grants) != 1 || got.Grants[0].Role != "coder" {
		t.Errorf("enrolled actor = %+v", got)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// The dashboard's Jam context card saves to the tab's branch, and "/" then
// Enter in the title-bar search jumps to a single exact match in the live
// config (admin SPA slice 8).
func TestBrowserAdminDashboardSearch(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browsertest.Ctx(t)
	e := editOn(t, editSetup{})
	// Search reads the live config: what the followed branch's sync holds.
	if _, err := e.Live.CreateUser(jam.User{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	srv := branchServer(t, e)
	var focused bool
	var problems browsertest.Problems
	err := chromedp.Do(ctx,
		problems.Watch(ctx),
		chromedp.Navigate(srv.URL+"/app/admin/"+onEditBranch),
		browsertest.WaitText("h2", "Dashboard"),
		browsertest.ClickText(`button[data-action="edit"]`, "Edit"),
		chromedp.WaitVisible(chromedp.CSS(`textarea[aria-label="Core instructions"]`)),
		browsertest.SetInput(`textarea[aria-label="Core instructions"]`, "be kind\n"),
		browsertest.ClickText("button", "Save context"),
	)
	if err != nil {
		t.Fatalf("save: %v (problems %v)", err, problems.All())
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = chromedp.Do(pctx,
		browsertest.Into(new(bool), chromedp.Poll[bool](`document.querySelector('textarea[aria-label="Core instructions"]') === null && [...document.querySelectorAll(".jam-ctx-md")].some((c) => c.textContent.includes("be kind"))`)),
	)
	if err != nil {
		var body string
		_ = chromedp.Do(ctx, browsertest.Into(&body, chromedp.Evaluate[string](`document.body.innerText.slice(0, 800)`)))
		t.Fatalf("saved: %v %s", err, body)
	}
	err = chromedp.Do(ctx,
		// Back on the followed branch: the live config.
		browsertest.Into(new(bool), chromedp.Evaluate[bool](`(sessionStorage.removeItem("jam.admin.configBranch"), true)`)),
		chromedp.Navigate(srv.URL+"/app/admin/"),
		browsertest.WaitText("h2", "Dashboard"),
		browsertest.Into(&focused, chromedp.Evaluate[bool](`(document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true })),
			document.activeElement === document.querySelector('input[aria-label="Search"]'))`)),
		browsertest.SetInput(`input[aria-label="Search"]`, "alice"),
		browsertest.Into(new(bool), chromedp.Evaluate[bool](`(document.querySelector('form[role="search"]').requestSubmit(), true)`)),
		browsertest.WaitText("h2", "alice"),
	)
	if err != nil {
		t.Fatalf("%v (problems %v)", err, problems.All())
	}
	if !focused {
		t.Error("/ didn't focus the search box")
	}
	if got := e.Store().GetJamContext().Core; !strings.Contains(got, "be kind") {
		t.Errorf("stored Jam context core = %q", got)
	}
	for _, pr := range problems.All() {
		t.Errorf("page problem: %s", pr)
	}
}

// onEditBranch, on a first page's URL, opens editBranch in the tab (the
// app's ?branch= link): the config is edited only on a branch.
const onEditBranch = "?branch=" + editBranch

// adminServer serves store's admin UI, with no config repo, as adminHandler
// does.
func adminServer(t *testing.T, store jam.Store) *httptest.Server {
	t.Helper()
	return serveAdmin(t, adminui.Handler(store, testLogger(), nil, nil, anyCred, nil))
}

// branchServer serves e's console: a Jam following a config repo, whose tab
// edits editBranch once a page opens it (onEditBranch).
func branchServer(t *testing.T, e *branchEdit) *httptest.Server {
	t.Helper()
	return serveAdmin(t, e.H.(modHandler).h)
}

// serveAdmin serves admin to a loopback admin, with the app-level routes the
// page loads (/app/assets/, the service worker) from appui, as jam does.
func serveAdmin(t *testing.T, admin http.Handler) *httptest.Server {
	t.Helper()
	app := appui.Handler(appui.Deps{Gate: appui.NewGate(appui.GateConfig{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/app/admin/") {
			app.ServeHTTP(w, r)
			return
		}
		admin.ServeHTTP(w, appui.WithPrincipal(r, appui.Principal{Admin: true, Local: true}))
	}))
	t.Cleanup(srv.Close)
	return srv
}
