package jam

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// A save that stands stores the map as written, raises the version, runs
// Check, and sends a books signal.
func TestSaveMap(t *testing.T) {
	f := newTreeMapFixture(t)
	ctx := context.Background()
	app, _ := f.h.store.GetProject("app")
	m, err := f.h.Saver().SaveMap(ctx, app, []byte(mapV2), 1)
	if err != nil || m.Version != 2 || string(m.YAML) != mapV2 || m.Map.Districts[0].ID != "b" {
		t.Fatalf("SaveMap = %+v, %v", m, err)
	}
	findings, err := f.books.TreeFindings(ctx, f.pid)
	if err != nil || len(findings) != 2 {
		t.Errorf("Check's findings = %+v, %v; want the new map's two", findings, err)
	}
	if s := signaltest.Recv(t, f.sigs); s.Books == nil || s.Books.Project != f.pid {
		t.Errorf("signal = %+v", s)
	}
}

// Each refusal is a *MapRefusal with its status and cause, stores nothing,
// and sends no signal.
func TestSaveMapRefusals(t *testing.T) {
	one := 1
	for _, c := range []struct {
		name     string
		fixture  func(*testing.T) *mapFixture
		yml      string
		version  int
		status   int
		cause    error
		text     string
		findings bool
		now      *int
	}{
		{name: "bad map", fixture: newTreeMapFixture, yml: "districts: []\n", version: 1, status: http.StatusUnprocessableEntity, text: "isn't valid", findings: true},
		{name: "stale version", fixture: newTreeMapFixture, yml: mapV2, version: 0, status: http.StatusConflict, cause: books.ErrVersion, text: "at version 1, not 0", now: &one},
		{name: "on marks", fixture: newMapFixture, yml: mapV2, version: 1, status: http.StatusConflict, cause: errNotTree, text: errNotTreeText},
		{name: "no books", fixture: func(t *testing.T) *mapFixture {
			f := newMapFixture(t)
			empty := books.NewMem(anchors.StripMarks)
			f.h.books, f.h.Trees = empty, empty
			return f
		}, yml: mapV2, version: 0, status: http.StatusNotFound, cause: books.ErrNotFound, text: "jam books put-book"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := c.fixture(t)
			app, _ := f.h.store.GetProject("app")
			_, err := f.h.Saver().SaveMap(context.Background(), app, []byte(c.yml), c.version)
			mr, ok := errors.AsType[*MapRefusal](err)
			if !ok || mr.Status != c.status || !strings.Contains(mr.Msg, c.text) {
				t.Fatalf("SaveMap = %v; want a %d refusal with %q", err, c.status, c.text)
			}
			if c.cause != nil && !errors.Is(err, c.cause) {
				t.Errorf("refusal's cause = %v; want %v", mr.Err, c.cause)
			}
			if c.findings != (len(mr.Findings) > 0) || (c.findings && mr.Findings[0].Code != "bad-map") {
				t.Errorf("findings = %+v", mr.Findings)
			}
			if (c.now == nil) != (mr.Version == nil) || (c.now != nil && *mr.Version != *c.now) {
				t.Errorf("version now = %v; want %v", mr.Version, c.now)
			}
			if m, err := f.books.Map(context.Background(), f.pid); err == nil && (string(m.YAML) != mapV1 || m.Version != 1) {
				t.Errorf("after a refusal, the map = %q at %d; want mapV1 at 1", m.YAML, m.Version)
			}
			signaltest.None(t, f.sigs, 50*time.Millisecond)
		})
	}
}
