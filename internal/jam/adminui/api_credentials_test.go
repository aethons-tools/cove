package adminui_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// fakeSecrets is a CredentialSource over in-memory stores: demands is what
// the config names, values each store's secrets.
type fakeSecrets struct {
	mu      sync.Mutex
	stores  []adminui.SecretStore
	demands map[string][]adminui.CredentialUse
	values  map[string]map[string][]string // store → name → versions
	failing map[string]string              // name → the store that fails it
	listed  []string                       // under credentials:, named by nothing else
	putErr  error
	puts    int
}

func newFakeSecrets() *fakeSecrets {
	return &fakeSecrets{
		stores: []adminui.SecretStore{
			{Name: "managed", Kind: adminui.SecretStoreGCP, Where: "acme-jam, jam-", Prefix: "jam-", Writable: true},
			{Name: "local", Kind: adminui.SecretStoreFile, Where: "/home/jam/.config/jam/credentials.yml"},
		},
		demands: map[string][]adminui.CredentialUse{
			"github-pat":      {{Kind: adminui.UseDestination, Name: "github"}, {Kind: adminui.UseRole, Name: "jam/editor"}},
			"jam-db":          {{Kind: adminui.UseServe, Name: "store-postgres.password-cred"}},
			"linear-bot":      {{Kind: adminui.UseConnection, Name: "linear-acme"}},
			"linear-don-hook": {{Kind: adminui.UseConnection, Name: "linear-don"}},
			"vertex-gcp":      {{Kind: adminui.UseDestination, Name: "vertex"}},
		},
		values: map[string]map[string][]string{
			"managed": {"github-pat": {"a", "b", "c", "d"}, "vertex-gcp": {"v"}},
			"local":   {"jam-db": {"pw"}, "linear-bot": {"tok"}, "legacy-token": {"old"}, "spare-key": {"k"}},
		},
		failing: map[string]string{},
		listed:  []string{"spare-key"},
	}
}

func (f *fakeSecrets) Stores() []adminui.SecretStore { return slices.Clone(f.stores) }

func (f *fakeSecrets) Credentials(_ context.Context, extra []string) []adminui.Credential {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := []string{}
	for n := range f.demands {
		names = append(names, n)
	}
	names = append(names, f.listed...)
	names = append(names, extra...)
	var out []adminui.Credential
	for _, n := range names {
		c := adminui.Credential{Name: n, UsedBy: f.demands[n], SinceStart: n == "jam-db", Required: slices.Contains(f.listed, n)}
		if s, ok := f.failing[n]; ok {
			c.Store, c.Failed = s, true
		} else {
			for _, s := range f.stores {
				if vs, ok := f.values[s.Name][n]; ok {
					c.Store, c.Version, c.Updated = s.Name, strconv.Itoa(len(vs)), time.Date(2026, 12, 12, 9, 14, 3, 0, time.UTC)
					break
				}
			}
		}
		out = append(out, c)
	}
	return out
}

func (f *fakeSecrets) Put(_ context.Context, store, name string, value []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts++
	if f.putErr != nil {
		return "", f.putErr
	}
	f.values[store][name] = append(f.values[store][name], string(value))
	return strconv.Itoa(len(f.values[store][name])), nil
}

type credFixture struct {
	h     http.Handler
	src   *fakeSecrets
	store jam.Store
	logs  *bytes.Buffer
}

func credentialsFixture(t *testing.T, opts ...adminui.Option) credFixture {
	t.Helper()
	src := newFakeSecrets()
	st := newStore(t)
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	h := adminui.Handler(st, log, nil, nil, anyCred, nil, append([]adminui.Option{adminui.WithCredentials(src)}, opts...)...)
	return credFixture{h: h, src: src, store: st, logs: logs}
}

func credRow(t *testing.T, rows []adminui.CredentialRow, name string) adminui.CredentialRow {
	t.Helper()
	i := slices.IndexFunc(rows, func(r adminui.CredentialRow) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("no row %q in %+v", name, rows)
	}
	return rows[i]
}

func TestCredentialsList(t *testing.T) {
	conds := condition.New(condition.Options{})
	conds.Raise(condition.Condition{Key: condition.Key("secret-store", "local"), Severity: condition.Warning, Summary: "credentials file doesn't load", Fix: "fix its YAML"})
	f := credentialsFixture(t, adminui.WithConditions(conds, ""))
	f.src.stores[1].FileMissing = true
	f.src.failing["vertex-gcp"] = "managed"
	if err := f.store.AddCredentialName("sentry-token"); err != nil {
		t.Fatal(err)
	}
	f.src.values["managed"]["sentry-token"] = []string{"s"}

	var got adminui.CredentialsResponse
	if rec := apiDo(t, f.h, "GET", "/app/admin/api/credentials", nil, &got); rec.Code != 200 {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	if len(got.Stores) != 2 || got.Stores[0].Name != "managed" || !got.Stores[0].Writable || got.Stores[0].Condition != nil {
		t.Errorf("stores = %+v", got.Stores)
	}
	if c := got.Stores[1].Condition; c == nil || c.Summary != "credentials file doesn't load" || c.Fix != "fix its YAML" {
		t.Errorf("local's condition = %+v", c)
	}
	if got.Stores[0].FileMissing || !got.Stores[1].FileMissing {
		t.Errorf("file_missing = %v, %v; want false, true", got.Stores[0].FileMissing, got.Stores[1].FileMissing)
	}
	var names []string
	for _, r := range got.Credentials {
		names = append(names, r.Name)
	}
	if want := []string{"github-pat", "jam-db", "linear-bot", "linear-don-hook", "sentry-token", "spare-key", "vertex-gcp"}; !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v (sorted)", names, want)
	}
	for _, c := range []struct {
		name, status, store string
		writable            bool
	}{
		{"github-pat", "ok", "managed", true},
		{"jam-db", "ok", "local", false},         // a serve-config key names it, and a file
		{"linear-bot", "ok", "local", false},     // a file is never writable
		{"linear-don-hook", "missing", "", true}, // goes to any writable store
		{"sentry-token", "unused", "managed", true},
		{"spare-key", "ok", "local", false}, // required at startup, though nothing else names it
		{"vertex-gcp", "failing", "managed", true},
	} {
		r := credRow(t, got.Credentials, c.name)
		if r.Status != c.status || r.Store != c.store || r.Writable != c.writable {
			t.Errorf("%s = %+v, want status %s store %q writable %v", c.name, r, c.status, c.store, c.writable)
		}
	}
	gh := credRow(t, got.Credentials, "github-pat")
	if gh.Version != "4" || gh.Updated != "2026-12-12T09:14:03Z" || len(gh.UsedBy) != 2 || gh.SinceStart {
		t.Errorf("github-pat = %+v", gh)
	}
	if !credRow(t, got.Credentials, "jam-db").SinceStart {
		t.Error("jam-db isn't since_start")
	}
	if u := credRow(t, got.Credentials, "sentry-token").UsedBy; u == nil || len(u) != 0 {
		t.Errorf("sentry-token used_by = %#v, want []", u)
	}
	// No value is ever in the answer.
	rec := apiDo(t, f.h, "GET", "/app/admin/api/credentials", nil, nil)
	for _, v := range []string{`"d"`, `"pw"`, `"tok"`, "value"} {
		if strings.Contains(rec.Body.String(), v) {
			t.Errorf("the list holds %s: %s", v, rec.Body)
		}
	}
}

func TestCredentialsTreeAndSuggestions(t *testing.T) {
	f := credentialsFixture(t, adminui.WithCredentialNames("ignored"))
	var tree adminui.TreeResponse
	apiDo(t, f.h, "GET", "/app/admin/api/tree", nil, &tree)
	var labels []string
	for _, n := range tree.Nodes {
		labels = append(labels, n.Label)
	}
	if i := slices.Index(labels, "Credentials"); i < 0 || labels[i-1] != "Destinations" || tree.Nodes[i].Path != "config/credentials" {
		t.Errorf("tree = %v", labels)
	}
	if got, want := suggestions(t, f.h, "kind=credentials"), []string{"github-pat", "jam-db", "linear-bot", "linear-don-hook", "spare-key", "vertex-gcp"}; !slices.Equal(got, want) {
		t.Errorf("suggestions = %v, want %v", got, want)
	}

	// Without a source: no node, and no route.
	plain := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil)
	apiDo(t, plain, "GET", "/app/admin/api/tree", nil, &tree)
	for _, n := range tree.Nodes {
		if n.Label == "Credentials" {
			t.Error("the tree has Credentials without a source")
		}
	}
	wantErr(t, apiDo(t, plain, "GET", "/app/admin/api/credentials", nil, nil), 404, "not_found")
}

func TestCredentialSave(t *testing.T) {
	f := credentialsFixture(t)
	const secret = "s3cr3t-VALUE-xyzzy"
	var saved adminui.CredentialSaved
	if rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/github-pat", map[string]string{"store": "managed", "value": secret}, &saved); rec.Code != 200 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	if saved.Version != "5" || f.src.values["managed"]["github-pat"][4] != secret {
		t.Errorf("saved = %+v, store holds %v", saved, f.src.values["managed"]["github-pat"])
	}
	// A missing demand goes to a writable store; it isn't an added name.
	if rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/linear-don-hook", map[string]string{"store": "managed", "value": secret}, nil); rec.Code != 200 {
		t.Fatalf("save missing = %d %s", rec.Code, rec.Body)
	}
	// A new name is kept, names only, so the list shows it as unused.
	if rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/sentry-token", map[string]string{"store": "managed", "value": secret}, nil); rec.Code != 200 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	if got := f.store.AddedCredentials(); !slices.Equal(got, []string{"sentry-token"}) {
		t.Errorf("added = %v", got)
	}
	var list adminui.CredentialsResponse
	apiDo(t, f.h, "GET", "/app/admin/api/credentials", nil, &list)
	if r := credRow(t, list.Credentials, "sentry-token"); r.Status != "unused" || r.Store != "managed" || r.Version != "1" {
		t.Errorf("sentry-token = %+v", r)
	}
	logs := f.logs.String()
	if !strings.Contains(logs, `msg="ui credential saved"`) || !strings.Contains(logs, "name=github-pat store=managed version=5") {
		t.Errorf("audit log = %s", logs)
	}
	if strings.Contains(logs, secret) {
		t.Errorf("the log holds the value: %s", logs)
	}
}

func TestCredentialSaveRefusals(t *testing.T) {
	const secret = "s3cr3t-VALUE-xyzzy"
	for _, c := range []struct {
		why, name, store, value string
		status                  int
		code                    string
	}{
		{"empty value", "github-pat", "managed", "", 400, "bad_request"},
		{"value over 64 KiB", "github-pat", "managed", strings.Repeat("x", 64<<10+1), 400, "bad_request"},
		{"a name gcp can't hold", "bad.name", "managed", secret, 400, "bad_request"},
		{"a name too long for the prefix", strings.Repeat("n", 252), "managed", secret, 400, "bad_request"},
		{"a store that isn't writable", "linear-bot", "local", secret, 409, "conflict"},
		{"no such store", "github-pat", "nope", secret, 409, "conflict"},
		{"another store than the supplier", "linear-bot", "managed", secret, 409, "conflict"},
		{"a serve-config key names it", "jam-db", "managed", secret, 409, "conflict"},
		{"a name only a later store has", "legacy-token", "managed", secret, 409, "conflict"},
	} {
		t.Run(c.why, func(t *testing.T) {
			f := credentialsFixture(t)
			rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/"+c.name, map[string]string{"store": c.store, "value": c.value}, nil)
			wantErr(t, rec, c.status, c.code)
			if f.src.puts != 0 {
				t.Errorf("Put ran %d times", f.src.puts)
			}
			if len(f.store.AddedCredentials()) != 0 {
				t.Errorf("added = %v", f.store.AddedCredentials())
			}
			if strings.Contains(rec.Body.String(), secret) || strings.Contains(f.logs.String(), secret) {
				t.Errorf("the answer or the log holds the value: %s %s", rec.Body, f.logs)
			}
		})
	}

	t.Run("the store's error", func(t *testing.T) {
		f := credentialsFixture(t)
		f.src.putErr = errors.New("secret jam-github-pat: permission denied")
		rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/github-pat", map[string]string{"store": "managed", "value": secret}, nil)
		wantErr(t, rec, 502, "bad_gateway")
		if !strings.Contains(rec.Body.String(), "permission denied") || strings.Contains(rec.Body.String(), secret) || strings.Contains(f.logs.String(), secret) {
			t.Errorf("answer %s, log %s", rec.Body, f.logs)
		}
	})

	t.Run("bad JSON never quotes the body", func(t *testing.T) {
		f := credentialsFixture(t)
		rec := apiDo(t, f.h, "POST", "/app/admin/api/credentials/github-pat", map[string]any{"store": "managed", "value": []string{secret}}, nil)
		wantErr(t, rec, 400, "bad_request")
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("answer %s", rec.Body)
		}
	})
}
