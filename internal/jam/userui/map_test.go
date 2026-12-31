package userui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

const mapApp = "title: App\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\n"

// mapEnv is treeBooksEnv, which has no map, with maps saved through
// jam.MapSaver: alice is a member and an approver, bob a member only.
func mapEnv(t *testing.T) (e *env, alice, bob jam.Participant) {
	t.Helper()
	e, alice, _, _ = treeBooksEnv(t)
	if err := e.st.SetProjectBooks("proj", jam.ProjectBooks{Approvers: []ident.ID{alice.UserID}}); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(e.st, "proj", jam.Human{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	bobID, _ := e.st.LookupName(ident.User, "bob")
	bob = jam.Participant{UserID: bobID, Name: "bob", Projects: []string{"proj"}}
	e.Deps.Maps = &jam.MapSaver{Books: e.Deps.Books, Trees: e.Deps.Trees}
	return e, alice, bob
}

func putMap(h http.Handler, p jam.Participant, project, yml string, version int) *httptest.ResponseRecorder {
	body, _ := json.Marshal(ProjectMap{YAML: yml, Version: version})
	req := httptest.NewRequest("PUT", "/app/user/api/projects/"+project+"/map", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(req, p, false))
	return rec
}

func mapRefused(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) ProjectMapRefusal {
	t.Helper()
	var r ProjectMapRefusal
	if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &r) != nil || r.Code != code || r.Error == "" {
		t.Fatalf("PUT map = %d %s; want %d with code %s and a reason", rec.Code, rec.Body, status, code)
	}
	return r
}

// With no map, GET answers a starter map at the version a save adds one
// at; a save of it stands, and GET then answers it as written.
func TestMapGetAndSave(t *testing.T) {
	e, alice, bob := mapEnv(t)
	h := Handler(e.Deps, nil)
	got := decodeAs[ProjectMap](t, booksGet(h, bob, "proj/map"))
	m, findings := books.ParseMap([]byte(got.YAML))
	if got.Version != 0 || len(findings) > 0 || m.Title != "proj" || len(m.Districts) != 1 {
		t.Fatalf("starter = %+v, %+v", got, findings)
	}
	if d := m.Districts[0]; d.ID != "main" || !slices.Equal(d.At, []float64{0, 0}) || !slices.Equal(d.Size, []float64{4, 3}) || len(d.Pages) != 0 {
		t.Errorf("starter district = %+v", d)
	}
	if saved := decodeAs[ProjectMapSaved](t, putMap(h, alice, "proj", got.YAML, got.Version)); saved.Version != 1 {
		t.Errorf("save = %+v; want version 1", saved)
	}
	if saved := decodeAs[ProjectMapSaved](t, putMap(h, alice, "proj", mapApp, 1)); saved.Version != 2 {
		t.Errorf("second save = %+v; want version 2", saved)
	}
	if got := decodeAs[ProjectMap](t, booksGet(h, bob, "proj/map")); got.YAML != mapApp || got.Version != 2 {
		t.Errorf("GET after the saves = %+v", got)
	}
}

// A YAML-special project name is quoted in the starter's title.
func TestStarterMapQuotesTheTitle(t *testing.T) {
	m, findings := books.ParseMap([]byte(starterMap("a: #b")))
	if len(findings) > 0 || m.Title != "a: #b" {
		t.Errorf("starter = %+v, %+v", m, findings)
	}
}

func TestMapGetNotFound(t *testing.T) {
	e, _, bob := mapEnv(t)
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"other"}}
	if rec := booksGet(Handler(e.Deps, nil), carol, "proj/map"); rec.Code != http.StatusNotFound {
		t.Errorf("non-member = %d", rec.Code)
	}
	empty := books.NewMem(anchors.StripMarks)
	e.Deps.Books, e.Deps.Trees = empty, empty
	if rec := booksGet(Handler(e.Deps, nil), bob, "proj/map"); rec.Code != http.StatusNotFound {
		t.Errorf("no books = %d %s", rec.Code, rec.Body)
	}
}

func TestMapSaveRefusals(t *testing.T) {
	e, alice, bob := mapEnv(t)
	h := Handler(e.Deps, nil)
	mapRefused(t, putMap(h, bob, "proj", mapApp, 0), http.StatusForbidden, "forbidden")
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"other"}}
	mapRefused(t, putMap(h, carol, "proj", mapApp, 0), http.StatusNotFound, "not_found")

	r := mapRefused(t, putMap(h, alice, "proj", "districts: []\n", 0), http.StatusUnprocessableEntity, "refused")
	if len(r.Findings) == 0 || r.Findings[0].Code != "bad-map" {
		t.Errorf("422 findings = %+v", r.Findings)
	}
	decodeAs[ProjectMapSaved](t, putMap(h, alice, "proj", mapApp, 0))
	r = mapRefused(t, putMap(h, alice, "proj", mapApp, 0), http.StatusConflict, "conflict")
	if !r.Stale || r.Version == nil || *r.Version != 1 {
		t.Errorf("409 = %+v; want stale, at version 1", r)
	}

	empty := books.NewMem(anchors.StripMarks)
	e.Deps.Maps = &jam.MapSaver{Books: empty, Trees: empty}
	e.Deps.Books, e.Deps.Trees = empty, empty
	mapRefused(t, putMap(Handler(e.Deps, nil), alice, "proj", mapApp, 0), http.StatusNotFound, "not_found")
}

// versionRace is a books store whose SetMap loses to a concurrent save,
// though MapVersion reads the version the save was written against.
type versionRace struct{ books.Store }

func (versionRace) SetMap(context.Context, string, []byte, int) (books.Map, error) {
	return books.Map{}, books.ErrVersion
}

func (versionRace) MapVersion(context.Context, string) (int, error) { return 0, nil }

// A 409 that a concurrent save caused is stale though it names no version.
func TestMapSaveStaleWithNoVersion(t *testing.T) {
	e, alice, _ := mapEnv(t)
	e.Deps.Maps = &jam.MapSaver{Books: versionRace{e.Deps.Books}, Trees: e.Deps.Trees}
	r := mapRefused(t, putMap(Handler(e.Deps, nil), alice, "proj", mapApp, 0), http.StatusConflict, "conflict")
	if !r.Stale || r.Version != nil {
		t.Errorf("409 = %+v; want stale, with no version", r)
	}
}

// failingCheckTrees is a TreeStore whose reads for Check fail.
type failingCheckTrees struct{ books.TreeStore }

func (failingCheckTrees) ViewTree(context.Context, string, func(books.TreeReader) error) error {
	return errors.New("the tree is unreadable")
}

// A map that stored but whose Check failed is a 500 naming the new version,
// and the log still names the user that changed it; a stale save stored
// nothing and logs nothing.
func TestMapSaveLogsTheUserWhenCheckFails(t *testing.T) {
	e, alice, _ := mapEnv(t)
	e.Deps.Maps = &jam.MapSaver{Books: e.Deps.Books, Trees: failingCheckTrees{e.Deps.Trees}}
	var logs bytes.Buffer
	h := Handler(e.Deps, slog.New(slog.NewTextHandler(&logs, nil)))
	r := mapRefused(t, putMap(h, alice, "proj", mapApp, 0), http.StatusInternalServerError, "internal")
	if !strings.Contains(r.Error, "to version 1, but storing its Check failed") {
		t.Errorf("500 = %+v; want it to name version 1", r)
	}
	if out := logs.String(); !strings.Contains(out, `msg="books map changed" project=proj user=alice version=1`) {
		t.Errorf("log = %q; want the change logged with its user", out)
	}
	logs.Reset()
	mapRefused(t, putMap(h, alice, "proj", mapApp, 0), http.StatusConflict, "conflict")
	if out := logs.String(); strings.Contains(out, "books map changed") {
		t.Errorf("log = %q; want no change logged for a stale save", out)
	}
}

// A project still on marks has its map save refused: its books are
// read-only until it converts.
func TestMapSaveOnMarks(t *testing.T) {
	e, alice, _ := booksEnv(t)
	if err := e.st.SetProjectBooks("proj", jam.ProjectBooks{Approvers: []ident.ID{alice.UserID}}); err != nil {
		t.Fatal(err)
	}
	e.Deps.Maps = &jam.MapSaver{Books: e.Deps.Books, Trees: e.Deps.Trees}
	r := mapRefused(t, putMap(Handler(e.Deps, nil), alice, "proj", mapApp, 0), http.StatusConflict, "conflict")
	if r.Stale || r.Version != nil || !strings.Contains(r.Error, "block model") {
		t.Errorf("409 = %+v", r)
	}
}

// A body over jam.MaxBooksMapBytes is a 413, a body that isn't JSON a 415,
// and a Jam with no map saver a 503; none stores a map.
func TestMapSaveRefusesTheRequest(t *testing.T) {
	e, alice, bob := mapEnv(t)
	h := Handler(e.Deps, nil)
	put := func(contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/app/user/api/projects/proj/map", strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, asPrincipal(req, alice, false))
		return rec
	}
	big, _ := json.Marshal(ProjectMap{YAML: mapApp + "# " + strings.Repeat("x", jam.MaxBooksMapBytes) + "\n"})
	mapRefused(t, put("application/json", string(big)), http.StatusRequestEntityTooLarge, "too_large")
	body, _ := json.Marshal(ProjectMap{YAML: mapApp})
	mapRefused(t, put("text/plain", string(body)), http.StatusUnsupportedMediaType, "unsupported_media_type")
	mapRefused(t, put("application/x-www-form-urlencoded", "yaml=x"), http.StatusUnsupportedMediaType, "unsupported_media_type")

	e.Deps.Maps = nil
	mapRefused(t, putMap(Handler(e.Deps, nil), alice, "proj", mapApp, 0), http.StatusServiceUnavailable, "unavailable")
	if got := decodeAs[ProjectMap](t, booksGet(h, bob, "proj/map")); got.Version != 0 {
		t.Errorf("after the refusals, the map = %+v; want none saved", got)
	}
}
