package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/collabhttp"
	"github.com/aethons-tools/cove/internal/jam/sshca"
	"github.com/aethons-tools/cove/internal/jam/vscodeext"
)

// The operator plane serves the collaboration routes under /admin/studios/,
// behind the admin authenticator, and names the operator in the cert key-id.
func TestOperatorPlaneIssuesSSHCert(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.PutInstance(jam.Instance{ActorID: "ses_a", Project: "default", Role: "ic", Phase: jam.PhaseLive}); err != nil {
		t.Fatal(err)
	}
	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	blk, _ := ssh.MarshalPrivateKey(caPriv, "")
	ca, err := sshca.Parse(pem.EncodeToMemory(blk))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	routes := collabhttp.Routes("/admin", collabhttp.Deps{Store: st, CA: ca, Log: log, Principal: operatorPrincipal(st)})
	h := jam.NewAdminHandler(st, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, log, nil,
		jam.WithAdminRoute("GET /admin/attention", http.NotFoundHandler()),
		jam.WithAdminRoute("/admin/studios/", routes))

	userPub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewPublicKey(userPub)
	body := `{"public_key":` + strconv.Quote(string(ssh.MarshalAuthorizedKey(k))) + `}`
	req := httptest.NewRequest("POST", "/admin/studios/ses_a/ssh/cert", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var out struct{ Certificate string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(out.Certificate))
	if err != nil {
		t.Fatal(err)
	}
	if got := pk.(*ssh.Certificate).KeyId; got != "user=op:local studio=ses_a" {
		t.Fatalf("key-id %q", got)
	}

	// Off the loopback the admin authenticator refuses before the routes run.
	req = httptest.NewRequest("POST", "/admin/studios/ses_a/ssh/cert", strings.NewReader(body))
	req.RemoteAddr = "10.0.0.1:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback: %d", rec.Code)
	}
}

// operatorPrincipal carries the authenticated operator's token expiry, so what
// it opens ends then (COV-264).
func TestOperatorPrincipalCarriesExpiry(t *testing.T) {
	exp := time.Date(2027, 1, 2, 3, 0, 0, 0, time.UTC)
	r := jam.WithOperator(httptest.NewRequest("GET", "/admin/studios/ses_a/access", nil), jam.Operator{ID: "auth0|op", Expires: exp})
	p, name, err := operatorPrincipal(jam.NewMemStore())(r)
	if err != nil || name != "auth0|op" || p != (collab.Principal{Operator: "auth0|op", Expires: exp}) {
		t.Fatalf("principal %+v %q %v", p, name, err)
	}
}

// /me/studios/ mounts only with device login, an OIDC operator authenticator
// and the SSH CA; any missing piece leaves it a 404 — never an open route.
func TestMountParticipantStudios(t *testing.T) {
	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	blk, _ := ssh.MarshalPrivateKey(caPriv, "")
	ca, err := sshca.Parse(pem.EncodeToMemory(blk))
	if err != nil {
		t.Fatal(err)
	}
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": idp.URL, "jwks_uri": idp.URL + "/jwks"})
	}))
	t.Cleanup(idp.Close)
	oidcAuth, err := jam.NewOIDCAuthenticator(t.Context(), idp.URL, "https://jam.test/api", "")
	if err != nil {
		t.Fatal(err)
	}
	lc := &jam.OperatorLoginConfig{Issuer: idp.URL, ClientID: "device-cid", Scope: "openid"}
	st := jam.NewMemStore()
	for name, tc := range map[string]struct {
		lc      *jam.OperatorLoginConfig
		auth    jam.OperatorAuthenticator
		ca      *sshca.CA
		mounted bool
	}{
		"all set":         {lc, oidcAuth, ca, true},
		"no device login": {nil, oidcAuth, ca, true},
		"loopback auth":   {lc, jam.LoopbackAuthenticator{}, ca, true},
		"no SSH CA":       {lc, oidcAuth, nil, false},
	} {
		meMux := http.NewServeMux()
		called := false
		got := mountParticipantStudios(meMux, tc.lc, tc.auth, tc.ca, st, slog.New(slog.DiscardHandler), func(p func(*http.Request) (collab.Principal, string, error)) http.Handler {
			called = true
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The mounted principal is the bearer: no header is no credentials.
				if _, _, err := p(r); errors.Is(err, collabhttp.ErrNoCredentials) {
					w.WriteHeader(http.StatusUnauthorized)
				}
			})
		})
		rec := httptest.NewRecorder()
		meMux.ServeHTTP(rec, httptest.NewRequest("GET", "/me/studios/ses_a/ssh", nil))
		wantCode := http.StatusNotFound
		if tc.mounted {
			wantCode = http.StatusUnauthorized
		}
		if got != tc.mounted || called != tc.mounted || rec.Code != wantCode {
			t.Errorf("%s: mounted=%v called=%v code=%d, want mounted=%v code=%d", name, got, called, rec.Code, tc.mounted, wantCode)
		}
	}
}

// /me/studios takes an app token or, when device login is set, a
// participant ID token: a JWT-shaped bearer goes to the ID-token check.
func TestParticipantStudiosBearerDispatch(t *testing.T) {
	var saw string
	named := func(tag string) func(*http.Request) (collab.Principal, string, error) {
		return func(*http.Request) (collab.Principal, string, error) {
			saw = tag
			return collab.Principal{}, tag, nil
		}
	}
	req := func(hdr string) *http.Request {
		r := httptest.NewRequest("GET", "/me/studios/x/ssh", nil)
		if hdr != "" {
			r.Header.Set("Authorization", hdr)
		}
		return r
	}
	both := participantStudiosBearer(named("app"), named("id"))
	for hdr, want := range map[string]string{
		"Bearer aaa.bbb.ccc":      "id",
		"bearer aaa.bbb.ccc":      "id",
		"Bearer opaque-app-token": "app",
		"Bearer a.b":              "app",
		"Bearer a.b.c.d":          "app",
		"":                        "app",
		"Basic dXNlcjpwYXNz":      "app",
	} {
		saw = ""
		if _, _, err := both(req(hdr)); err != nil || saw != want {
			t.Errorf("%q: went to %q (err %v), want %q", hdr, saw, err, want)
		}
	}
	appOnly := participantStudiosBearer(named("app"), nil)
	saw = ""
	if _, _, err := appOnly(req("Bearer aaa.bbb.ccc")); !errors.Is(err, collabhttp.ErrInvalidToken) || saw != "" {
		t.Fatalf("ID token without device login: err=%v saw=%q", err, saw)
	}
	if _, _, err := appOnly(req("Bearer opaque")); err != nil || saw != "app" {
		t.Fatalf("app token: err=%v saw=%q", err, saw)
	}
}

// /me/vscode is mounted whatever the SSH CA, behind the /me bearer.
func TestMountVSCodeExtension(t *testing.T) {
	mux := http.NewServeMux()
	var deny bool
	mountVSCodeExtension(mux, vscodeext.Bundle{}, func(*http.Request) (collab.Principal, string, error) {
		if deny {
			return collab.Principal{}, "", collabhttp.ErrNoCredentials
		}
		return collab.Principal{UserID: "usr_a"}, "ada", nil
	})
	for _, tc := range []struct {
		deny bool
		path string
		code int
	}{
		{false, "/me/vscode", http.StatusOK},
		{false, "/me/vscode/jam.vsix", http.StatusNotFound}, // no bundle in this build
		{true, "/me/vscode", http.StatusUnauthorized},
		{true, "/me/vscode/jam.vsix", http.StatusUnauthorized},
	} {
		deny = tc.deny
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.code {
			t.Errorf("deny=%v %s: %d, want %d", tc.deny, tc.path, rec.Code, tc.code)
		}
	}
}
