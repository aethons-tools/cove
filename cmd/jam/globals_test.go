package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/cli"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/gitsource/gittest"
	"github.com/aethons-tools/cove/internal/legacynames"
)

// TestMain keeps every run's debug log file out of the real ~/.cache.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "jam-cache-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func runJamEnv(env map[string]string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, func(k string) string { return env[k] }, &out, &errb)
	return code, out.String(), errb.String()
}

func TestLogFlagsRejectUnknownValues(t *testing.T) {
	for _, args := range [][]string{
		{"--log-mode", "loud", "push", "keygen"},
		{"--log-level", "trace", "push", "keygen"},
	} {
		code, out, errs := runJam(args...)
		if code != 2 || out != "" || !strings.Contains(errs, "invalid --log-") {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
	}
}

// By default a run appends debug JSON to ~/.cache/jam/<profile>.log, the
// profile being --app's; --no-log-file writes none.
func TestLogFile(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	url, _ := configServer(t)
	if code, _, errs := runJam("config", "status", "--admin-url", url); code != 0 {
		t.Fatalf("config status: %d %s", code, errs)
	}
	b, err := os.ReadFile(filepath.Join(cache, "jam", "default.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"level":"DEBUG","msg":"jam command","command":"config"`) || !strings.Contains(string(b), `"exit":0`) {
		t.Fatalf("default.log:\n%s", b)
	}
	if fi, _ := os.Stat(filepath.Join(cache, "jam", "default.log")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("log file mode %v, want 0600", fi.Mode().Perm())
	}
	for _, args := range [][]string{{"config", "status", "--app", "work"}, {"config", "status", "-app=work"}} {
		os.Remove(filepath.Join(cache, "jam", "work.log"))
		runJam(append(args, "--admin-url", url)...)
		if _, err := os.Stat(filepath.Join(cache, "jam", "work.log")); err != nil {
			t.Fatalf("%v: no work.log: %v", args, err)
		}
	}

	off := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", off)
	if code, _, _ := runJam("--no-log-file", "config", "status", "--admin-url", url); code != 0 {
		t.Fatal("config status --no-log-file")
	}
	if _, err := os.Stat(filepath.Join(off, "jam")); !os.IsNotExist(err) {
		t.Fatalf("--no-log-file wrote %s/jam (%v)", off, err)
	}
}

// --log-level sets what reaches stderr (default info); --log-mode picks text
// (attended) or JSON (unattended), and JAM_LOG_MODE / JAM_LOG_LEVEL stand in
// for an unset flag.
func TestLogLevelAndMode(t *testing.T) {
	url, _ := configServer(t)
	_, _, errs := runJam("--no-log-file", "config", "status", "--admin-url", url)
	if errs != "" {
		t.Fatalf("info level logged the debug lines: %q", errs)
	}
	_, _, errs = runJam("--no-log-file", "--log-level", "debug", "--log-mode", "attended", "config", "status", "--admin-url", url)
	if !strings.Contains(errs, `level=DEBUG msg="jam command" command=config`) {
		t.Fatalf("attended debug: %q", errs)
	}
	_, _, errs = runJam("--no-log-file", "--log-level", "debug", "--log-mode", "unattended", "config", "status", "--admin-url", url)
	if !strings.Contains(errs, `"level":"DEBUG","msg":"jam command","command":"config"`) {
		t.Fatalf("unattended debug: %q", errs)
	}
	_, _, errs = runJamEnv(map[string]string{"JAM_LOG_LEVEL": "debug", "JAM_LOG_MODE": "unattended"}, "--no-log-file", "config", "status", "--admin-url", url)
	if !strings.Contains(errs, `"level":"DEBUG"`) {
		t.Fatalf("env debug: %q", errs)
	}
	_, _, errs = runJamEnv(map[string]string{"JAM_LOG_LEVEL": "debug"}, "--no-log-file", "--log-level", "warn", "config", "status", "--admin-url", url)
	if errs != "" {
		t.Fatalf("--log-level warn under JAM_LOG_LEVEL=debug: %q", errs)
	}
	if slog.Default().Enabled(t.Context(), slog.LevelDebug) {
		t.Fatal("a run left its logger as slog.Default")
	}
}

// Every command and subcommand answers -h with its flags (or, for a group,
// its subcommands) and exit 0. mint's subcommands are mintcmd's own.
func TestEveryCommandHasHelp(t *testing.T) {
	leaves := []string{"serve", "enroll", "revoke", "export", "import", "grant", "ungrant", "actors",
		"ssh-config", "ssh-proxy", "ssh", "login", "logout", "whoami", "mint", "update"}
	var cmds [][]string
	for _, l := range leaves {
		cmds = append(cmds, []string{l})
	}
	for group, subs := range commandGroups {
		cmds = append(cmds, strings.Fields(group))
		for _, s := range subs {
			if _, nested := commandGroups[group+" "+s]; !nested {
				cmds = append(cmds, append(strings.Fields(group), s))
			}
		}
	}
	for _, c := range cmds {
		code, out, errs := runJam(append(c, "-h")...)
		if c[0] == "ssh-proxy" { // stdout is the ssh stream
			out = errs
		}
		if code != 0 || !strings.HasPrefix(out, "Usage") && !strings.HasPrefix(out, "usage") {
			t.Errorf("jam %s -h: code=%d out=%q err=%q", strings.Join(c, " "), code, out, errs)
		}
		if subs, group := commandGroups[strings.Join(c, " ")]; group && c[0] != "mint" && !strings.Contains(out, strings.Join(subs, ", ")) {
			t.Errorf("jam %s -h lists no subcommands: %q", strings.Join(c, " "), out)
		}
	}
	if code, out, _ := runJam("push", "keygen", "-h"); code != 0 || strings.Contains(out, "private:") {
		t.Fatalf("push keygen -h made a key: %q", out)
	}
}

func TestStudioTeardownDryRun(t *testing.T) {
	store := jam.NewMemStore()
	if err := store.PutRole("default", jam.Role{Name: "guest", Scope: jam.Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := jam.NewSupervisor(store, aliveLauncher{}, "holder-test", time.Minute, 30*time.Second, nil, quiet)
	ts := httptest.NewServer(jam.NewAdminHandler(store, sup, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, quiet, nil))
	defer ts.Close()
	if code, _, errs := runJam("studio", "raise", "--admin-url", ts.URL, "--id", "w1", "--role", "guest"); code != 0 {
		t.Fatalf("raise: %s", errs)
	}
	id := store.ListInstances()[0].ActorID
	for _, ref := range []string{"w1", id} {
		code, out, errs := runJam("--dry-run", "studio", "teardown", "--admin-url", ts.URL, ref)
		if code != 0 || out != "would tear down "+id+" (name=w1 role=guest phase=live)\n" {
			t.Fatalf("dry run %s: code=%d out=%q err=%q", ref, code, out, errs)
		}
	}
	if code, out, _ := runJam("--dry-run", "cove", "teardown", "--admin-url", ts.URL, "--id", "nope"); code != 0 || !strings.Contains(out, "would tear down nope (Jam lists no such studio)") {
		t.Fatalf("dry run of an unknown studio: %d %q", code, out)
	}
	if inst := store.ListInstances(); len(inst) != 1 || inst[0].Phase != jam.PhaseLive {
		t.Fatalf("dry run tore down: %+v", inst)
	}
}

func TestRevokeDryRun(t *testing.T) {
	store := jam.NewMemStore()
	if err := store.PutRole(jam.DefaultProject, jam.Role{Name: "guest", Scope: jam.Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil))
	defer ts.Close()
	if code, _, errs := runJam("enroll", "--json", "--admin-url", ts.URL, "--id", "spider-18", "--role", "guest"); code != 0 {
		t.Fatalf("enroll: %s", errs)
	}
	code, out, errs := runJam("--dry-run", "revoke", "--admin-url", ts.URL, "--id", "spider-18")
	if code != 0 || out != "would revoke spider-18 (grants: default/guest)\n" {
		t.Fatalf("dry run: code=%d out=%q err=%q", code, out, errs)
	}
	if code, _, errs := runJam("--dry-run", "revoke", "--admin-url", ts.URL, "--id", "nobody"); code != 1 || !strings.Contains(errs, `no identity "nobody"`) {
		t.Fatalf("dry run of an unknown identity: %d %q", code, errs)
	}
	if a := store.ListActors(); len(a) != 1 || a[0].ID != "spider-18" {
		t.Fatal("dry run revoked the identity")
	}
}

// config sync --dry-run plans the followed repo, asks nothing and applies
// nothing, even with --yes.
func TestConfigSyncDryRun(t *testing.T) {
	cfgURL, _, _ := gittest.Serve(t, map[string]string{"jam/users/bob.yml": "kind: user\nversion: 1\n"})
	followed, err := gitsource.Parse(cfgURL + "//jam@main")
	cfgMust(t, err)
	url, st := configGitServer(t, followed)
	configStdin = strings.NewReader("y\n")
	t.Cleanup(func() { configStdin = os.Stdin })
	for _, args := range [][]string{{"--dry-run", "config", "sync"}, {"--dry-run", "config", "sync", "--yes"}} {
		code, out, errs := runJam(append(args, "--admin-url", url)...)
		if code != 0 || strings.Contains(out, "Apply") || !strings.Contains(out, "create  user bob\n") || !strings.HasSuffix(out, "dry run: would apply 1 change\n") {
			t.Fatalf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
	}
	if len(st.ListUsers()) != 0 {
		t.Fatal("dry run applied the config")
	}
}

// serve keeps its text log on stderr and writes no log file unless the flags
// say otherwise; --log-level still applies.
func TestServeLogDefaults(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	serve := withGlobals(cli.Command{Name: "serve", Run: func(_ []string, _ cli.Globals, _, _ io.Writer) int {
		slog.Default().Info("serving", "addr", "x")
		slog.Default().Debug("detail")
		return 0
	}}, func(string) string { return "" }, nil)
	for _, tc := range []struct {
		g    cli.Globals
		want string
	}{
		{cli.Globals{}, "level=INFO msg=serving addr=x\n"},
		{cli.Globals{LogLevel: "warn"}, ""},
		{cli.Globals{LogMode: "unattended"}, `"level":"INFO","msg":"serving","addr":"x"}` + "\n"},
	} {
		var errb bytes.Buffer
		serve.Run(nil, tc.g, io.Discard, &errb)
		if got := errb.String(); tc.want == "" && got != "" || !strings.HasSuffix(got, tc.want) {
			t.Errorf("%+v: stderr %q, want suffix %q", tc.g, got, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(cache, "jam")); !os.IsNotExist(err) {
		t.Fatalf("serve wrote a log file (%v)", err)
	}
	// A bad JAM_LOG_MODE is ignored with a warning and serve stays attended.
	serve = withGlobals(cli.Command{Name: "serve", Run: func(_ []string, _ cli.Globals, _, _ io.Writer) int {
		slog.Default().Info("serving", "addr", "x")
		return 0
	}}, func(k string) string { return map[string]string{"JAM_LOG_MODE": "loud"}[k] }, nil)
	var errb bytes.Buffer
	serve.Run(nil, cli.Globals{}, io.Discard, &errb)
	if got := errb.String(); !strings.Contains(got, `level=WARN msg="ignoring JAM_LOG_MODE: not a value its flag takes" value=loud`) ||
		!strings.HasSuffix(got, "level=INFO msg=serving addr=x\n") {
		t.Fatalf("bad JAM_LOG_MODE on serve: %q", got)
	}
}

// The run's mode and level reach the deprecation warnings too, and a bad
// JAM_LOG_* value is ignored with a warning.
func TestLogFlagsReachWarnings(t *testing.T) {
	store := jam.NewMemStore()
	ts := httptest.NewServer(jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil))
	defer ts.Close()
	if _, _, errs := runJam("--no-log-file", "--log-level", "error", "cove", "list", "--admin-url", ts.URL); errs != "" {
		t.Fatalf("--log-level error still printed: %q", errs)
	}
	_, _, errs := runJam("--no-log-file", "--log-mode", "attended", "cove", "list", "--admin-url", ts.URL)
	if !strings.HasPrefix(errs, "time=") || !strings.Contains(errs, `level=WARN msg="deprecated name: jam cove is now jam studio`) {
		t.Fatalf("attended deprecation warning: %q", errs)
	}
	_, _, errs = runJamEnv(map[string]string{"JAM_LOG_LEVEL": "loud"}, "--no-log-file", "--log-mode", "attended", "studio", "list", "--admin-url", ts.URL)
	if !strings.Contains(errs, `level=WARN msg="ignoring JAM_LOG_LEVEL: not a value its flag takes" value=loud`) {
		t.Fatalf("bad JAM_LOG_LEVEL: %q", errs)
	}
}

// An unwritable cache directory doesn't put a line on stderr at the default
// level (ssh-proxy runs on every connection).
func TestLogFileUnwritableIsQuiet(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(cache, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", cache)
	if code, _, errs := runJam("push", "keygen"); code != 0 || errs != "" {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
}

// runAs migrates the pre-rename directories through the run's logger.
func TestMigrationLogsThroughRunLogger(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	mustWrite(t, filepath.Join(cfg, legacynames.ConfigDir, "settings.yml"), "x: 1\n", 0o600)
	var out, errb bytes.Buffer
	if code := runAs("jam", []string{"--no-log-file", "--log-level", "warn", "push", "keygen"}, os.Getenv, &out, &errb); code != 0 || errb.Len() != 0 {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(cfg, "jam", "settings.yml")); err != nil {
		t.Fatalf("not migrated: %v", err)
	}
}
