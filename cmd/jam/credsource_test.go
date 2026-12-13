package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// fakeGCP stands in for a writable gcp store: each Put adds a version.
type fakeGCP struct {
	name string
	mu   sync.Mutex
	vals map[string][]string
}

func (f *fakeGCP) Name() string { return f.name }
func (f *fakeGCP) Kind() string { return secretstore.KindGCP }

func (f *fakeGCP) Lookup(_ context.Context, name string) (secretstore.Secret, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	vs, ok := f.vals[name]
	if !ok {
		return secretstore.Secret{}, false, nil
	}
	return secretstore.Secret{Value: []byte(vs[len(vs)-1]), Version: strconv.Itoa(len(vs)), Updated: time.Unix(1, 0)}, true, nil
}

func (f *fakeGCP) Put(_ context.Context, name string, value []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vals[name] = append(f.vals[name], string(value))
	return strconv.Itoa(len(f.vals[name])), nil
}

// The Credentials page over serve's stores, end to end: it lists a gcp and
// a file store and every demand, a save to the writable store reaches the
// broker's resolver at its next use, and a name a serve-config key names
// can't be saved.
func TestCredentialsPageOverServeStores(t *testing.T) {
	path := writeCredFile(t, "credentials:\n  jam-db: { value: pw }\n")
	cfg := serveConfig{
		SecretStores: []secretstore.Config{
			{Name: "managed", Kind: secretstore.KindGCP, Project: "acme-jam", Prefix: "jam-", Writable: true},
			{Name: "local", Kind: secretstore.KindFile, Path: path},
		},
		Credentials:   map[string]credSpec{"jam-db": {}},
		StorePostgres: &storePostgresConfig{PasswordCred: "jam-db"},
	}
	file, err := secretstore.New(cfg.SecretStores[1], secretstore.Deps{Runner: &runner.Fake{}})
	if err != nil {
		t.Fatal(err)
	}
	health := jam.NewStoreHealth(nil)
	stores := jam.WatchStores(secretstore.Chain{&fakeGCP{name: "managed", vals: map[string][]string{}}, file}, health)
	st := jam.NewMemStore()
	if err := st.AddDestination(jam.Destination{Name: "github", CredName: "gh-pat"}); err != nil {
		t.Fatal(err)
	}
	h := adminui.Handler(st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, func(string) bool { return true }, nil,
		adminui.WithCredentials(newServeCredentials(cfg, st, stores)))
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rd io.Reader = http.NoBody
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		r := httptest.NewRequest(method, path, rd)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://example.com")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, appui.WithPrincipal(r, appui.Principal{Admin: true, Local: true}))
		return rec
	}
	list := func() adminui.CredentialsResponse {
		t.Helper()
		rec := do("GET", "/app/admin/api/credentials", nil)
		var got adminui.CredentialsResponse
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		return got
	}
	row := func(got adminui.CredentialsResponse, name string) adminui.CredentialRow {
		t.Helper()
		i := slices.IndexFunc(got.Credentials, func(r adminui.CredentialRow) bool { return r.Name == name })
		if i < 0 {
			t.Fatalf("no row %q in %+v", name, got.Credentials)
		}
		return got.Credentials[i]
	}

	got := list()
	if len(got.Stores) != 2 || got.Stores[0].Name != "managed" || got.Stores[0].Kind != "gcp" || !got.Stores[0].Writable ||
		got.Stores[0].Where != "acme-jam, jam-" || got.Stores[1].Name != "local" || got.Stores[1].Where != path || got.Stores[1].Writable {
		t.Fatalf("stores = %+v", got.Stores)
	}
	if r := row(got, "jam-db"); r.Store != "local" || r.Status != "ok" || !r.SinceStart || r.Writable ||
		!slices.Equal(r.UsedBy, []adminui.CredentialUse{{Kind: adminui.UseServe, Name: "store-postgres.password-cred"}}) {
		t.Errorf("jam-db = %+v", r)
	}
	if r := row(got, "gh-pat"); r.Store != "" || r.Status != "missing" || !r.Writable || r.SinceStart ||
		!slices.Equal(r.UsedBy, []adminui.CredentialUse{{Kind: adminui.UseDestination, Name: "github"}}) {
		t.Errorf("gh-pat = %+v", r)
	}

	if rec := do("POST", "/app/admin/api/credentials/gh-pat", adminui.CredentialSave{Store: "managed", Value: "tok-1"}); rec.Code != 200 {
		t.Fatalf("save gh-pat = %d %s", rec.Code, rec.Body)
	}
	if v, err := jam.NewStoreResolver(stores).Resolve("gh-pat"); err != nil || v != "tok-1" {
		t.Fatalf("the broker's next use = %q, %v", v, err)
	}
	if r := row(list(), "gh-pat"); r.Store != "managed" || r.Status != "ok" || r.Version != "1" {
		t.Errorf("gh-pat after the save = %+v", r)
	}

	// To the writable store, the serve-config key refuses it; the file
	// store isn't writable at all.
	for store, want := range map[string]string{
		"managed": "credential jam-db is named by the serve config (store-postgres.password-cred)",
		"local":   "store local isn't writable",
	} {
		rec := do("POST", "/app/admin/api/credentials/jam-db", adminui.CredentialSave{Store: store, Value: "pw2"})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("save jam-db to %s = %d %s, want 409 %q", store, rec.Code, rec.Body, want)
		}
	}
	if v, _ := jam.NewStoreResolver(stores).Resolve("jam-db"); v != "pw" {
		t.Errorf("jam-db = %q after refused saves", v)
	}
}

// A credentials: entry nothing else names is required at startup, not
// unused; the runtime.requisitioner tracker connection's credential and
// webhook-cred are read once at startup.
func TestServeCredentialsRequiredAndStartupReads(t *testing.T) {
	path := writeCredFile(t, "credentials:\n  spare: { value: s }\n  lin-tok: { value: t }\n  lin-hook: { value: h }\n")
	cfg := serveConfig{
		SecretStores: []secretstore.Config{{Name: "local", Kind: secretstore.KindFile, Path: path}},
		Credentials:  map[string]credSpec{"spare": {}},
	}
	cfg.Runtime.Requisitioner = &requisitionerConfig{TrackerTokenCred: "lin-tok"}
	file, err := secretstore.New(cfg.SecretStores[0], secretstore.Deps{Runner: &runner.Fake{}})
	if err != nil {
		t.Fatal(err)
	}
	st := jam.NewMemStore()
	if _, err := st.CreateConnection(jam.Connection{Kind: "linear", Name: "linear", CredName: "lin-tok", WebhookCred: "lin-hook"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]adminui.Credential{}
	for _, cr := range newServeCredentials(cfg, st, secretstore.Chain{file}).Credentials(context.Background(), nil) {
		got[cr.Name] = cr
	}
	if cr := got["spare"]; !cr.Required || len(cr.UsedBy) != 0 {
		t.Errorf("spare = %+v, want required", cr)
	}
	for _, n := range []string{"lin-tok", "lin-hook"} {
		if !got[n].SinceStart {
			t.Errorf("%s = %+v, want read at start", n, got[n])
		}
	}
}

// deadlineStore records each Lookup's deadline and has no name.
type deadlineStore struct{ deadlines []time.Time }

func (d *deadlineStore) Name() string { return "managed" }
func (d *deadlineStore) Kind() string { return secretstore.KindGCP }
func (d *deadlineStore) Lookup(ctx context.Context, _ string) (secretstore.Secret, bool, error) {
	dl, _ := ctx.Deadline()
	d.deadlines = append(d.deadlines, dl)
	return secretstore.Secret{}, false, nil
}

// A page load's lookups share one deadline, so a hung store holds the page
// up for StoreLookupTimeout, not that long for each name.
func TestServeCredentialsShareOneDeadline(t *testing.T) {
	cfg := serveConfig{Credentials: map[string]credSpec{"a": {}, "b": {}, "c": {}}}
	st := &deadlineStore{}
	newServeCredentials(cfg, jam.NewMemStore(), secretstore.Chain{st}).Credentials(context.Background(), nil)
	if len(st.deadlines) != 3 || st.deadlines[0].IsZero() {
		t.Fatalf("deadlines = %v", st.deadlines)
	}
	for _, d := range st.deadlines[1:] {
		if !d.Equal(st.deadlines[0]) {
			t.Fatalf("deadlines = %v, want one shared", st.deadlines)
		}
	}
}

// A file store whose file was deleted is an empty store, and the Credentials
// page says its file was not found (secret-stores.md).
func TestCredentialsPageFileNotFound(t *testing.T) {
	path := writeCredFile(t, "credentials:\n  jam-db: { value: pw }\n")
	cfg := serveConfig{SecretStores: []secretstore.Config{
		{Name: "managed", Kind: secretstore.KindGCP, Project: "acme-jam", Prefix: "jam-"},
		{Name: "local", Kind: secretstore.KindFile, Path: path},
	}}
	file, err := secretstore.New(cfg.SecretStores[1], secretstore.Deps{Runner: &runner.Fake{}})
	if err != nil {
		t.Fatal(err)
	}
	stores := jam.WatchStores(secretstore.Chain{&fakeGCP{name: "managed", vals: map[string][]string{}}, file}, jam.NewStoreHealth(nil))
	src := newServeCredentials(cfg, jam.NewMemStore(), stores)
	if got := src.Stores(); got[0].FileMissing || got[1].FileMissing {
		t.Fatalf("stores = %+v, want no file missing", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	file.(*secretstore.File).Check()
	if got := src.Stores(); got[0].FileMissing || !got[1].FileMissing {
		t.Fatalf("stores = %+v, want local's file missing", got)
	}
}
