package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// fakeAuth0 serves discovery + device-code + a token endpoint that immediately
// returns a JWT carrying the given sub, and an ID token for it.
func fakeAuth0(t *testing.T, sub string) *httptest.Server {
	return fakeIdP(t, sub, testIDToken(sub))
}

// testIDToken is the (unsigned) ID token fakeAuth0 issues for sub.
func testIDToken(sub string) string {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	return b64(`{"alg":"RS256"}`) + "." + b64(`{"sub":"`+sub+`","aud":"cid","exp":`+strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10)+`}`) + ".idsig"
}

// fakeIdP is fakeAuth0 with the token response's id_token set to idToken
// (omitted when empty).
func fakeIdP(t *testing.T, sub, idToken string) *httptest.Server {
	t.Helper()
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	jwt := b64(`{"alg":"RS256"}`) + "." + b64(`{"sub":"`+sub+`","exp":`+strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)+`}`) + ".sig"
	return fakeIdPTokens(t, jwt, idToken, 3600)
}

// fakeIdPTokens is fakeIdP issuing the given access token, with expires_in
// omitted when zero.
func fakeIdPTokens(t *testing.T, jwt, idToken string, expiresIn int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "device_authorization_endpoint": base + "/dev", "token_endpoint": base + "/tok",
		})
	})
	mux.HandleFunc("/dev", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"device_code": "D", "user_code": "USER-CODE-1", "verification_uri_complete": base + "/act?c=1", "interval": 1, "expires_in": 600,
		})
	})
	mux.HandleFunc("/tok", func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{"access_token": jwt}
		if expiresIn != 0 {
			resp["expires_in"] = expiresIn
		}
		if idToken != "" {
			resp["id_token"] = idToken
		}
		json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base = srv.URL
	return srv
}

// jamWithLogin stands up a Jam admin API whose login-config points at the
// given issuer.
func jamWithLogin(t *testing.T, issuer string) *httptest.Server {
	return jamWithLoginScope(t, issuer, "openid")
}

// jamWithLoginScope is jamWithLogin advertising the given device scope.
func jamWithLoginScope(t *testing.T, issuer, scope string) *httptest.Server {
	t.Helper()
	store := jam.NewMemStore()
	lc := &jam.OperatorLoginConfig{Issuer: issuer, Audience: "https://jam.test/api", ClientID: "cid", Scope: scope}
	h := jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, lc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

func TestLoginCachesToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	idp := fakeAuth0(t, "auth0|alice")
	hb := jamWithLogin(t, idp.URL)

	var out, errb bytes.Buffer
	code := run([]string{"login", "--admin-url", hb.URL}, func(string) string { return "" }, &out, &errb)
	if code != 0 {
		t.Fatalf("login exit = %d, stderr=%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "USER-CODE-1") {
		t.Fatalf("login output missing user code:\n%s", out.String())
	}
	got, ok := loadToken("default")
	if !ok || got.Sub != "auth0|alice" {
		t.Fatalf("cached token = %+v ok=%v", got, ok)
	}

	// whoami prints the sub
	out.Reset()
	if code := run([]string{"whoami"}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("whoami exit = %d", code)
	}
	if !strings.Contains(out.String(), "auth0|alice") {
		t.Fatalf("whoami output = %q", out.String())
	}

	// logout clears it
	if code := run([]string{"logout"}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("logout exit = %d", code)
	}
	if _, ok := loadToken("default"); ok {
		t.Fatal("token still cached after logout")
	}
}

func TestLoginPrintsNeverForZeroExpiry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	jwt := b64(`{"alg":"RS256"}`) + "." + b64(`{"sub":"auth0|alice"}`) + ".sig"
	hb := jamWithLogin(t, fakeIdPTokens(t, jwt, "", 0).URL)

	var out, errb bytes.Buffer
	if code := run([]string{"login", "--admin-url", hb.URL}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("login exit = %d, stderr=%s", code, errb.String())
	}
	if want := "logged in as auth0|alice; token expires never\n"; !strings.HasSuffix(out.String(), want) {
		t.Fatalf("login output = %q, want it to end %q", out.String(), want)
	}
}

func TestLoginPersistsAdminURLAndScopesByApp(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	idp := fakeAuth0(t, "auth0|bob")
	hb := jamWithLogin(t, idp.URL)

	var out, errb bytes.Buffer
	if code := run([]string{"login", "--app", "prod", "--admin-url", hb.URL}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("login exit = %d, stderr=%s", code, errb.String())
	}
	// --admin-url is persisted into the prod app's settings
	if s := loadSettings("prod"); s.AdminURL != hb.URL {
		t.Fatalf("login did not persist admin-url: %+v", s)
	}
	// token is cached under the prod app, not default
	if _, ok := loadToken("prod"); !ok {
		t.Fatal("prod token not cached")
	}
	if _, ok := loadToken("default"); ok {
		t.Fatal("default app should have no token")
	}
}

func TestCommandUsesCachedTokenAsBearer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("[]"))
	}))
	defer ts.Close()

	// the default app's cached token is used for default-app commands …
	if err := saveToken("default", cachedToken{AccessToken: "CACHED-JWT", Sub: "s", Expiry: time.Now().Add(time.Hour), AdminURL: ts.URL}); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := run([]string{"destination", "list", "--admin-url", ts.URL}, func(string) string { return "" }, &out, &errb)
	if code != 0 {
		t.Fatalf("destination list exit = %d, stderr=%s", code, errb.String())
	}
	if gotAuth != "Bearer CACHED-JWT" {
		t.Fatalf("Authorization = %q, want Bearer CACHED-JWT", gotAuth)
	}

	// … but a DIFFERENT app (no token cached for it) sends nothing — per-app token
	// files are the scoping boundary, so one Jam's token never leaks to another.
	gotAuth = "sentinel"
	if code := run([]string{"destination", "list", "--app", "other", "--admin-url", ts.URL}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("destination list exit = %d, stderr=%s", code, errb.String())
	}
	if gotAuth != "" {
		t.Fatalf("Authorization = %q, want empty (the 'other' app has no cached token)", gotAuth)
	}
}

func TestEnvTokenShadowWarning(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("JAM_ADMIN_TOKEN", "ENV-TOK")
	if err := saveToken("default", cachedToken{AccessToken: "CACHED", Expiry: time.Now().Add(time.Hour), AdminURL: "http://x"}); err != nil {
		t.Fatal(err)
	}
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("[]"))
	}))
	defer ts.Close()

	var out, errb bytes.Buffer
	if code := run([]string{"destination", "list", "--admin-url", ts.URL}, os.Getenv, &out, &errb); code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errb.String())
	}
	// env wins over cache (documented precedence) …
	if gotAuth != "Bearer ENV-TOK" {
		t.Fatalf("Authorization = %q, want Bearer ENV-TOK (env overrides cache)", gotAuth)
	}
	// … but the shadowing is called out, so a stale env var isn't a silent footgun.
	if !strings.Contains(errb.String(), "JAM_ADMIN_TOKEN is set") {
		t.Fatalf("expected a shadow warning on stderr, got: %q", errb.String())
	}
}

func TestLoginNotOIDCGated(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store := jam.NewMemStore()
	// nil login config → /admin/login-config 404
	h := jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ts := httptest.NewServer(h)
	defer ts.Close()

	var out, errb bytes.Buffer
	code := run([]string{"login", "--admin-url", ts.URL}, func(string) string { return "" }, &out, &errb)
	if code != 0 {
		t.Fatalf("login against non-OIDC Jam exit = %d, want 0; stderr=%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "not OIDC-gated") {
		t.Fatalf("output = %q, want a 'not OIDC-gated' message", out.String())
	}
}

func TestLoginParticipantCachesIDTokenSeparately(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	idp := fakeAuth0(t, "auth0|alice")
	hb := jamWithLogin(t, idp.URL)

	var out, errb bytes.Buffer
	if code := run([]string{"login", "--participant", "--admin-url", hb.URL}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("login --participant exit = %d, stderr=%s", code, errb.String())
	}
	if strings.Contains(out.String()+errb.String(), ".idsig") || strings.Contains(out.String()+errb.String(), ".sig") {
		t.Fatalf("login printed a token:\n%s%s", out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "auth0|alice") {
		t.Fatalf("output = %q, want the signed-in subject", out.String())
	}
	// The operator profile is untouched: a participant login is not an operator login.
	if _, ok := loadToken("default"); ok {
		t.Fatal("participant login cached an operator token")
	}
	got, ok := loadTokenAt(participantTokenPath("default"))
	if !ok || got.IDToken == "" || got.AccessToken != "" || got.Sub != "auth0|alice" || got.Expiry.IsZero() || got.AdminURL != hb.URL {
		t.Fatalf("participant token = %+v ok=%v", got, ok)
	}
	tok, err := resolveParticipantToken("default")
	if err != nil || tok != got.IDToken {
		t.Fatalf("resolveParticipantToken = %q, %v", tok, err)
	}

	// logout --participant clears only the participant profile.
	if err := saveToken("default", cachedToken{AccessToken: "OP", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"logout", "--participant"}, func(string) string { return "" }, &out, &errb); code != 0 {
		t.Fatalf("logout --participant exit = %d", code)
	}
	if _, err := resolveParticipantToken("default"); err == nil {
		t.Fatal("participant token still cached after logout --participant")
	}
	if _, ok := loadToken("default"); !ok {
		t.Fatal("logout --participant cleared the operator token")
	}
}

func TestLoginParticipantRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		idToken, scope, want string
	}{
		"no id token":        {"", "openid", "no ID token"},
		"scope lacks openid": {testIDToken("auth0|alice"), "offline_access", "openid"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			idp := fakeIdP(t, "auth0|alice", tc.idToken)
			hb := jamWithLoginScope(t, idp.URL, tc.scope)
			var out, errb bytes.Buffer
			if code := run([]string{"login", "--participant", "--admin-url", hb.URL}, func(string) string { return "" }, &out, &errb); code == 0 {
				t.Fatalf("login --participant exit = 0, want failure")
			}
			if !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", errb.String(), tc.want)
			}
			if _, ok := loadTokenAt(participantTokenPath("default")); ok {
				t.Fatal("a refused participant login cached a token")
			}
		})
	}
}

// writeCachedToken caches a token for sub at path, expiring at expiry.
func writeCachedToken(t *testing.T, path, sub string, expiry time.Time) {
	t.Helper()
	if err := saveTokenAt(path, cachedToken{IDToken: "x", Sub: sub, Expiry: expiry}); err != nil {
		t.Fatal(err)
	}
}

func TestWhoamiShowsCachedSignins(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	cases := []struct {
		name             string
		operator, member *time.Time
		wantCode         int
		want, notWant    []string
	}{
		{name: "operator only", operator: &future, want: []string{"operator: auth0|op (expires " + future.Format(time.RFC3339) + ")"}, notWant: []string{"member"}},
		{name: "member only", member: &future, want: []string{"member: auth0|mem (expires " + future.Format(time.RFC3339) + ")"}, notWant: []string{"operator"}},
		{name: "both", operator: &future, member: &future, want: []string{"operator: auth0|op (expires", "member: auth0|mem (expires"}},
		{name: "one expired", operator: &past, member: &future, want: []string{"operator: auth0|op (expired " + past.Format(time.RFC3339) + ")", "member: auth0|mem (expires"}},
		{name: "neither", wantCode: 1, notWant: []string{"operator", "member"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if tc.operator != nil {
				writeCachedToken(t, tokenPath("default"), "auth0|op", *tc.operator)
			}
			if tc.member != nil {
				writeCachedToken(t, participantTokenPath("default"), "auth0|mem", *tc.member)
			}
			var out, errb bytes.Buffer
			code := run([]string{"whoami"}, func(string) string { return "" }, &out, &errb)
			if code != tc.wantCode {
				t.Fatalf("whoami exit = %d, want %d; stdout=%q stderr=%q", code, tc.wantCode, out.String(), errb.String())
			}
			for _, w := range tc.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("whoami output %q missing %q", out.String(), w)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(out.String(), w) {
					t.Errorf("whoami output %q has %q", out.String(), w)
				}
			}
			if tc.wantCode != 0 && !strings.Contains(errb.String(), "not signed in") {
				t.Errorf("whoami stderr = %q, want not signed in", errb.String())
			}
		})
	}
}

func TestWhoamiNotSignedInHintNamesApp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"whoami"}, want: "run `jam login`\n"},
		{args: []string{"whoami", "--app", "prod"}, want: "run `jam login --app prod`\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			var out, errb bytes.Buffer
			if code := run(tc.args, func(string) string { return "" }, &out, &errb); code != 1 {
				t.Fatalf("exit = %d, want 1; stderr=%q", code, errb.String())
			}
			if !strings.HasSuffix(errb.String(), tc.want) {
				t.Errorf("stderr = %q, want it to end with %q", errb.String(), tc.want)
			}
		})
	}
}

func TestLoginKeepsValidSignin(t *testing.T) {
	soon := time.Now().Add(4 * time.Minute).UTC().Truncate(time.Second)
	later := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	cases := []struct {
		name        string
		participant bool
		force       bool
		cache       *cachedToken // admin_url "JAM" is replaced by the test Jam's URL
		otherKind   bool         // cache is saved at the other kind's token path
		flagSuffix  string       // appended to --admin-url
		wantKept    string       // the kept line's "as ..." part; empty: the device flow runs
	}{
		{name: "operator kept", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"},
			wantKept: "already logged in as auth0|old; token expires " + later.Format(time.RFC3339) + "; use --force to log in again"},
		{name: "participant kept", participant: true, cache: &cachedToken{IDToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"},
			wantKept: "already logged in as participant auth0|old; token expires " + later.Format(time.RFC3339) + "; use --force to log in again"},
		{name: "trailing slash", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM/"},
			wantKept: "already logged in as auth0|old"},
		{name: "trailing slashes", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM//"},
			wantKept: "already logged in as auth0|old"},
		{name: "trailing slash on flag", flagSuffix: "/", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"},
			wantKept: "already logged in as auth0|old"},
		{name: "zero expiry", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", AdminURL: "JAM"},
			wantKept: "already logged in as auth0|old; token expires never; use --force to log in again"},
		{name: "no cache"},
		{name: "another Jam", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "http://other.test"}},
		{name: "empty admin_url", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later}},
		{name: "expires within 5 minutes", cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: soon, AdminURL: "JAM"}},
		{name: "no sub", cache: &cachedToken{AccessToken: "OLD", Expiry: later, AdminURL: "JAM"}},
		{name: "no token", cache: &cachedToken{Sub: "auth0|old", Expiry: later, AdminURL: "JAM"}},
		{name: "operator force", force: true, cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"}},
		{name: "participant force", participant: true, force: true, cache: &cachedToken{IDToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"}},
		{name: "operator sign-in, participant login", participant: true, otherKind: true, cache: &cachedToken{AccessToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"}},
		{name: "participant sign-in, operator login", otherKind: true, cache: &cachedToken{IDToken: "OLD", Sub: "auth0|old", Expiry: later, AdminURL: "JAM"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			idp := fakeAuth0(t, "auth0|new")
			hb := jamWithLogin(t, idp.URL)
			calls := 0
			counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				hb.Config.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(counting.Close)

			path, otherPath := tokenPath("default"), participantTokenPath("default")
			if tc.participant {
				path, otherPath = otherPath, path
			}
			if tc.cache != nil {
				c := *tc.cache
				c.AdminURL = strings.Replace(c.AdminURL, "JAM", counting.URL, 1)
				cachePath := path
				if tc.otherKind {
					cachePath = otherPath
				}
				if err := saveTokenAt(cachePath, c); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"login", "--admin-url", counting.URL + tc.flagSuffix}
			if tc.participant {
				args = append(args, "--participant")
			}
			if tc.force {
				args = append(args, "--force")
			}
			var out, errb bytes.Buffer
			if code := run(args, func(string) string { return "" }, &out, &errb); code != 0 {
				t.Fatalf("login exit = %d, stdout=%q stderr=%q", code, out.String(), errb.String())
			}
			if s := loadSettings("default"); s.AdminURL != counting.URL+tc.flagSuffix {
				t.Fatalf("login did not persist admin-url: %+v", s)
			}
			got, _ := readCachedToken(path)
			if tc.wantKept != "" {
				if !strings.Contains(out.String(), tc.wantKept) || strings.Contains(out.String(), "USER-CODE-1") {
					t.Fatalf("output = %q, want %q and no device flow", out.String(), tc.wantKept)
				}
				if calls != 0 {
					t.Fatalf("a kept sign-in called Jam %d times", calls)
				}
				if got.Sub != "auth0|old" {
					t.Fatalf("cached token = %+v, want the kept one", got)
				}
				return
			}
			if !strings.Contains(out.String(), "USER-CODE-1") || strings.Contains(out.String(), "already logged in") {
				t.Fatalf("output = %q, want the device flow", out.String())
			}
			if got.Sub != "auth0|new" {
				t.Fatalf("cached token = %+v, want the new sign-in", got)
			}
		})
	}
}
