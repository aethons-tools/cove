package userui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/collab"
)

// sessAPI calls /app/user/api/sessions/<path> as p (an operator when admin);
// a body is sent as JSON.
func sessAPI(t *testing.T, e *env, p jam.Participant, method, path, body string, admin bool) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/app/user/api/sessions/"+path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	Handler(e.Deps, nil).ServeHTTP(rec, asPrincipal(req, p, admin))
	return rec
}

func decodeAs[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	checkJSONHeaders(t, rec)
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAPISessionHead(t *testing.T) {
	e, p, personal, standing, _ := sessionEnv(t)
	rec := sessAPI(t, e, p, "GET", personal.ActorID, "", false)
	hd := decodeAs[SessionHead](t, rec)
	if hd.ID != personal.ActorID || hd.Kind != "personal" || hd.Role != "pair" || hd.Project != "proj" || hd.Cost != "$0.42" ||
		hd.Context != "ctx 84k / 200k · 42%" || hd.Uptime != "1h 30m" || hd.State.Text != "is idle" ||
		!hd.Ops || !hd.CanRelease || hd.CanRestart || hd.CanUpgrade {
		t.Errorf("personal head (member) = %+v", hd)
	}
	for _, k := range []string{`"canRelease":`, `"restartLabel":`, `"contextTip":`, `"state":{`, `"openAsks":`} {
		if !strings.Contains(rec.Body.String(), k) {
			t.Errorf("head JSON lacks %s: %s", k, rec.Body)
		}
	}
	op := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", standing.ActorID, "", true))
	if op.Label != "spider" || op.Kind != "standing" || !op.CanRestart || !op.CanEnd || !op.CanUpgrade || op.RestartLabel != "Restart" || op.CanRelease {
		t.Errorf("standing head (operator) = %+v", op)
	}
	// Every kind restarts (its studio, keeping the session); a personal
	// session ends by Release.
	if pop := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", true)); !pop.CanRestart || pop.CanEnd || !pop.CanRelease || pop.RestartLabel != "Restart" {
		t.Errorf("personal head (operator) = %+v", pop)
	}
}

// A Restart that moves the session to another manager, dropping its stored
// state, warns first in the operator's head, and says so in its answer.
func TestAPISessionRestartWarnsOfAMove(t *testing.T) {
	e, p, personal, _, ops := sessionEnv(t)
	const warning = "This moves the session to another manager and drops its stored state: m1 is not in role pair's placement."
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", true)); hd.RestartWarning != "" {
		t.Errorf("staying: head warning %q, want none", hd.RestartWarning)
	}
	ops.moves = map[string]string{personal.ActorID: warning}
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", false)); hd.RestartWarning != "" {
		t.Errorf("member's head warning %q, want none (operators only)", hd.RestartWarning)
	}
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", true)); hd.RestartWarning != warning {
		t.Errorf("operator's head warning %q, want %q", hd.RestartWarning, warning)
	}
	// Unaccepted (a stale head showed no warning): refused, nothing restarted.
	r := sessAPI(t, e, p, "POST", personal.ActorID+"/restart", "{}", true)
	if r.Code != http.StatusConflict || !strings.Contains(r.Body.String(), `"code":"would_move"`) || !strings.Contains(r.Body.String(), "m1 is not in role pair") || len(ops.restarted) != 0 {
		t.Errorf("unaccepted restart = %d %s, restarted %v; want 409 would_move, none", r.Code, r.Body, ops.restarted)
	}
	res := decodeAs[SessionActionResult](t, sessAPI(t, e, p, "POST", personal.ActorID+"/restart", `{"move":true}`, true))
	if res.Warning != warning || len(ops.restarted) != 1 {
		t.Errorf("restart answer %+v, restarted %v; want the warning, restarted", res, ops.restarted)
	}
}

// A session the viewer may not see answers exactly as a missing one, on
// every route.
func TestAPISessionHiddenIsUniform(t *testing.T) {
	e, _, personal, _, _ := sessionEnv(t)
	bob := jam.Participant{UserID: ident.New(ident.User), Name: "bob", Projects: []string{"proj"}}
	missing := string(ident.New(ident.Session))
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "", ""},
		{"GET", "/pane/status", ""},
		{"POST", "/release", "{}"},
		{"POST", "/interrupt", "{}"},
		{"GET", "/pane/thinking", ""},
		{"POST", "/frame", `{"name":"ide"}`},
		{"GET", "/thinking?stream=" + strings.Repeat("a", 32) + "&before=3", ""},
		{"GET", "/thinking/raw?stream=" + strings.Repeat("a", 32) + "&seq=1", ""},
		{"GET", "/timeline", ""},
	} {
		hidden := sessAPI(t, e, bob, tc.method, personal.ActorID+tc.path, tc.body, false)
		gone := sessAPI(t, e, bob, tc.method, missing+tc.path, tc.body, false)
		if hidden.Code != http.StatusNotFound || hidden.Body.String() != gone.Body.String() || !strings.Contains(hidden.Body.String(), `"code":"not_found"`) ||
			!strings.Contains(hidden.Body.String(), "no such session") {
			t.Errorf("%s %s: hidden %d %s, missing %d %s", tc.method, tc.path, hidden.Code, hidden.Body, gone.Code, gone.Body)
		}
	}
}

func TestAPISessionPane(t *testing.T) {
	e, p, personal, _, _ := sessionEnv(t)
	st := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", personal.ActorID+"/pane/status", "", false))
	want := map[string]string{}
	for _, r := range st.Status {
		want[r.Name] = r.Value
	}
	if st.Tab != "status" || want["Turns"] != "1 (1 episode)" || want["Cost"] != "$0.42" || want["Up"] != "1h 30m" {
		t.Errorf("status = %+v", st.Status)
	}
	// Previews off, and an empty Artifacts: every list is [] (types.ts says T[]).
	rec := sessAPI(t, e, p, "GET", personal.ActorID+"/pane/previews", "", false)
	if pv := decodeAs[SessionPane](t, rec); !pv.PreviewsOff {
		t.Errorf("previews = %+v, want off", pv)
	}
	for _, k := range []string{`"previews":[]`, `"boards":[]`, `"files":[]`, `"asks":[]`, `"links":[]`, `"status":[]`, `"streams":[]`} {
		if !strings.Contains(rec.Body.String(), k) {
			t.Errorf("previews JSON lacks %s: %s", k, rec.Body)
		}
	}
	for _, k := range []string{"Streams", "IDEOpen"} {
		if strings.Contains(rec.Body.String(), `"`+k+`"`) {
			t.Errorf("pane JSON carries template-only field %q", k)
		}
	}
	// Artifacts: a link from its conversation, labelled.
	home, err := e.homeCh(personal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Intercom.PostTrusted(home, intercom.Squawk{From: ident.ID(personal.ActorID), Body: "Opened https://github.com/aethons-tools/cove/pull/472"}); err != nil {
		t.Fatal(err)
	}
	art := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", personal.ActorID+"/pane/artifacts", "", false))
	if len(art.Links) != 1 || art.Links[0].Label != "cove PR #472" || art.Links[0].URL != "https://github.com/aethons-tools/cove/pull/472" {
		t.Errorf("artifacts links = %+v", art.Links)
	}
	// An unknown tab is a 404.
	for _, tab := range []string{"bogus"} {
		if rec := sessAPI(t, e, p, "GET", personal.ActorID+"/pane/"+tab, "", false); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("pane/%s = %d %s", tab, rec.Code, rec.Body)
		}
	}
}

func TestAPISessionActions(t *testing.T) {
	e, p, personal, standing, ops := sessionEnv(t)
	for _, tc := range []struct {
		inst   jam.Instance
		action string
		admin  bool
		code   int
		want   string
	}{
		{standing, "restart", false, 404, `"code":"not_found"`}, // only operators may open it
		{standing, "upgrade", false, 404, `"code":"not_found"`},
		{standing, "release", true, 403, "only the session's owner (or an operator) may release it"},
		{personal, "interrupt", false, 409, "is not available while the session is"},
		{personal, "explode", false, 404, `"code":"not_found"`},
		{personal, "release", false, 204, ""},
		{standing, "upgrade", true, 204, ""},
		{standing, "restart", true, 204, ""},
		{standing, "end", false, 404, `"code":"not_found"`},
		{personal, "end", true, 403, `"code":"forbidden"`},
		{personal, "restart", true, 204, ""},
		{standing, "end", true, 204, ""},
	} {
		rec := sessAPI(t, e, p, "POST", tc.inst.ActorID+"/"+tc.action, "{}", tc.admin)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %s (admin %v) = %d %s, want %d %s", tc.inst.Name, tc.action, tc.admin, rec.Code, rec.Body, tc.code, tc.want)
		}
		if rec.Code >= 400 {
			checkJSONHeaders(t, rec)
		}
	}
	if len(ops.torn) != 2 || ops.torn[0] != personal.ActorID || ops.torn[1] != standing.ActorID || len(ops.upgraded) != 1 ||
		len(ops.restarted) != 2 || ops.restarted[0] != standing.ActorID || ops.restarted[1] != personal.ActorID {
		t.Errorf("ops: torn %v, upgraded %v, restarted %v", ops.torn, ops.upgraded, ops.restarted)
	}
	// A command that fails upstream says so; a form post is refused.
	ops.cmdErr = errNoStream
	if rec := sessAPI(t, e, p, "POST", personal.ActorID+"/compact", "{}", false); rec.Code != http.StatusBadGateway ||
		!strings.Contains(rec.Body.String(), `"code":"action_failed"`) || !strings.Contains(rec.Body.String(), "the compact failed; see the jam log") {
		t.Errorf("failed compact = %d %s", rec.Code, rec.Body)
	}
	req := httptest.NewRequest("POST", "/app/user/api/sessions/"+personal.ActorID+"/compact", strings.NewReader("x=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	Handler(e.Deps, nil).ServeHTTP(rec, asPrincipal(req, p, false))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("form post = %d", rec.Code)
	}
	// Session ops not wired: there are no actions.
	e.Deps.Ops = nil
	if rec := sessAPI(t, e, p, "POST", personal.ActorID+"/compact", "{}", false); rec.Code != http.StatusNotFound {
		t.Errorf("no ops = %d %s", rec.Code, rec.Body)
	}
}

var errNoStream = errors.New("no live stream")

func TestAPIThinking(t *testing.T) {
	e, p, personal, store, _ := thinkEnv(t)
	actor := personal.ActorID
	old := thinkingPageSize
	thinkingPageSize = 3
	t.Cleanup(func() { thinkingPageSize = old })
	appendText(t, store, actor, 1, 5)

	pane := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", actor+"/pane/thinking", "", false))
	if pane.EventsOff || len(pane.ThinkingStreams) != 1 || pane.ThinkingStreams[0].ID != thinkStream || pane.ThinkingStreams[0].Events != 5 {
		t.Errorf("pane/thinking = %+v", pane)
	}
	pg := decodeAs[ThinkingPage](t, sessAPI(t, e, p, "GET", actor+"/thinking?stream="+thinkStream+"&before=6", "", false))
	if len(pg.Events) != 3 || pg.Events[0].Seq != 3 || pg.Events[2].Seq != 5 || pg.Before != 3 || pg.Events[0].Kind != "text" {
		t.Errorf("page below 6 = %+v", pg)
	}
	last := decodeAs[ThinkingPage](t, sessAPI(t, e, p, "GET", actor+"/thinking?stream="+thinkStream+"&before=3", "", false))
	if len(last.Events) != 2 || last.Before != 0 {
		t.Errorf("first page = %+v", last)
	}
	if rec := sessAPI(t, e, p, "GET", actor+"/thinking?stream="+thinkStream+"&before=1", "", false); !strings.Contains(rec.Body.String(), `"events":[]`) {
		t.Errorf("empty page = %s", rec.Body)
	}
	raw := decodeAs[ThinkingRaw](t, sessAPI(t, e, p, "GET", actor+"/thinking/raw?stream="+thinkStream+"&seq=2", "", false))
	if !strings.Contains(raw.Raw, "said 2") || raw.Truncated != 0 {
		t.Errorf("raw = %+v", raw)
	}
	for _, tc := range []struct {
		path string
		code int
		want string
	}{
		{"/thinking?stream=bogus&before=3", 400, `"code":"bad_request"`},
		{"/thinking?stream=" + thinkStream + "&before=0", 400, `"code":"bad_request"`},
		{"/thinking/raw?stream=" + thinkStream + "&seq=99", 404, "no such event"},
		{"/thinking/raw?stream=" + thinkStream, 400, `"code":"bad_request"`},
	} {
		if rec := sessAPI(t, e, p, "GET", actor+tc.path, "", false); rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s = %d %s, want %d %s", tc.path, rec.Code, rec.Body, tc.code, tc.want)
		}
	}
	// No events store: the pane says so; the page and raw are 404.
	e.Deps.Events, e.Deps.Hub = nil, nil
	if off := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", actor+"/pane/thinking", "", false)); !off.EventsOff || off.ThinkingStreams == nil {
		t.Errorf("events off: pane = %+v", off)
	}
	if rec := sessAPI(t, e, p, "GET", actor+"/thinking?stream="+thinkStream+"&before=3", "", false); rec.Code != 404 || !strings.Contains(rec.Body.String(), "aren't recorded") {
		t.Errorf("events off: page = %d %s", rec.Code, rec.Body)
	}
}

func TestAPIThinkingRawCapped(t *testing.T) {
	e, p, personal, store, _ := thinkEnv(t)
	big := strings.Repeat("x", rawMax+10)
	if err := store.Append(textEvent(personal.ActorID, 1, big)); err != nil {
		t.Fatal(err)
	}
	raw := decodeAs[ThinkingRaw](t, sessAPI(t, e, p, "GET", personal.ActorID+"/thinking/raw?stream="+thinkStream+"&seq=1", "", false))
	if len(raw.Raw) != rawMax || raw.Truncated <= 0 {
		t.Errorf("raw len %d, truncated %d", len(raw.Raw), raw.Truncated)
	}
}

func frameAPI(t *testing.T, e *env, p jam.Participant, id, name string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(FrameRequest{Name: name})
	return sessAPI(t, e, p, "POST", id+"/frame", string(b), false)
}

func TestAPIFrame(t *testing.T) {
	e, p, personal, standing, ff := frameEnv(t)
	// "ide" is an ordinary preview name (no built-in IDE): framed under the
	// preview right, like any exposure.
	got := decodeAs[FrameURL](t, frameAPI(t, e, p, personal.ActorID, "ide"))
	if got.URL != "https://ide--"+personal.ActorID+".preview.test/__jam/frame?t=tk" || got.Open != "https://ide--"+personal.ActorID+".preview.test/" {
		t.Errorf("ide = %+v", got)
	}
	if len(ff.calls) != 1 || ff.calls[0].right != collab.Preview || ff.calls[0].name != "ide" || ff.calls[0].display != "alice" {
		t.Errorf("minted %+v", ff.calls)
	}
	decodeAs[FrameURL](t, frameAPI(t, e, p, personal.ActorID, "app"))
	if c := ff.calls[len(ff.calls)-1]; c.right != collab.Preview || c.name != "app" {
		t.Errorf("app minted %+v", c)
	}
	n := len(ff.calls)
	bob := jam.Participant{UserID: ident.New(ident.User), Name: "bob", Projects: []string{"proj"}}
	for _, tc := range []struct {
		who  jam.Participant
		id   string
		name string
		code int
		want string
	}{
		{p, personal.ActorID, "nope", 404, "no such session"},
		{p, personal.ActorID, "", 404, "no such session"},
		{p, standing.ActorID, "ide", 404, "no such session"}, // not exposed there
		{bob, personal.ActorID, "app", 404, "no such session"},
	} {
		if rec := frameAPI(t, e, tc.who, tc.id, tc.name); rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %q = %d %s, want %d %s", tc.who.Name, tc.name, rec.Code, rec.Body, tc.code, tc.want)
		}
	}
	if len(ff.calls) != n {
		t.Errorf("minted on a refusal: %+v", ff.calls[n:])
	}
	ff.err = errors.New("boom")
	if rec := frameAPI(t, e, p, personal.ActorID, "app"); rec.Code != 500 || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Errorf("mint failure = %d %s", rec.Code, rec.Body)
	}
	e.Deps.Frames = nil
	if rec := frameAPI(t, e, p, personal.ActorID, "ide"); rec.Code != 404 {
		t.Errorf("frames off = %d", rec.Code)
	}
}

func TestAPIFrameRateLimited(t *testing.T) {
	e, p, personal, _, _ := frameEnv(t)
	h := Handler(e.Deps, nil)
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/app/user/api/sessions/"+personal.ActorID+"/frame", strings.NewReader(`{"name":"app"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, asPrincipal(req, p, false))
		return rec
	}
	for i := 0; i < maxFrameMints; i++ {
		if rec := call(); rec.Code != 200 {
			t.Fatalf("mint %d = %d", i, rec.Code)
		}
	}
	if rec := call(); rec.Code != 429 || !strings.Contains(rec.Body.String(), `"code":"too_many"`) {
		t.Errorf("over the cap = %d %s", rec.Code, rec.Body)
	}
}

// The pane has no Studio tab (the built-in IDE was removed), and the head
// no studio flag.
func TestAPIPaneHasNoStudioTab(t *testing.T) {
	e, p, personal, _, _ := frameEnv(t)
	rec := sessAPI(t, e, p, "GET", personal.ActorID+"/pane/studio", "", false)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such tab") {
		t.Errorf("pane/studio = %d %s, want 404 no such tab", rec.Code, rec.Body)
	}
	head := sessAPI(t, e, p, "GET", personal.ActorID, "", false)
	if strings.Contains(head.Body.String(), `"studio":`) {
		t.Errorf("head JSON still carries studio: %s", head.Body)
	}
	// An exposure named ide is listed among the previews like any other.
	pv := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", personal.ActorID+"/pane/previews", "", false))
	if !slices.ContainsFunc(pv.Previews, func(l PreviewLink) bool { return l.Name == "ide" }) {
		t.Errorf("previews = %+v, want ide listed", pv.Previews)
	}
}

// The head carries the session's mission ("" without one).
func TestAPISessionHeadMission(t *testing.T) {
	e, p, personal, _, _ := sessionEnv(t)
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", false)); hd.Mission != "" {
		t.Errorf("mission without one = %q", hd.Mission)
	}
	personal.Mission = "triaging ACME-7"
	if err := e.st.PutInstance(personal); err != nil {
		t.Fatal(err)
	}
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", false)); hd.Mission != "triaging ACME-7" {
		t.Errorf("mission = %q", hd.Mission)
	}
}

// With a preview host, the owner's previews list each exposure's URL.
func TestAPISessionPanePreviews(t *testing.T) {
	e, p, personal, _, _ := sessionEnv(t)
	e.Deps.PreviewURL = func(actorID, name string) (string, error) {
		return "https://" + name + "--" + actorID + ".preview.test/", nil
	}
	personal.Exposures = []jam.Exposure{{Name: "web", Port: 5173}}
	if err := e.st.PutInstance(personal); err != nil {
		t.Fatal(err)
	}
	pv := decodeAs[SessionPane](t, sessAPI(t, e, p, "GET", personal.ActorID+"/pane/previews", "", false))
	if pv.PreviewsOff || len(pv.Previews) != 1 || pv.Previews[0].Name != "web" || pv.Previews[0].Port != 5173 ||
		pv.Previews[0].URL != "https://web--"+personal.ActorID+".preview.test/" {
		t.Errorf("previews = %+v", pv)
	}
}

// The head carries the session's home channel, which the VS Code extension
// needs for "Open in the web app" (/app/user/c/<channel>).
func TestAPISessionHeadChannel(t *testing.T) {
	e, p, personal, _, _ := sessionEnv(t)
	home, err := e.homeCh(personal)
	if err != nil {
		t.Fatal(err)
	}
	rec := sessAPI(t, e, p, "GET", personal.ActorID, "", false)
	if hd := decodeAs[SessionHead](t, rec); hd.Channel != string(home.ID) {
		t.Errorf("channel = %q, want %q", hd.Channel, home.ID)
	}
	if !strings.Contains(rec.Body.String(), `"channel":"`+string(home.ID)+`"`) {
		t.Errorf("head JSON lacks channel: %s", rec.Body)
	}
}

// Rail rows carry their head session and whether the viewer may SSH into it.
func TestAPIRailRowSessionAndSSH(t *testing.T) {
	e, p, personal, standing, _ := sessionEnv(t)
	req := httptest.NewRequest("GET", "/app/user/api/rail", nil)
	rec := httptest.NewRecorder()
	Handler(e.Deps, nil).ServeHTTP(rec, asPrincipal(req, p, false))
	rr := decodeAs[RailResponse](t, rec)
	homeOf := func(inst jam.Instance) string {
		ch, err := e.homeCh(inst)
		if err != nil {
			t.Fatal(err)
		}
		return string(ch.ID)
	}
	rows := map[string]ChannelRow{}
	for _, r := range rr.Me {
		rows[r.ID] = r
	}
	mine, theirs := homeOf(personal), homeOf(standing)
	if r, ok := rows[mine]; !ok || r.Session != personal.ActorID || !r.SSH {
		t.Errorf("personal row = %+v (present %v)", r, ok)
	}
	if r, ok := rows[theirs]; !ok || r.Session != "" || r.SSH {
		t.Errorf("standing row = %+v (present %v), want no session: only operators may open its view", r, ok)
	}
	for id, r := range rows {
		if id != mine && id != theirs && (r.Session != "" || r.SSH) {
			t.Errorf("row %s = %+v, want no session", id, r)
		}
	}
	if !strings.Contains(rec.Body.String(), `"session":"`+personal.ActorID+`","short_session":"`+e.short(t, personal.ActorID)+`","ssh":true`) {
		t.Errorf("rail JSON lacks session/ssh: %s", rec.Body)
	}
}

// Upgrade is an operator's for every kind (standing-upgrade.adoc#requests):
// highlighted when the session's image is stale, it queues by session id and
// its pending state shows beside it.
func TestAPISessionUpgradeEveryKind(t *testing.T) {
	e, p, personal, standing, ops := sessionEnv(t)
	ephemeral := jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "proj", Role: "dev",
		Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, RaisedAt: time.Now(), ImageTag: "jam-dev:old"}
	personal.ImageTag = "jam-pair:new"
	for _, inst := range []jam.Instance{ephemeral, personal} {
		if err := e.st.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
	e.Deps.Images = imagesFunc(func(_, role, _ string) (jam.CurrentImage, error) {
		tag := map[string]string{"dev": "jam-dev:new", "pair": "jam-pair:new"}[role]
		return jam.CurrentImage{Kit: jam.KitRef{ID: role, Version: 1}, HasKit: true, Tag: tag}, nil
	})
	for _, tc := range []struct {
		inst  jam.Instance
		stale bool
	}{{ephemeral, true}, {personal, false}, {standing, false}} {
		kind := tc.inst.SessionKind
		if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", tc.inst.ActorID, "", true)); !hd.CanUpgrade || hd.ImageStale != tc.stale || hd.UpgradeState != "" {
			t.Errorf("%q head (operator) = canUpgrade %v, imageStale %v, upgradeState %q; want true, %v, \"\"", kind, hd.CanUpgrade, hd.ImageStale, hd.UpgradeState, tc.stale)
		}
		if rec := sessAPI(t, e, p, "POST", tc.inst.ActorID+"/upgrade", "{}", true); rec.Code != http.StatusNoContent {
			t.Errorf("%q upgrade (operator) = %d %s", kind, rec.Code, rec.Body)
		}
		if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", tc.inst.ActorID, "", true)); hd.UpgradeState != "queued" {
			t.Errorf("%q upgradeState after the press = %q, want queued", kind, hd.UpgradeState)
		}
	}
	if want := []string{ephemeral.ActorID, personal.ActorID, standing.ActorID}; !slices.Equal(ops.upgraded, want) {
		t.Errorf("upgraded %v, want %v", ops.upgraded, want)
	}
	// Not a non-operator's: its owner sees no Upgrade, and a press is refused.
	if hd := decodeAs[SessionHead](t, sessAPI(t, e, p, "GET", personal.ActorID, "", false)); hd.CanUpgrade || hd.ImageStale || hd.UpgradeState != "" {
		t.Errorf("personal head (owner) = canUpgrade %v, imageStale %v, upgradeState %q", hd.CanUpgrade, hd.ImageStale, hd.UpgradeState)
	}
	if rec := sessAPI(t, e, p, "POST", personal.ActorID+"/upgrade", "{}", false); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "operators only") {
		t.Errorf("personal upgrade (owner) = %d %s", rec.Code, rec.Body)
	}
	if len(ops.upgraded) != 3 {
		t.Errorf("a refused press upgraded: %v", ops.upgraded)
	}
}
