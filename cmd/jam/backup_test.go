package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

func newBackupServer(t *testing.T, store jam.Store) *httptest.Server {
	t.Helper()
	h := jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

func seedStore(t *testing.T) *jam.MemStore {
	t.Helper()
	s := jam.NewMemStore()
	if err := s.PutRole(jam.DefaultProject, jam.Role{Name: "guest", Scope: jam.Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddActor(jam.Actor{ID: "spider-18", TokenHash: jam.HashToken("tok"), Grants: []jam.Grant{{Project: jam.DefaultProject, Role: "guest"}}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExportImportRoundTripJSON(t *testing.T) {
	src := seedStore(t)
	srcTS := newBackupServer(t, src)

	file := filepath.Join(t.TempDir(), "backup.json")
	var out, errb bytes.Buffer
	if code := run([]string{"export", "--admin-url", srcTS.URL, file}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("export exit=%d stderr=%s", code, errb.String())
	}
	data, err := os.ReadFile(file)
	if err != nil || len(data) == 0 {
		t.Fatalf("backup file empty: %v", err)
	}

	dst := jam.NewMemStore()
	dstTS := newBackupServer(t, dst)
	out.Reset()
	errb.Reset()
	if code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("import exit=%d stderr=%s", code, errb.String())
	}
	if a, ok := dst.Lookup(jam.HashToken("tok")); !ok || a.ID != "spider-18" {
		t.Fatalf("import did not restore actor: %+v ok=%v", a, ok)
	}
}

func TestExportYAMLThenImportSniffs(t *testing.T) {
	src := seedStore(t)
	srcTS := newBackupServer(t, src)
	file := filepath.Join(t.TempDir(), "backup.yaml")
	var out, errb bytes.Buffer
	if code := run([]string{"export", "--admin-url", srcTS.URL, "--format", "yaml", file}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("export yaml exit=%d stderr=%s", code, errb.String())
	}
	data, _ := os.ReadFile(file)
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		t.Fatalf("expected YAML, got JSON-looking output: %s", data)
	}
	dst := jam.NewMemStore()
	dstTS := newBackupServer(t, dst)
	// No --format: import must sniff YAML.
	if code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("import sniff exit=%d stderr=%s", code, errb.String())
	}
	if _, ok := dst.GetRole(jam.DefaultProject, "guest"); !ok {
		t.Fatal("role not restored from YAML")
	}
}

func TestImportIntoNonEmptyFails(t *testing.T) {
	src := seedStore(t)
	srcTS := newBackupServer(t, src)
	file := filepath.Join(t.TempDir(), "backup.json")
	var out, errb bytes.Buffer
	run([]string{"export", "--admin-url", srcTS.URL, file}, func(string) string { return "" }, &out, &errb)

	dst := seedStore(t) // already has config
	dstTS := newBackupServer(t, dst)
	out.Reset()
	errb.Reset()
	code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb)
	if code == 0 {
		t.Fatalf("import into non-empty should fail; stderr=%s", errb.String())
	}
	if !bytes.Contains(errb.Bytes(), []byte("not empty")) {
		t.Fatalf("stderr should explain non-empty target: %s", errb.String())
	}
}

func TestExportTightensPermsOnExistingFile(t *testing.T) {
	src := seedStore(t)
	srcTS := newBackupServer(t, src)
	file := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"export", "--admin-url", srcTS.URL, file}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("export exit=%d stderr=%s", code, errb.String())
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("perm = %o, want 600", got)
	}
}

// A typo in a hand-edited restore file fails the import, naming the field,
// rather than importing partial config.
func TestImportRejectsUnknownField(t *testing.T) {
	for name, body := range map[string]string{
		"backup.json": `{"version": 1, "rolez": {}}`,
		"backup.yaml": "version: 1\nrolez: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			dst := jam.NewMemStore()
			dstTS := newBackupServer(t, dst)
			var out, errb bytes.Buffer
			if code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb); code == 0 {
				t.Fatal("import with an unknown field should fail")
			}
			if !bytes.Contains(errb.Bytes(), []byte("rolez")) {
				t.Fatalf("stderr should name the field: %s", errb.String())
			}
		})
	}
}

// An unknown key inside a destination entry fails the import too, naming the
// key, in JSON and YAML, flat or inside an endpoint.
func TestImportRejectsUnknownDestinationKey(t *testing.T) {
	for name, body := range map[string]string{
		"flat.json":     `{"version": 1, "destinations": [{"name": "a", "route": "/a/", "upstream": "https://a", "routez": "x"}]}`,
		"endpoint.json": `{"version": 1, "destinations": [{"name": "a", "endpoints": [{"name": "a", "route": "/a/", "routez": "x"}]}]}`,
		"flat.yaml":     "version: 1\ndestinations:\n  - name: a\n    route: /a/\n    upstream: https://a\n    routez: x\n",
		"endpoint.yaml": "version: 1\ndestinations:\n  - name: a\n    endpoints:\n      - name: a\n        route: /a/\n        routez: x\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			dstTS := newBackupServer(t, jam.NewMemStore())
			var out, errb bytes.Buffer
			if code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb); code == 0 {
				t.Fatal("import with an unknown destination key should fail")
			}
			if !bytes.Contains(errb.Bytes(), []byte("routez")) {
				t.Fatalf("stderr should name the key: %s", errb.String())
			}
		})
	}
}

// A YAML restore file with a second document fails the import rather than
// importing the first and dropping the rest.
func TestImportRejectsSecondYAMLDocument(t *testing.T) {
	file := filepath.Join(t.TempDir(), "backup.yaml")
	if err := os.WriteFile(file, []byte("version: 1\n---\nversion: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dstTS := newBackupServer(t, jam.NewMemStore())
	var out, errb bytes.Buffer
	if code := run([]string{"import", "--admin-url", dstTS.URL, file}, func(string) string { return "" }, &out, &errb); code == 0 {
		t.Fatal("import with a second YAML document should fail")
	}
	if !bytes.Contains(errb.Bytes(), []byte("second YAML document")) {
		t.Fatalf("stderr should say why: %s", errb.String())
	}
}

// A known destination still decodes strictly, in JSON and YAML alike.
func TestUnmarshalSnapshotKnownDestination(t *testing.T) {
	want := jam.Destination{Name: "a", CredName: "c", Endpoints: []jam.Endpoint{{Name: "a", Route: "/a/", Upstream: "https://a", IdentityIn: jam.ApplyBearer, Apply: jam.ApplyBearer}}}
	for _, format := range []string{"json", "yaml"} {
		data, err := marshalSnapshot(jam.ConfigSnapshot{Version: 1, Destinations: []jam.Destination{want}}, format)
		if err != nil {
			t.Fatal(err)
		}
		s, err := unmarshalSnapshot(data, "")
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if len(s.Destinations) != 1 || !reflect.DeepEqual(s.Destinations[0], want) {
			t.Fatalf("%s: destinations = %+v, want [%+v]", format, s.Destinations, want)
		}
	}
}
