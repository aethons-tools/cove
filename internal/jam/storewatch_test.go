package jam

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// failingStore fails every Lookup while err is set.
type failingStore struct {
	name string
	err  error
	vals map[string]string
}

func (f *failingStore) Name() string { return f.name }
func (f *failingStore) Kind() string { return "test" }
func (f *failingStore) Lookup(_ context.Context, name string) (secretstore.Secret, bool, error) {
	if f.err != nil {
		return secretstore.Secret{}, false, f.err
	}
	v, ok := f.vals[name]
	return secretstore.Secret{Value: []byte(v)}, ok, nil
}

func TestStoreHealthRaisesAfterThreeFailedReadsAndClears(t *testing.T) {
	tr := condition.New(condition.Options{})
	h := NewStoreHealth(func(s string) string { return "fix " + s })
	h.Attach(tr)
	st := &failingStore{name: "managed", err: errors.New("denied: sekret-in-error"), vals: map[string]string{"a": "v"}}
	r := NewStoreResolver(WatchStores(secretstore.Chain{st}, h))
	key := condition.Key("secret-store", "managed")
	for range StoreFailThreshold - 1 {
		if _, err := r.Resolve("a"); err == nil {
			t.Fatal("want the store's error")
		}
	}
	if tr.IsOpen(key) {
		t.Fatal("raised below the threshold")
	}
	_, _ = r.Resolve("a")
	c, ok := tr.Get(key)
	if !ok || c.Severity != condition.Warning || c.Fix != "fix managed" {
		t.Fatalf("condition = %+v, %v", c, ok)
	}
	if strings.Contains(c.Summary, "sekret") {
		t.Fatalf("a read error's text was copied: %q", c.Summary)
	}
	// A good read clears it, even for a name the store doesn't have.
	st.err = nil
	if _, err := r.Resolve("nobody-has-it"); err == nil || !strings.Contains(err.Error(), "managed") {
		t.Fatalf("err = %v, want it to name the stores asked", err)
	}
	if tr.IsOpen(key) {
		t.Fatal("a good read did not clear")
	}
}

// A store's failure ends the lookup: a later store never stands in.
func TestStoreResolverStopsAtAFailingStore(t *testing.T) {
	first := &failingStore{name: "managed", err: errors.New("unreachable")}
	second := &failingStore{name: "local", vals: map[string]string{"a": "local-value"}}
	if v, err := NewStoreResolver(secretstore.Chain{first, second}).Resolve("a"); err == nil || v != "" {
		t.Fatalf("Resolve = %q, %v; want the first store's error", v, err)
	}
}

func TestStoreHealthLoadErrorRaisesAtOnce(t *testing.T) {
	tr := condition.New(condition.Options{})
	h := NewStoreHealth(nil)
	// Reported before the tracker exists: held until Attach.
	h.Load("local", errors.New("credentials.yml: yaml: line 2: did not find expected key"))
	key := condition.Key("secret-store", "local")
	h.Attach(tr)
	c, ok := tr.Get(key)
	if !ok || !strings.Contains(c.Summary, "does not load") || !strings.Contains(c.Summary, "line 2") {
		t.Fatalf("condition = %+v, %v", c, ok)
	}
	// A good read doesn't clear a file that still doesn't load.
	h.Read("local", nil)
	if !tr.IsOpen(key) {
		t.Fatal("a read cleared a load failure")
	}
	h.Load("local", nil)
	if tr.IsOpen(key) {
		t.Fatal("a good load did not clear")
	}
}

// A condition reloaded from before a restart clears when its store is fine now.
func TestStoreHealthAttachClearsStaleConditions(t *testing.T) {
	tr := condition.New(condition.Options{})
	tr.Raise(condition.Condition{Key: condition.Key("secret-store", "gone"), Severity: condition.Warning, Summary: "s"})
	tr.Raise(condition.Condition{Key: condition.Key("secret-store", "bad"), Severity: condition.Warning, Summary: "s"})
	h := NewStoreHealth(nil)
	h.Load("bad", errors.New("no"))
	h.Attach(tr)
	if tr.IsOpen(condition.Key("secret-store", "gone")) || !tr.IsOpen(condition.Key("secret-store", "bad")) {
		t.Fatalf("open = %v", tr.OpenKeys("secret-store"))
	}
}

// The broker reads the current value at each use: an edit to the credentials
// file reaches the next request once the store checks the file again, without
// a restart.
func TestBrokerPicksUpACredentialsFileEdit(t *testing.T) {
	var gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		io.WriteString(w, "ok")
	}))
	defer up.Close()

	path := filepath.Join(t.TempDir(), "credentials.yml")
	write := func(body string, mod time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	write("credentials:\n  real: { value: OLD-CRED }\n", start)
	now := start
	h := NewStoreHealth(nil)
	chain, err := secretstore.Open([]secretstore.Config{{Name: "local", Kind: "file", Path: path}},
		secretstore.Deps{Runner: &runner.Fake{}, Report: h.Load, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	creds := NewWatchedResolver(NewStoreResolver(WatchStores(chain, h)), nil, nil)

	store := NewMemStore()
	tok, _ := MintToken()
	if err := store.PutRole(DefaultProject, Role{Name: "guest", Scope: Scope{Destinations: []string{"svc"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddActor(Actor{ID: "s", TokenHash: HashToken(tok), Grants: []Grant{{Project: DefaultProject, Role: "guest"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddDestination(Destination{Name: "svc", Endpoints: []Endpoint{{Name: "svc", Route: "/svc/", Upstream: up.URL, IdentityIn: ApplyBearer, Apply: ApplyBearer}}, CredName: "real"}); err != nil {
		t.Fatal(err)
	}
	b := NewBroker(store, creds, slog.New(slog.NewTextHandler(io.Discard, nil)))
	call := func() {
		t.Helper()
		req := httptest.NewRequest("GET", "/svc/x", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}
	}
	call()
	if gotAuth != "Bearer OLD-CRED" {
		t.Fatalf("upstream auth = %q", gotAuth)
	}
	write("credentials:\n  real: { value: NEW-CRED-ROTATED }\n", start.Add(time.Minute))
	now = now.Add(secretstore.FileCheckInterval)
	call()
	if gotAuth != "Bearer NEW-CRED-ROTATED" {
		t.Fatalf("upstream auth = %q after the edit, want the new value", gotAuth)
	}
}

// A file store's entry whose command: source fails is that credential's
// failure, not the store's: however many times it fails, secret-store:<store>
// stays down (the file loads).
func TestStoreHealthIgnoresAFileEntrysFailingSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.yml")
	if err := os.WriteFile(path, []byte("credentials:\n  bad: { command: [pass, bad] }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := condition.New(condition.Options{})
	h := NewStoreHealth(nil)
	h.Attach(tr)
	chain, err := secretstore.Open([]secretstore.Config{{Name: "local", Kind: "file", Path: path}},
		secretstore.Deps{Runner: &runner.Fake{Err: errors.New("exit 1")}, Report: h.Load})
	if err != nil {
		t.Fatal(err)
	}
	r := NewStoreResolver(WatchStores(chain, h))
	for range StoreFailThreshold + 1 {
		if _, err := r.Resolve("bad"); err == nil {
			t.Fatal("want the source's error")
		}
	}
	if tr.IsOpen(condition.Key("secret-store", "local")) {
		t.Fatal("a failing entry raised the store's warning")
	}
}

// The warning's summary doesn't change as failures go on, so the condition
// isn't rewritten at each one.
func TestStoreHealthSummaryIsStable(t *testing.T) {
	tr := condition.New(condition.Options{})
	h := NewStoreHealth(nil)
	h.Attach(tr)
	key := condition.Key("secret-store", "managed")
	for range StoreFailThreshold {
		h.Read("managed", errors.New("down"))
	}
	first, _ := tr.Get(key)
	h.Read("managed", errors.New("down"))
	if again, _ := tr.Get(key); again.Summary != first.Summary {
		t.Fatalf("summary changed: %q, then %q", first.Summary, again.Summary)
	}
}
