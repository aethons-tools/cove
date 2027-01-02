package collabhttp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/attach"
	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/preview"
)

const (
	previewSession = "ses_" + label26
	appHost        = "app--" + label26 + "." + testDomain
	appPort        = 5173
	uiOrigin       = "https://jam.example"
)

// appTunnels is a fake Tunnels whose Open dials the test app's listener,
// recording each (actor, port) it was asked for.
type appTunnels struct {
	mu    sync.Mutex
	addr  string
	err   error
	opens []string
	// budgets records, per open, how long its ctx had left (0: no deadline).
	budgets []time.Duration
	// onOpen, when set, runs at the start of each Open (outside mu).
	onOpen func()
}

// Open is the SSH-class open; the proxy must use OpenPreview, so an Open is
// recorded as "ssh:<actor>:<port>".
func (f *appTunnels) Open(ctx context.Context, actorID string, port int32) (net.Conn, error) {
	return f.open(ctx, "ssh:"+actorID, port)
}

func (f *appTunnels) OpenPreview(ctx context.Context, actorID string, port int32) (net.Conn, error) {
	return f.open(ctx, actorID, port)
}

func (f *appTunnels) open(ctx context.Context, actorID string, port int32) (net.Conn, error) {
	if f.onOpen != nil {
		f.onOpen()
	}
	f.mu.Lock()
	f.opens = append(f.opens, fmt.Sprintf("%s:%d", actorID, port))
	var budget time.Duration
	if dl, ok := ctx.Deadline(); ok {
		budget = time.Until(dl)
	}
	f.budgets = append(f.budgets, budget)
	addr, err := f.addr, f.err
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

func (f *appTunnels) opened() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.opens...)
}

type previewHarness struct {
	h     *PreviewHandler
	auth  *previewFixture
	st    *jam.MemStore
	live  *Live
	tun   *appTunnels
	clock *testClock
	logs  *lockedWriter
	d     Deps
	ids   map[string]ident.ID
	// setExposures replaces the session's exposures.
	setExposures func([]jam.Exposure)
}

// newPreviewHarness: session ses_<label26> (project acme, role ic with
// preview: members) exposes "app" at port 5173, reached at app's listener;
// alice and bob are members, carol is not. A participant logs in with ID
// token "id-<name>"; a bearer "Bearer participant-token" is alice.
func newPreviewHarness(t *testing.T, app *httptest.Server) *previewHarness {
	t.Helper()
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := st.GetProject("acme")
	if err := st.PutRole(string(p.ID), jam.Role{Name: "ic", Collaborate: jam.CollaboratePolicy{Preview: "members"}}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]ident.ID{}
	for _, name := range []string{"alice", "bob", "carol"} {
		u, err := st.CreateUser(jam.User{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = u.ID
		if name != "carol" {
			if err := st.AddMember(p.ID, u.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.PutInstance(jam.Instance{ActorID: previewSession, Project: "acme", Role: "ic", Phase: jam.PhaseLive}); err != nil {
		t.Fatal(err)
	}
	clock := &testClock{t: time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)}
	logs := &bytes.Buffer{}
	lw := &lockedWriter{w: logs}
	log := slog.New(slog.NewTextHandler(lw, nil))
	auth := NewPreviewAuth(PreviewAuthOptions{
		Domain: testDomain,
		Port:   "8443",
		Participant: func(_ context.Context, tok string) (ident.ID, string, bool) {
			name, ok := strings.CutPrefix(tok, "id-")
			id, found := ids[name]
			return id, name, ok && found
		},
		Bearer: func(r *http.Request) (collab.Principal, string, error) {
			if r.Header.Get("Authorization") == "Bearer participant-token" {
				return collab.Principal{UserID: ids["alice"]}, "alice", nil
			}
			return collab.Principal{}, "", ErrNoCredentials
		},
		Frames:         NewFrameTickets(clock.Now),
		FrameAncestors: []string{uiOrigin},
		Now:            clock.Now,
		Log:            log,
	})
	tun := &appTunnels{}
	if app != nil {
		tun.addr = app.Listener.Addr().String()
	}
	live := NewLive()
	var mu sync.Mutex
	exps := []jam.Exposure{{Name: "app", Port: appPort}}
	d := Deps{
		Store:   st,
		Tunnels: tun,
		Now:     clock.Now,
		Log:     log,
		Live:    live,
		Exposures: func(actorID string) []jam.Exposure {
			mu.Lock()
			defer mu.Unlock()
			if actorID != previewSession {
				return nil
			}
			return append([]jam.Exposure(nil), exps...)
		},
		PreviewURL: func(actorID, name string) (string, error) { return "https://" + name + "--x." + testDomain + "/", nil },
	}
	return &previewHarness{
		h: Preview(d, auth, testDomain), auth: &previewFixture{PreviewAuth: auth, clock: clock, logs: logs},
		st: st, live: live, tun: tun, clock: clock, logs: lw, d: d, ids: ids,
		setExposures: func(e []jam.Exposure) {
			mu.Lock()
			defer mu.Unlock()
			exps = append([]jam.Exposure(nil), e...)
		},
	}
}

// lockedWriter serialises log writes from the proxy's goroutines.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (ph *previewHarness) logged() string {
	ph.logs.mu.Lock()
	defer ph.logs.mu.Unlock()
	return ph.logs.w.(*bytes.Buffer).String()
}

// login gives user a preview session on appHost and returns its cookie.
func (ph *previewHarness) login(t *testing.T, user string) *http.Cookie {
	t.Helper()
	code := ph.auth.bounce(t, "id-"+user, "", "https://"+appHost+"/", appHost)
	w := ph.auth.trade(appHost, code, "/")
	if w.Code != http.StatusFound {
		t.Fatalf("trade = %d", w.Code)
	}
	return w.Result().Cookies()[0]
}

func (ph *previewHarness) get(path string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "https://"+appHost+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	return rec
}

func (ph *previewHarness) previewEntries() []*liveEntry {
	ph.live.mu.Lock()
	defer ph.live.mu.Unlock()
	var out []*liveEntry
	for e := range ph.live.conns {
		if e.right == collab.Preview {
			out = append(out, e)
		}
	}
	return out
}

func helloApp(t *testing.T, got *http.Header) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			mu.Lock()
			*got = r.Header.Clone()
			mu.Unlock()
		}
		fmt.Fprint(w, "hello from the app")
	}))
	t.Cleanup(app.Close)
	return app
}

func TestPreviewStripsJamCredentials(t *testing.T) {
	var got http.Header
	app := helloApp(t, &got)
	ph := newPreviewHarness(t, app)
	sess := ph.login(t, "alice")
	req := httptest.NewRequest("GET", "https://"+appHost+"/x", nil)
	req.Header.Set("Cookie", "theme=dark; "+PreviewCookie+"="+sess.Value+"; jam_preview=stale; __Host-jam_preview_login=nonce; other=1")
	req.Header.Set("X-Jam-User", "forged")
	req.Header.Set("X-Jam-UI-Origins", "https://evil.example")
	req.Header.Set("Forwarded", "for=6.6.6.6;host=evil.example;proto=http")
	req.Header.Set("X-Real-IP", "6.6.6.6")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "hello from the app" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if c := got.Get("Cookie"); strings.Contains(c, "jam_preview") || strings.Contains(c, sess.Value) || !strings.Contains(c, "theme=dark") || !strings.Contains(c, "other=1") {
		t.Fatalf("app saw Cookie %q", c)
	}
	if got.Get("X-Jam-User") != "alice" || got.Get("X-Forwarded-Proto") != "https" || got.Get("X-Forwarded-Host") != appHost {
		t.Fatalf("forwarding headers %v", got)
	}
	if got.Get("Forwarded") != "" || got.Get("X-Real-IP") != "" {
		t.Fatalf("client Forwarded/X-Real-IP reached the app: %v", got)
	}
	if len(got.Values("X-Jam-User")) != 1 {
		t.Fatalf("X-Jam-User %v", got.Values("X-Jam-User"))
	}
	if v := got.Values("X-Jam-UI-Origins"); !slices.Equal(v, []string{uiOrigin}) {
		t.Fatalf("X-Jam-UI-Origins %v", v)
	}
	// A request carrying a Jam bearer has it removed.
	breq := httptest.NewRequest("GET", "https://"+appHost+"/x", nil)
	breq.Header.Set("Authorization", "Bearer participant-token")
	brec := httptest.NewRecorder()
	ph.h.ServeHTTP(brec, breq)
	if brec.Code != 200 {
		t.Fatalf("bearer: %d %q", brec.Code, brec.Body)
	}
	if got.Get("Authorization") != "" {
		t.Fatal("Jam bearer forwarded to the app")
	}
	// A cookie-authenticated request keeps the app's own Authorization.
	areq := httptest.NewRequest("GET", "https://"+appHost+"/x", nil)
	areq.AddCookie(sess)
	areq.Header.Set("Authorization", "Basic YXBwOnB3")
	ph.h.ServeHTTP(httptest.NewRecorder(), areq)
	if got.Get("Authorization") != "Basic YXBwOnB3" {
		t.Fatalf("app's own Authorization dropped: %q", got.Get("Authorization"))
	}
	// Only the session cookie reached the app as nothing at all.
	ph.get("/x", sess)
	if c := got.Get("Cookie"); c != "" {
		t.Fatalf("app saw Cookie %q", c)
	}
}

// An app cannot set (fix or toss) Jam's own cookies through the proxy.
func TestPreviewStripsJamSetCookies(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, c := range []string{
			"__Host-jam_preview=fixed; Path=/; Secure",
			"__host-JAM_PREVIEW=fixed; Path=/; Secure",
			"jam_preview=fixed",
			"__Host-jam_preview_login=fixed; Path=/; Secure",
			"__Host-jam_oauth_state=x; Path=/; Secure",
			"jam_oauth=x",
			"app_session=keep; Path=/",
			"theme=x; Domain=" + testDomain + "; Path=/",
			"t2=y; domain=.jam.example",
		} {
			w.Header().Add("Set-Cookie", c)
		}
		w.Header().Set("Clear-Site-Data", `"cookies"`)
		fmt.Fprint(w, "ok")
	}))
	defer app.Close()
	ph := newPreviewHarness(t, app)
	rec := ph.get("/", ph.login(t, "alice"))
	if rec.Code != 200 {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	want := []string{"app_session=keep; Path=/", "theme=x; Path=/", "t2=y"}
	if got := rec.Header().Values("Set-Cookie"); !slices.Equal(got, want) {
		t.Fatalf("Set-Cookie %q, want %q", got, want)
	}
	if v := rec.Header().Values("Clear-Site-Data"); len(v) != 0 {
		t.Fatalf("Clear-Site-Data %q reached the viewer", v)
	}
}

func TestPreviewNotExposedIs404(t *testing.T) {
	app := helloApp(t, nil)
	ph := newPreviewHarness(t, app)
	c := ph.login(t, "alice")
	for _, host := range []string{
		"api--" + label26 + "." + testDomain,                 // name not exposed
		"app--" + strings.Repeat("z", 26) + "." + testDomain, // no such session
		"nonsense." + testDomain,                             // not a preview host
		testDomain,
	} {
		for _, cookie := range []*http.Cookie{c, nil} {
			req := httptest.NewRequest("GET", "https://"+host+"/", nil)
			if cookie != nil {
				req.AddCookie(cookie)
			}
			req.Header.Set("Accept", "text/html")
			rec := httptest.NewRecorder()
			ph.h.ServeHTTP(rec, req)
			if rec.Code != 404 || !strings.Contains(rec.Body.String(), "nothing is exposed at this address") {
				t.Errorf("%s: %d %q", host, rec.Code, rec.Body)
			}
		}
	}
	// An instance that is not live or idled has no previews.
	_ = ph.st.PutInstance(jam.Instance{ActorID: previewSession, Project: "acme", Role: "ic", Phase: jam.PhaseTerminating})
	if rec := ph.get("/", c); rec.Code != 404 {
		t.Errorf("stopping studio: %d", rec.Code)
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("opened %d tunnels", n)
	}
}

func TestPreviewLoginHostAndReservedPaths(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	rt := "https://" + appHost + "/x"
	req := httptest.NewRequest("GET", "https://"+loginHost+"/__jam/start?return_to="+url.QueryEscape(rt)+"&bind="+strings.Repeat("0a", 32), nil)
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/__jam/auth/login?") {
		t.Fatalf("login host: %d %v", rec.Code, rec.Header())
	}
	c := ph.login(t, "alice")
	if rec := ph.get("/__jam/nope", c); rec.Code != 404 {
		t.Fatalf("/__jam/nope: %d", rec.Code)
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("a reserved path was proxied (%d opens)", n)
	}
}

func TestPreviewNoCredentials(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	req := httptest.NewRequest("GET", "https://"+appHost+"/x?y=1", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, "https://"+loginHost+"/__jam/start?return_to=") {
		t.Fatalf("%d %q", rec.Code, loc)
	}
	if rec := ph.get("/x", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-browser: %d", rec.Code)
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("opened %d tunnels", n)
	}
}

func TestPreviewRefusesWithoutRight(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	rec := ph.get("/", ph.login(t, "carol"))
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("opened %d tunnels", n)
	}
	// An unbound bearer login is 403 too, an invalid token 401.
	for err, want := range map[error]int{ErrUnbound: 403, ErrInvalidToken: 401} {
		ph.auth.o.Bearer = func(*http.Request) (collab.Principal, string, error) { return collab.Principal{}, "", err }
		req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
		req.Header.Set("Authorization", "Bearer whatever")
		rec := httptest.NewRecorder()
		ph.h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%v: %d, want %d", err, rec.Code, want)
		}
	}
}

func TestPreviewResumesPausedStudio(t *testing.T) {
	app := helloApp(t, nil)
	ph := newPreviewHarness(t, app)
	_ = ph.st.PutInstance(jam.Instance{ActorID: previewSession, Project: "acme", Role: "ic", Phase: jam.PhaseIdled})
	resumed := 0
	ph.d.Resume = func(_ context.Context, id string) error {
		resumed++
		inst, _ := ph.st.GetInstance(id)
		inst.Phase = jam.PhaseLive
		return ph.st.PutInstance(inst)
	}
	ph.d.Connected = func(string) bool { return true }
	ph.h = Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	rec := ph.get("/", ph.login(t, "alice"))
	if rec.Code != 200 || rec.Body.String() != "hello from the app" || resumed != 1 {
		t.Fatalf("%d %q resumed=%d", rec.Code, rec.Body, resumed)
	}
}

func TestPreviewDialErrorPages(t *testing.T) {
	ph := newPreviewHarness(t, nil)
	c := ph.login(t, "alice")
	for _, tc := range []struct {
		err  error
		code int
		msg  string
	}{
		{attach.ErrDialBackTimeout, 504, "studio could not open the preview (is its image current?)"},
		{attach.ErrStudioNotConnected, 503, "studio not connected"},
		{attach.ErrPortNotExposed, 404, "port not exposed (the studio does not allow port 5173)"},
		{fmt.Errorf("%w: refused", attach.ErrPortNotAnswering), 502, "the app at port 5173 is not answering"},
		{attach.ErrTooManyTunnels, 429, "too many"},
		{attach.ErrTooManyPreviewTunnels, 429, "kept for SSH"},
		{errors.New("connection refused"), 502, "the app at port 5173 is not answering"},
	} {
		ph.tun.mu.Lock()
		ph.tun.err = tc.err
		ph.tun.mu.Unlock()
		rec := ph.get("/", c)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.msg) || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("%v: %d %q", tc.err, rec.Code, rec.Body)
		}
	}
	// The app's listener is gone: the dial succeeds but nothing answers.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	ph.tun.mu.Lock()
	ph.tun.err, ph.tun.addr = nil, dead.Listener.Addr().String()
	ph.tun.mu.Unlock()
	if rec := ph.get("/", c); rec.Code != 502 || !strings.Contains(rec.Body.String(), "the app at port 5173 is not answering") {
		t.Errorf("dead app: %d %q", rec.Code, rec.Body)
	}
}

func TestPreviewDialBackTimeoutPage(t *testing.T) {
	ph := newPreviewHarness(t, nil)
	ph.tun.err = attach.ErrDialBackTimeout
	start := time.Now()
	rec := ph.get("/", ph.login(t, "alice"))
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "studio could not open the preview (is its image current?)") {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("dial-back timeout page took too long")
	}
}

// Two users' requests never share a pooled connection; one user's do.
func TestPreviewUsersNeverSharePooledConns(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	alice, bob := ph.login(t, "alice"), ph.login(t, "bob")
	for _, c := range []*http.Cookie{alice, bob, alice, bob, alice} {
		if rec := ph.get("/", c); rec.Code != 200 {
			t.Fatalf("%d %q", rec.Code, rec.Body)
		}
	}
	if n := len(ph.tun.opened()); n != 2 {
		t.Fatalf("opened %d tunnels, want one per user: %v", n, ph.tun.opened())
	}
	users := map[ident.ID]int{}
	for _, e := range ph.previewEntries() {
		if e.Session != previewSession || e.port != appPort || e.operator {
			t.Errorf("entry %+v", e)
		}
		users[e.userID]++
	}
	if len(users) != 2 || users[ph.ids["alice"]] != 1 || users[ph.ids["bob"]] != 1 {
		t.Fatalf("registered users %v", users)
	}
	if got := ph.tun.opened(); got[0] != previewSession+":5173" {
		t.Fatalf("opened %v", got)
	}
	// Preview connections are listed too, with their right.
	l := ph.live.List(previewSession)
	if len(l) != 2 || l[0].Right != "preview" || l[1].Right != "preview" {
		t.Fatalf("List = %+v", l)
	}
}

// The audit logs the first request per (session, user, name) per 10 minutes.
func TestPreviewOpenedAudit(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	c := ph.login(t, "alice")
	for range 3 {
		ph.get("/", c)
	}
	if n := strings.Count(ph.logged(), `msg="preview opened"`); n != 1 {
		t.Fatalf("%d preview opened lines: %s", n, ph.logged())
	}
	ph.clock.Add(11 * time.Minute)
	ph.get("/", c)
	logged := ph.logged()
	if n := strings.Count(logged, `msg="preview opened"`); n != 2 {
		t.Fatalf("%d preview opened lines after 11m", n)
	}
	for _, want := range []string{"user=" + string(ph.ids["alice"]), "session=" + previewSession, "name=app", "port=5173", "right=preview"} {
		if !strings.Contains(logged, want) {
			t.Errorf("audit lacks %q: %s", want, logged)
		}
	}
	if strings.Contains(logged, c.Value) {
		t.Fatal("audit leaked the session cookie")
	}
}

// wsApp is an echo "WebSocket" app: it answers Upgrade: websocket with 101
// and echoes every byte after it.
func wsApp(t *testing.T) *httptest.Server {
	t.Helper()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "want websocket", http.StatusBadRequest)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = brw.Flush()
		_, _ = io.Copy(conn, brw)
	}))
	t.Cleanup(app.Close)
	return app
}

// openWS upgrades through the proxy as cookie's user and checks a frame
// round-trips, returning the client side.
func (ph *previewHarness) openWS(t *testing.T, c *http.Cookie) (net.Conn, *bufio.Reader) {
	t.Helper()
	srv := httptest.NewServer(ph.h)
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET /ws HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nCookie: %s=%s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", appHost, appHost, c.Name, c.Value)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	fmt.Fprint(conn, "frame-1\n")
	if line, err := br.ReadString('\n'); err != nil || line != "frame-1\n" {
		t.Fatalf("echo %q %v", line, err)
	}
	return conn, br
}

func expectEOFWithin(t *testing.T, conn net.Conn, br *bufio.Reader, d time.Duration) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(d))
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("read after close: %v, want EOF", err)
	}
}

func TestPreviewWebSocketClosedOnUnexpose(t *testing.T) {
	ph := newPreviewHarness(t, wsApp(t))
	conn, br := ph.openWS(t, ph.login(t, "alice"))
	if n := ph.live.CloseUnexposed(previewSession, []int32{appPort + 1, appPort}); n != 0 {
		t.Fatalf("a still-exposed port closed %d", n)
	}
	if n := ph.live.CloseUnexposed("ses_other", nil); n != 0 {
		t.Fatalf("another session's change closed %d", n)
	}
	if n := ph.live.CloseUnexposed(previewSession, []int32{appPort + 1}); n != 1 {
		t.Fatalf("CloseUnexposed closed %d", n)
	}
	expectEOFWithin(t, conn, br, time.Second)
}

// An operator's preview connection is closed on unexpose too.
func TestPreviewOperatorClosedOnUnexpose(t *testing.T) {
	ph := newPreviewHarness(t, wsApp(t))
	ph.auth.o.Operator = func(_ context.Context, tok string) (string, time.Time, bool) {
		return "op1", time.Time{}, tok == "op-token"
	}
	code := ph.auth.bounce(t, "", "op-token", "https://"+appHost+"/", appHost)
	w := ph.auth.trade(appHost, code, "/")
	conn, br := ph.openWS(t, w.Result().Cookies()[0])
	if n := ph.live.CloseUnexposed(previewSession, nil); n != 1 {
		t.Fatalf("CloseUnexposed closed %d", n)
	}
	expectEOFWithin(t, conn, br, time.Second)
}

// An operator's preview connection runs while its token is valid; the sweep
// closes it once the token has expired, and the session no longer names it.
func TestPreviewSweepClosesExpiredOperator(t *testing.T) {
	ph := newPreviewHarness(t, wsApp(t))
	exp := ph.clock.Now().Add(time.Hour)
	ph.auth.o.Operator = func(_ context.Context, tok string) (string, time.Time, bool) { return "op1", exp, tok == "op-token" }
	code := ph.auth.bounce(t, "", "op-token", "https://"+appHost+"/", appHost)
	w := ph.auth.trade(appHost, code, "/")
	c := w.Result().Cookies()[0]
	conn, br := ph.openWS(t, c)
	if n := ph.live.Sweep(ph.st, exp.Add(-time.Second), ph.d.Log); n != 0 {
		t.Fatalf("sweep with a valid token closed %d", n)
	}
	if n := ph.live.Sweep(ph.st, exp, ph.d.Log); n != 1 {
		t.Fatalf("sweep closed %d", n)
	}
	expectEOFWithin(t, conn, br, time.Second)
	if line := ph.logged(); !strings.Contains(line, `msg="preview connection revoked"`) || !strings.Contains(line, `reason="token expired"`) {
		t.Fatalf("revoke log %q", line)
	}
	ph.clock.Set(exp)
	if _, _, err := principalOn(ph.auth.PreviewAuth, appHost, c); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("session after expiry: %v, want ErrNoCredentials", err)
	}
}

func TestPreviewSweepRevokes(t *testing.T) {
	ph := newPreviewHarness(t, wsApp(t))
	if err := ph.st.PutShareGrant(jam.ShareGrant{SessionID: previewSession, UserID: ph.ids["carol"], Rights: []string{"preview"}, ExpiresAt: ph.clock.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	conn, br := ph.openWS(t, ph.login(t, "carol"))
	if n := ph.live.Sweep(ph.st, ph.clock.Now(), ph.d.Log); n != 0 {
		t.Fatalf("sweep with a live grant closed %d", n)
	}
	if n := ph.live.Sweep(ph.st, ph.clock.Now().Add(2*time.Hour), ph.d.Log); n != 1 {
		t.Fatalf("sweep closed %d", n)
	}
	expectEOFWithin(t, conn, br, time.Second)
	logged := ph.logged()
	var line string
	for l := range strings.SplitSeq(logged, "\n") {
		if strings.Contains(l, "revoked") {
			line = l
		}
	}
	// Check the right as a field: ids and other values may contain "ssh".
	var rights []string
	for f := range strings.FieldsSeq(line) {
		if r, ok := strings.CutPrefix(f, "right="); ok {
			rights = append(rights, r)
		}
	}
	if len(rights) != 1 || rights[0] != "preview" || !strings.Contains(line, `reason="grant expired"`) ||
		!strings.Contains(line, `msg="preview connection revoked"`) {
		t.Fatalf("revoke line %q", line)
	}
}

func TestPreviewOffWithoutPreviewURL(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	c := ph.login(t, "alice")
	ph.d.PreviewURL = nil
	h := Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestStripJamCookies(t *testing.T) {
	h := http.Header{"Cookie": {"a=1; __Host-jam_preview=s; b=\"q\"", "jam_preview=x"}}
	stripJamCookies(h)
	if got := h.Values("Cookie"); len(got) != 1 || got[0] != `a=1; b="q"` {
		t.Fatalf("%q", got)
	}
	h = http.Header{"Cookie": {"__Host-jam_preview=s"}}
	stripJamCookies(h)
	if _, ok := h["Cookie"]; ok {
		t.Fatalf("%q", h)
	}
}

// countingStore counts ListInstances calls.
type countingStore struct {
	*jam.MemStore
	lists atomic.Int32
}

func (c *countingStore) ListInstances() []jam.Instance {
	c.lists.Add(1)
	return c.MemStore.ListInstances()
}

// A burst of made-up labels costs at most one store scan; rebuilds are at
// most one a second, and an unknown label is answered from memory for a while.
func TestPreviewUnknownLabelsThrottleRebuilds(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	cs := &countingStore{MemStore: ph.st}
	ph.d.Store = cs
	ph.h = Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	unknown := func(i int) string { return fmt.Sprintf("app--%026d.%s", i, testDomain) }
	hit := func(host string) int {
		rec := httptest.NewRecorder()
		ph.h.ServeHTTP(rec, httptest.NewRequest("GET", "https://"+host+"/", nil))
		return rec.Code
	}
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			if code := hit(unknown(i)); code != 404 {
				t.Errorf("unknown label %d: %d", i, code)
			}
		})
	}
	wg.Wait()
	if n := cs.lists.Load(); n != 1 {
		t.Fatalf("burst: %d ListInstances, want 1", n)
	}
	// Within the second: a further new label is not rebuilt for.
	hit(unknown(999))
	if n := cs.lists.Load(); n != 1 {
		t.Fatalf("throttled: %d ListInstances", n)
	}
	// Past the throttle, a label still in the miss cache is answered from it.
	ph.clock.Add(1500 * time.Millisecond)
	hit(unknown(1))
	if n := cs.lists.Load(); n != 1 {
		t.Fatalf("negative cache: %d ListInstances", n)
	}
	// A label not yet asked for rebuilds again; a known one never does.
	hit(unknown(1000))
	hit(appHost)
	if n := cs.lists.Load(); n != 2 {
		t.Fatalf("after throttle: %d ListInstances, want 2", n)
	}
}

func fakeJWT(claims string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(claims)) + ".c2ln"
}

// Beside a cookie session, a bearer that is Jam's — verified, or merely
// claiming Jam's issuer — is kept from the app; an app's own bearer is not.
func TestPreviewStripsJamBearerBesideCookie(t *testing.T) {
	var got http.Header
	ph := newPreviewHarness(t, helloApp(t, &got))
	ph.auth.o.BearerIssuer = "https://idp.example/"
	c := ph.login(t, "alice")
	for _, tc := range []struct {
		name, authz string
		stripped    bool
	}{
		{"valid Jam bearer", "Bearer participant-token", true},
		{"expired Jam token", "Bearer " + fakeJWT(`{"iss":"https://idp.example","exp":1}`), true},
		{"Jam issuer, lowercase scheme", "bearer " + fakeJWT(`{"iss":"https://idp.example/"}`), true},
		{"app's own JWT", "Bearer " + fakeJWT(`{"iss":"https://app.example"}`), false},
		{"app's opaque token", "Bearer app-token", false},
	} {
		got = nil
		req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
		req.AddCookie(c)
		req.Header.Set("Authorization", tc.authz)
		rec := httptest.NewRecorder()
		ph.h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %q", tc.name, rec.Code, rec.Body)
		}
		if a := got.Get("Authorization"); (a == "") != tc.stripped {
			t.Errorf("%s: app saw Authorization %q", tc.name, a)
		}
	}
}

// Access that ends while the tunnel opens (an unshare racing the request) is
// refused 403 and leaves no live connection.
func TestPreviewDialRecheckRefuses(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	carol := ph.ids["carol"]
	if err := ph.st.PutShareGrant(jam.ShareGrant{SessionID: previewSession, UserID: carol, Rights: []string{"preview"}, ExpiresAt: ph.clock.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ph.tun.onOpen = func() { _ = ph.st.RemoveShareGrant(previewSession, carol) }
	rec := ph.get("/", ph.login(t, "carol"))
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if n := len(ph.previewEntries()); n != 0 {
		t.Fatalf("%d live preview entries remain", n)
	}
}

// CONNECT (plain, or an RFC 8441 extended CONNECT) is never forwarded.
func TestPreviewRefusesConnect(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	req := httptest.NewRequest("CONNECT", appHost+":443", nil)
	req.Host = appHost
	req.Header.Set(":protocol", "websocket") // as Go's h2 server would carry an extended CONNECT
	req.AddCookie(ph.login(t, "alice"))
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || len(ph.tun.opened()) != 0 {
		t.Fatalf("%d, %d opens", rec.Code, len(ph.tun.opened()))
	}
}

// A session exposed just after another label's rebuild would 404 on the
// rebuild throttle; InvalidateLabels (the exposure fan-out's hook) lifts it.
func TestPreviewInvalidateLabels(t *testing.T) {
	ph := newPreviewHarness(t, nil)
	if _, ok := ph.h.p.actor(preview.Label(previewSession)); !ok {
		t.Fatal("known session not found")
	}
	const fresh = "ses_fresh"
	if err := ph.st.PutInstance(jam.Instance{ActorID: fresh, Project: "acme", Role: "ic", Phase: jam.PhaseLive}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ph.h.p.actor(preview.Label(fresh)); ok {
		t.Fatal("throttled rebuild should still miss")
	}
	ph.h.InvalidateLabels()
	if id, ok := ph.h.p.actor(preview.Label(fresh)); !ok || id != fresh {
		t.Fatalf("after invalidation: %q %v", id, ok)
	}
	(*PreviewHandler)(nil).InvalidateLabels() // previews off: a no-op
	Preview(Deps{}, nil, testDomain).InvalidateLabels()
}

// A refused cross-site use of the session cookie is a plain 403 — never the
// app, and never a login redirect (which a framing page could ride).
func TestPreviewCrossSiteCookieRefused(t *testing.T) {
	app := helloApp(t, nil)
	ph := newPreviewHarness(t, app)
	c := ph.login(t, "alice")
	req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
	req.AddCookie(c)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	req.Header.Set("Sec-Fetch-Mode", "no-cors")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "" {
		t.Fatalf("loc=%q", rec.Header().Get("Location"))
	}
	// Inside an iframe the refusal is the framed error page.
	wantFramedError(t, rec, http.StatusForbidden, "cross-site request refused")
	// A same-site iframe navigation ignores it (the pane of a UI sharing the
	// registrable domain, reloading without a ticket): the framed signin page.
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	rec = httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if body := rec.Body.String(); rec.Code != http.StatusUnauthorized || rec.Header().Get("Location") != "" ||
		strings.Contains(body, "hello from the app") || !strings.Contains(body, `status:"signin"`) {
		t.Fatalf("same-site iframe navigation = %d %q", rec.Code, body)
	}
	// A cross-site fetch (not an iframe) gets the plain text refusal.
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	rec = httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || strings.TrimSpace(rec.Body.String()) != "cross-site request refused" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("plain: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("%d tunnels opened for a refused request", n)
	}
}

// Pooled preview connections hold studio tunnels (shared with SSH), so idle
// ones are given back after 30 s.
func TestPreviewIdlePoolTimeout(t *testing.T) {
	ph := newPreviewHarness(t, nil)
	tr, ok := ph.h.p.rp.Transport.(*http.Transport)
	if !ok || tr.IdleConnTimeout != 30*time.Second {
		t.Fatalf("transport %T idle timeout %v, want 30s", ph.h.p.rp.Transport, tr.IdleConnTimeout)
	}
}

// frameLogin gives user a frame (pane) session on appHost through the full
// handler and returns its cookie.
func (ph *previewHarness) frameLogin(t *testing.T, user string) *http.Cookie {
	t.Helper()
	tk, err := ph.auth.o.Frames.Mint(collab.Principal{UserID: ph.ids[user]}, user, appHost, collab.Preview)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "https://"+appHost+"/__jam/frame?t="+url.QueryEscape(tk), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == FrameCookie {
			return c
		}
	}
	t.Fatalf("frame exchange = %d %v", rec.Code, rec.Header())
	return nil
}

// getFramed is a navigation inside the pane's iframe, carrying c.
func (ph *previewHarness) getFramed(path string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "https://"+appHost+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	return rec
}

// cspApp answers with its own CSP and X-Frame-Options.
func cspApp(t *testing.T) *httptest.Server {
	t.Helper()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		fmt.Fprint(w, "hello from the app")
	}))
	t.Cleanup(app.Close)
	return app
}

func TestFrameAncestorsValue(t *testing.T) {
	if got := frameAncestors([]string{"https://jam.example", "http://localhost:8090"}); got != "frame-ancestors 'self' https://jam.example http://localhost:8090" {
		t.Errorf("two origins: %q", got)
	}
	if got := frameAncestors(nil); got != "frame-ancestors 'self'" {
		t.Errorf("none: %q", got)
	}
}

// Every proxied response may be framed only by its own origin ('self', so a
// preview page can frame its own pages) and the UI origins — never by another
// preview host, so a nested frame whose ancestors include a sibling studio is
// blocked — and the app's own CSP stays beside Jam's. The login host may be
// framed by nothing.
func TestPreviewFrameAncestors(t *testing.T) {
	ph := newPreviewHarness(t, cspApp(t))
	wantCSP := "frame-ancestors 'self' " + uiOrigin
	rec := ph.get("/", ph.login(t, "alice"))
	if rec.Code != 200 {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	csp := rec.Header().Values("Content-Security-Policy")
	if len(csp) != 2 || !slices.Contains(csp, wantCSP) || !slices.Contains(csp, "default-src 'self'") {
		t.Fatalf("CSP %q", csp)
	}
	for _, v := range csp {
		if strings.Contains(v, testDomain) || strings.Contains(v, "*") {
			t.Errorf("frame-ancestors admits another preview host: %q", v)
		}
	}
	// Jam's own pages carry it too.
	if rec := ph.get("/__jam/nope", nil); rec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Errorf("reserved 404 CSP %q", rec.Header().Values("Content-Security-Policy"))
	}
	req := httptest.NewRequest("GET", "https://api--"+label26+"."+testDomain+"/", nil)
	nrec := httptest.NewRecorder()
	ph.h.ServeHTTP(nrec, req)
	if nrec.Code != 404 || nrec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Errorf("not exposed: %d CSP %q", nrec.Code, nrec.Header().Values("Content-Security-Policy"))
	}
	// The login host stays unframeable.
	lreq := httptest.NewRequest("GET", "https://"+loginHost+"/__jam/nope", nil)
	lrec := httptest.NewRecorder()
	ph.h.ServeHTTP(lrec, lreq)
	if csp := lrec.Header().Values("Content-Security-Policy"); !slices.Equal(csp, []string{"frame-ancestors 'none'"}) {
		t.Errorf("login host CSP %q", csp)
	}
	// No UI origins: only the preview's own origin may frame it.
	ph.auth.o.FrameAncestors = nil
	ph.h = Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	rec = ph.get("/", ph.login(t, "alice"))
	if csp := rec.Header().Values("Content-Security-Policy"); !slices.Contains(csp, "frame-ancestors 'self'") || len(csp) != 2 {
		t.Fatalf("no origins: CSP %q", csp)
	}
}

// The app hears the UI origins from Jam alone: none when none are set, and
// never the client's.
func TestPreviewUIOriginsHeader(t *testing.T) {
	var got http.Header
	ph := newPreviewHarness(t, helloApp(t, &got))
	ph.auth.o.FrameAncestors = []string{uiOrigin, "http://localhost:8090"}
	ph.h = Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	sess := ph.login(t, "alice")
	ph.get("/", sess)
	if v := got.Values("X-Jam-UI-Origins"); !slices.Equal(v, []string{uiOrigin + " http://localhost:8090"}) {
		t.Fatalf("two origins: X-Jam-UI-Origins %v", v)
	}
	ph.auth.o.FrameAncestors = nil
	ph.h = Preview(ph.d, ph.auth.PreviewAuth, testDomain)
	req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
	req.AddCookie(sess)
	req.Header.Set("X-Jam-UI-Origins", "https://evil.example")
	ph.h.ServeHTTP(httptest.NewRecorder(), req)
	if v := got.Values("X-Jam-UI-Origins"); len(v) != 0 {
		t.Fatalf("no origins: X-Jam-UI-Origins %v", v)
	}
}

// An app's X-Frame-Options is dropped only for the pane (frame-authenticated);
// a top-level visit keeps it.
func TestPreviewXFrameOptionsStrippedOnlyWhenFramed(t *testing.T) {
	ph := newPreviewHarness(t, cspApp(t))
	if rec := ph.get("/", ph.login(t, "alice")); rec.Code != 200 || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("top-level: %d XFO %q", rec.Code, rec.Header().Get("X-Frame-Options"))
	}
	rec := ph.getFramed("/", ph.frameLogin(t, "alice"))
	if rec.Code != 200 || rec.Body.String() != "hello from the app" {
		t.Fatalf("framed: %d %q", rec.Code, rec.Body)
	}
	if v := rec.Header().Values("X-Frame-Options"); len(v) != 0 {
		t.Fatalf("framed XFO %q", v)
	}
	// With the Lax preview cookie too (a UI sharing the registrable domain),
	// the pane's frame cookie decides: still framed, XFO still dropped.
	req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
	req.AddCookie(ph.login(t, "alice"))
	req.AddCookie(ph.frameLogin(t, "alice"))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	both := httptest.NewRecorder()
	ph.h.ServeHTTP(both, req)
	if v := both.Header().Values("X-Frame-Options"); both.Code != 200 || len(v) != 0 {
		t.Fatalf("framed with both cookies: %d XFO %q", both.Code, v)
	}
	// The two variants share a URL: caches must keep them apart.
	if v := strings.Join(rec.Header().Values("Vary"), ","); !strings.Contains(v, "Cookie") {
		t.Fatalf("framed Vary %q", v)
	}
	if csp := rec.Header().Values("Content-Security-Policy"); !slices.Contains(csp, "frame-ancestors 'self' "+uiOrigin) {
		t.Fatalf("framed CSP %q", csp)
	}
}

func wantFramedError(t *testing.T, rec *httptest.ResponseRecorder, code int, msg string) {
	t.Helper()
	body := rec.Body.String()
	if rec.Code != code || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("%d %q: %q", rec.Code, rec.Header().Get("Content-Type"), body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	for _, s := range []string{msg, `parent.postMessage({jam:"frame-error",status:` + fmt.Sprint(code) + `}, "` + uiOrigin + `")`} {
		if !strings.Contains(body, s) {
			t.Errorf("body lacks %q:\n%s", s, body)
		}
	}
}

func TestPreviewFramedNotExposed(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	req := httptest.NewRequest("GET", "https://api--"+label26+"."+testDomain+"/", nil)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	wantFramedError(t, rec, 404, notExposedMsg)
	// Unframed: the plain text page.
	req = httptest.NewRequest("GET", "https://api--"+label26+"."+testDomain+"/", nil)
	rec = httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != 404 || strings.TrimSpace(rec.Body.String()) != notExposedMsg || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("plain 404: %d %q", rec.Code, rec.Body)
	}
	// The two variants share a URL: caches must keep them apart.
	if v := rec.Header().Get("Vary"); !strings.Contains(v, "Sec-Fetch-Dest") {
		t.Errorf("plain 404 Vary %q", v)
	}
}

// An unbound bearer login inside an iframe gets the framed 403.
func TestPreviewFramedUnbound(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	ph.auth.o.Bearer = func(*http.Request) (collab.Principal, string, error) { return collab.Principal{}, "", ErrUnbound }
	req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
	req.Header.Set("Authorization", "Bearer whatever")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	wantFramedError(t, rec, http.StatusForbidden, ErrUnbound.Error())
}

// An app's 1xx (103 Early Hints) must not cost the final response Jam's
// frame-ancestors: the proxy clears the writer's headers after a 1xx.
func TestPreviewEarlyHintsKeepFrameAncestors(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", "</a.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		w.Header().Del("Link")
		fmt.Fprint(w, "hello from the app")
	}))
	t.Cleanup(app.Close)
	ph := newPreviewHarness(t, app)
	front := httptest.NewServer(ph.h)
	t.Cleanup(front.Close)
	req, _ := http.NewRequest("GET", front.URL+"/", nil)
	req.Host = appHost
	req.AddCookie(ph.login(t, "alice"))
	resp, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "hello from the app" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if csp := resp.Header.Values("Content-Security-Policy"); !slices.Equal(csp, []string{"frame-ancestors 'self' " + uiOrigin}) {
		t.Fatalf("CSP after 103: %q", csp)
	}
}

func TestPreviewFramedForbidden(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	wantFramedError(t, ph.getFramed("/", ph.frameLogin(t, "carol")), 403, "you may not use preview on this studio")
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("opened %d tunnels", n)
	}
	// A top-level refusal stays plain text.
	rec := ph.get("/", ph.login(t, "carol"))
	if rec.Code != 403 || strings.Contains(rec.Body.String(), "postMessage") || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("plain 403: %d %q", rec.Code, rec.Body)
	}
}

func TestPreviewFramedProxyErrors(t *testing.T) {
	ph := newPreviewHarness(t, nil)
	fc := ph.frameLogin(t, "alice")
	for _, tc := range []struct {
		err  error
		code int
		msg  string
	}{
		{attach.ErrDialBackTimeout, 504, "studio could not open the preview (is its image current?)"},
		{attach.ErrStudioNotConnected, 503, "studio not connected"},
		{errors.New("connection refused"), 502, "the app at port 5173 is not answering"},
	} {
		ph.tun.mu.Lock()
		ph.tun.err = tc.err
		ph.tun.mu.Unlock()
		wantFramedError(t, ph.getFramed("/", fc), tc.code, tc.msg)
	}
}

// A frame cookie arriving on a cross-site or same-site iframe navigation — an
// app in the pane redirecting or linking to another studio, or a UI reload,
// rather than a pane load with a fresh ticket — is not signed in: the framed
// login page (signin, so the pane re-mints), never the app and never a 403.
func TestPreviewFrameCookieNotHonouredFrameNavigation(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	fc := ph.frameLogin(t, "alice")
	for _, site := range []string{"cross-site", "same-site"} {
		req := httptest.NewRequest("GET", "https://"+appHost+"/", nil)
		req.AddCookie(fc)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "iframe")
		rec := httptest.NewRecorder()
		ph.h.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusUnauthorized || strings.Contains(body, "hello from the app") ||
			!strings.Contains(body, "Reopen this preview from the Jam pane") || !strings.Contains(body, `status:"signin"`) {
			t.Fatalf("%s iframe with frame cookie = %d %q", site, rec.Code, body)
		}
	}
	if n := len(ph.tun.opened()); n != 0 {
		t.Fatalf("opened %d tunnels", n)
	}
}

// A frame cookie on a top-level navigation (a browser that does not
// partition cookies) counts as no credentials: log in, not a 403.
func TestPreviewFrameCookieTopLevelLogsIn(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	fc := ph.frameLogin(t, "alice")
	req := httptest.NewRequest("GET", "https://"+appHost+"/x", nil)
	req.AddCookie(fc)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.HasPrefix(loc, "https://jam."+testDomain+"/__jam/start?") {
		t.Fatalf("top-level with frame cookie = %d %q %q", rec.Code, loc, rec.Body)
	}
}

// The realistic pane load: the exchange's landing page navigates the frame
// itself, so the follow-up is same-origin and carries the frame cookie.
func TestPreviewFramePaneLoad(t *testing.T) {
	ph := newPreviewHarness(t, helloApp(t, nil))
	tk, err := ph.auth.o.Frames.Mint(collab.Principal{UserID: ph.ids["alice"]}, "alice", appHost, collab.Preview)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "https://"+appHost+"/__jam/frame?t="+url.QueryEscape(tk), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	ph.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(rec.Body.String(), `location.replace("/")`) {
		t.Fatalf("exchange = %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	var fc *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == FrameCookie {
			fc = c
		}
	}
	if fc == nil {
		t.Fatalf("no frame cookie: %v", rec.Header())
	}
	if rec := ph.getFramed("/", fc); rec.Code != 200 || rec.Body.String() != "hello from the app" {
		t.Fatalf("follow-up = %d %q", rec.Code, rec.Body)
	}
	// Without the cookie (the browser refused it): the "cookies" page.
	rec = ph.getFramed("/", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `status:"cookies"`) {
		t.Fatalf("no cookie = %d %q", rec.Code, rec.Body)
	}
}
