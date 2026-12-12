package secretstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/usersecret"
)

// clock is a settable test clock.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// reports records Deps.Report calls.
type reports struct{ errs []error }

func (r *reports) report(store string, err error) {
	if store != "local" {
		panic("report for store " + store)
	}
	r.errs = append(r.errs, err)
}

func writeFile(t *testing.T, path, body string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func newTestFile(t *testing.T, body string) (*File, string, *clock, *reports, *runner.Fake) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.yml")
	writeFile(t, path, body, time.Unix(1_000_000, 0))
	clk := &clock{t: time.Unix(2_000_000, 0)}
	rep := &reports{}
	fake := &runner.Fake{}
	s, err := New(Config{Name: "local", Kind: KindFile, Path: path},
		Deps{Runner: fake, Report: rep.report, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	return s.(*File), path, clk, rep, fake
}

func lookup(t *testing.T, s Store, name string) (string, bool) {
	t.Helper()
	sec, ok, err := s.Lookup(context.Background(), name)
	if err != nil {
		t.Fatalf("Lookup(%s): %v", name, err)
	}
	return string(sec.Value), ok
}

func TestFileLookupSources(t *testing.T) {
	f, _, _, _, fake := newTestFile(t, `
global:
  shared: {value: "g-val"}
credentials:
  lit: {value: "lit-val"}
  cmd: {command: ["pass", "show", "x"]}
  glob: {global: shared}
`)
	if v, ok := lookup(t, f, "lit"); !ok || v != "lit-val" {
		t.Fatalf("lit = %q, %v", v, ok)
	}
	if v, ok := lookup(t, f, "glob"); !ok || v != "g-val" {
		t.Fatalf("glob = %q, %v", v, ok)
	}
	fake.Outputs = []runner.FakeResult{{Stdout: "cmd-val\n"}}
	if v, ok := lookup(t, f, "cmd"); !ok || v != "cmd-val" {
		t.Fatalf("cmd = %q, %v", v, ok)
	}
	if len(fake.Calls) != 1 || fake.Calls[0].Name != "pass" {
		t.Fatalf("calls = %+v", fake.Calls)
	}
	if _, ok := lookup(t, f, "absent"); ok {
		t.Fatal("absent: ok true")
	}
}

func TestFileLookupCommandRunsEachUse(t *testing.T) {
	f, _, _, _, fake := newTestFile(t, `credentials: {cmd: {command: [tok]}}`)
	fake.Outputs = []runner.FakeResult{{Stdout: "one"}, {Stdout: "two"}}
	if v, _ := lookup(t, f, "cmd"); v != "one" {
		t.Fatalf("first = %q", v)
	}
	if v, _ := lookup(t, f, "cmd"); v != "two" {
		t.Fatalf("second = %q", v)
	}
}

func TestFileLookupCommandError(t *testing.T) {
	f, _, _, _, fake := newTestFile(t, `credentials: {cmd: {command: [tok]}}`)
	fake.Outputs = []runner.FakeResult{{Err: errors.New("exit 1")}}
	_, ok, err := f.Lookup(context.Background(), "cmd")
	if err == nil || ok {
		t.Fatalf("ok %v, err %v; want an error", ok, err)
	}
}

func TestFileLookupMint(t *testing.T) {
	body := `
minters: {gh: {github: {app-id: "1", install-id: "2", app-key: {value: /k.pem}}}}
credentials: {tok: {mint: gh}}
`
	f, _, _, _, _ := newTestFile(t, body)
	if _, _, err := f.Lookup(context.Background(), "tok"); err == nil {
		t.Fatal("mint without Deps.Mint: want an error")
	}
}

func TestFileReloadsOnChangeAfterInterval(t *testing.T) {
	f, path, clk, rep, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)
	writeFile(t, path, `credentials: {a: {value: "v2"}, b: {value: "new"}}`, time.Unix(1_000_100, 0))

	clk.advance(FileCheckInterval - time.Second)
	if v, _ := lookup(t, f, "a"); v != "v1" {
		t.Fatalf("before the interval: a = %q, want v1", v)
	}
	clk.advance(time.Second)
	if v, _ := lookup(t, f, "a"); v != "v2" {
		t.Fatalf("after the interval: a = %q, want v2", v)
	}
	if v, ok := lookup(t, f, "b"); !ok || v != "new" {
		t.Fatalf("b = %q, %v", v, ok)
	}
	if len(rep.errs) != 0 {
		t.Fatalf("reports = %v", rep.errs)
	}
}

func TestFileReloadsOnSizeChangeAlone(t *testing.T) {
	f, path, clk, _, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)
	// Same modification time, different size.
	writeFile(t, path, `credentials: {a: {value: "v222"}}`, time.Unix(1_000_000, 0))
	clk.advance(FileCheckInterval)
	if v, _ := lookup(t, f, "a"); v != "v222" {
		t.Fatalf("a = %q, want v222", v)
	}
}

func TestFileUnchangedIsNotReloaded(t *testing.T) {
	f, path, clk, _, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)
	// Same modification time and size: the check doesn't load it.
	writeFile(t, path, `credentials: {a: {value: "v2"}}`, time.Unix(1_000_000, 0))
	clk.advance(FileCheckInterval)
	if v, _ := lookup(t, f, "a"); v != "v1" {
		t.Fatalf("a = %q, want v1", v)
	}
}

func TestFileKeepsLastGoodAndReports(t *testing.T) {
	f, path, clk, rep, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)

	// A value where a list belongs: yaml quotes the node in its error.
	writeFile(t, path, `credentials: {a: {command: "hunter2-secret"}}`, time.Unix(1_000_100, 0))
	clk.advance(FileCheckInterval)
	if v, ok := lookup(t, f, "a"); !ok || v != "v1" {
		t.Fatalf("after a bad load: a = %q, %v; want the last good v1", v, ok)
	}
	if len(rep.errs) != 1 || rep.errs[0] == nil {
		t.Fatalf("reports = %v, want one error", rep.errs)
	}
	if strings.Contains(rep.errs[0].Error(), "hunter2") {
		t.Fatalf("report carries the value: %v", rep.errs[0])
	}

	// Still broken at the next check: no second report.
	writeFile(t, path, `credentials: [`, time.Unix(1_000_200, 0))
	clk.advance(FileCheckInterval)
	if v, _ := lookup(t, f, "a"); v != "v1" {
		t.Fatalf("a = %q, want v1", v)
	}
	if len(rep.errs) != 1 {
		t.Fatalf("reports = %v, want still one", rep.errs)
	}

	// Fixed: the new contents load and the report clears.
	writeFile(t, path, `credentials: {a: {value: "v3"}}`, time.Unix(1_000_300, 0))
	clk.advance(FileCheckInterval)
	if v, _ := lookup(t, f, "a"); v != "v3" {
		t.Fatalf("a = %q, want v3", v)
	}
	if len(rep.errs) != 2 || rep.errs[1] != nil {
		t.Fatalf("reports = %v, want an error then nil", rep.errs)
	}
}

func TestFileCheckReloads(t *testing.T) {
	f, path, _, _, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)
	writeFile(t, path, `credentials: {a: {value: "v2"}}`, time.Unix(1_000_100, 0))
	f.Check()
	if v, _ := lookup(t, f, "a"); v != "v2" {
		t.Fatalf("a = %q, want v2", v)
	}
}

func TestFileRemovedIsEmpty(t *testing.T) {
	f, path, clk, rep, _ := newTestFile(t, `credentials: {a: {value: "v1"}}`)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	clk.advance(FileCheckInterval)
	if _, ok := lookup(t, f, "a"); ok {
		t.Fatal("a still supplied after the file was removed")
	}
	if len(rep.errs) != 0 {
		t.Fatalf("reports = %v", rep.errs)
	}
}

func TestFileStartupLoadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.yml")
	writeFile(t, path, `credentials: {a: {command: "hunter2-secret"}}`, time.Unix(1_000_000, 0))
	_, err := New(Config{Name: "local", Kind: KindFile, Path: path}, Deps{})
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error carries the value: %v", err)
	}
}

func TestFileDefaultPath(t *testing.T) {
	xdg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(xdg, "jam"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(xdg, "jam", "credentials.yml"), `credentials: {a: {value: "v1"}}`, time.Unix(1_000_000, 0))
	env := map[string]string{"XDG_CONFIG_HOME": xdg}
	s, err := New(Config{Name: "local", Kind: KindFile}, Deps{Getenv: func(k string) string { return env[k] }})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := lookup(t, s, "a"); v != "v1" {
		t.Fatalf("a = %q", v)
	}
}

func TestFilePathDefaults(t *testing.T) {
	env := map[string]string{"HOME": "/home/jam"}
	got := Config{}.FilePath(func(k string) string { return env[k] })
	if want := "/home/jam/.config/jam/credentials.yml"; got != want {
		t.Fatalf("FilePath = %q, want %q", got, want)
	}
}

func TestFileMintUsesFileGlobals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.yml")
	writeFile(t, path, `
global: {k: {value: "x"}}
minters: {gh: {github: {app-id: "1", install-id: "2", app-key: {value: /k.pem}}}}
credentials: {tok: {mint: gh}}
`, time.Unix(1_000_000, 0))
	fake := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "minted\n"}}}
	var gotGlobals map[string]usersecret.Source
	mint := func(g map[string]usersecret.Source) usersecret.MintExpander {
		gotGlobals = g
		return func(profile string, _ usersecret.Minter, demand string) (secret.Spec, error) {
			return secret.Spec{Name: demand, Command: []string{"jam", "mint", profile}}, nil
		}
	}
	s, err := New(Config{Name: "local", Kind: KindFile, Path: path}, Deps{Runner: fake, Mint: mint})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := lookup(t, s, "tok"); !ok || v != "minted" {
		t.Fatalf("tok = %q, %v", v, ok)
	}
	if _, ok := gotGlobals["k"]; !ok {
		t.Fatalf("Mint got globals %v", gotGlobals)
	}
}
