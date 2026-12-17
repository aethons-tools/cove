package userui

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/notify"
)

// The viewer's app scope (metafore/books/architecture/usage/jam/app-scope.md#the-api).

// scopeEnv is the fixture with alice in proj, zeta and beta, and a project
// secret she can't see.
func scopeEnv(t *testing.T) (*env, jam.Participant) {
	t.Helper()
	e, p := fixture()
	for _, n := range []string{"zeta", "beta", "secret"} {
		if err := e.st.CreateProject(n); err != nil {
			t.Fatal(err)
		}
	}
	p.Projects = []string{"proj", "zeta", "beta"}
	return e, p
}

func getScope(t *testing.T, h http.Handler, p jam.Participant) ScopeResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, jam.WithParticipant(httptest.NewRequest("GET", "/app/user/api/scope", nil), p))
	return decodeAs[ScopeResponse](t, rec)
}

func putScope(h http.Handler, p jam.Participant, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", "/app/user/api/scope", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, jam.WithParticipant(req, p))
	return rec
}

// With no saved scope everything is in scope; projects is what alice can
// see, by name.
func TestScopeWithoutARow(t *testing.T) {
	e, p := scopeEnv(t)
	got := getScope(t, Handler(e.Deps, nil), p)
	if !got.Common || got.Hidden == nil || len(got.Hidden) != 0 {
		t.Errorf("scope = %+v, want common and hidden []", got)
	}
	if want := []string{"beta", "proj", "zeta"}; !slices.Equal(got.Projects, want) {
		t.Errorf("projects = %q, want %q", got.Projects, want)
	}
}

// A PUT keeps only the projects alice can see, once each; GET reads it back.
func TestScopePutDropsUnknownAndRepeatedNames(t *testing.T) {
	e, p := scopeEnv(t)
	h := Handler(e.Deps, nil)
	if rec := putScope(h, p, `{"common":false,"hidden":["zeta","secret","nope","zeta","beta"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if got := e.st.AppScope(p.UserID); got.Common || !slices.Equal(got.Hidden, []string{"zeta", "beta"}) {
		t.Errorf("saved scope = %+v, want common false, hidden zeta and beta", got)
	}
	got := getScope(t, h, p)
	if got.Common || !slices.Equal(got.Hidden, []string{"zeta", "beta"}) || !slices.Equal(got.Projects, []string{"beta", "proj", "zeta"}) {
		t.Errorf("scope = %+v", got)
	}
	// A project alice no longer sees leaves her scope's hidden.
	p.Projects = []string{"proj", "beta"}
	if got := getScope(t, h, p); !slices.Equal(got.Hidden, []string{"beta"}) {
		t.Errorf("hidden after leaving zeta = %q, want beta", got.Hidden)
	}
}

func TestScopePutRefusals(t *testing.T) {
	e, p := scopeEnv(t)
	h := Handler(e.Deps, nil)
	for _, body := range []string{`{"hidden":["zeta"]}`, `{}`, `{"common":null}`, `not json`} {
		if rec := putScope(h, p, body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s = %d, want 400", body, rec.Code)
		}
	}
	if got := e.st.AppScope(p.UserID); !got.Common || len(got.Hidden) != 0 {
		t.Errorf("a refused PUT saved %+v", got)
	}
	req := httptest.NewRequest("PUT", "/app/user/api/scope", strings.NewReader(`{"common":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("PUT without a participant = %d, want 403", rec.Code)
	}
}

// A PUT sends `changed` to alice's open streams, and to nobody else's.
func TestScopePutSendsChanged(t *testing.T) {
	e, p := scopeEnv(t)
	bob := p
	bob.UserID, bob.Name = "usr_01j9q3bbbbbbbbbbbbbbbbbbbb", "bob"
	h := Handler(e.Deps, nil, WithNotify(notify.NewHub(nil))) // a stream with no other change source
	// A stream subscribes before its 200, so each is listening once open.
	mine, _ := openStream(t, eventsServer(t, h, p).URL)
	other, _ := openStream(t, eventsServer(t, h, p).URL)
	bobs, _ := openStream(t, eventsServer(t, h, bob).URL)
	if rec := putScope(h, p, `{"common":true,"hidden":["zeta"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	readUntil(t, mine, "event: changed")
	readUntil(t, other, "event: changed")
	lines := make(chan string, 8)
	go func() {
		for bobs.Scan() {
			if strings.HasPrefix(bobs.Text(), "event: ") {
				lines <- bobs.Text()
			}
		}
	}()
	select {
	case l := <-lines:
		t.Fatalf("bob's stream got %q after alice's PUT", l)
	case <-time.After(200 * time.Millisecond):
	}
}
