package secretstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// fakeSM is a fake Secret Manager REST API for project "acme".
type fakeSM struct {
	t *testing.T

	mu       sync.Mutex
	secrets  map[string][]string // secret id -> versions' values, version n at n-1
	fail     map[string]int      // secret id -> HTTP status every request answers
	disabled map[string]bool     // secret id -> its latest version is disabled
	badSum   bool                // send a wrong CRC32C
	requests []string            // "METHOD path"
	tokens   []string            // the bearer tokens seen
}

func newFakeSM(t *testing.T) (*fakeSM, *httptest.Server) {
	f := &fakeSM{t: t, secrets: map[string][]string{}, fail: map[string]int{}, disabled: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeSM) apiError(w http.ResponseWriter, code int, status, msg string) {
	w.WriteHeader(code)
	fmt.Fprintf(w, `{"error":{"code":%d,"message":%q,"status":%q}}`, code, msg, status)
}

func (f *fakeSM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.tokens = append(f.tokens, r.Header.Get("Authorization"))
	const base = "/v1/projects/acme/secrets"
	p, ok := strings.CutPrefix(r.URL.Path, base)
	if !ok {
		f.apiError(w, 404, "NOT_FOUND", "no such project")
		return
	}
	switch {
	case r.Method == http.MethodPost && p == "":
		id := r.URL.Query().Get("secretId")
		if _, ok := f.secrets[id]; ok {
			f.apiError(w, 409, "ALREADY_EXISTS", "exists")
			return
		}
		f.secrets[id] = []string{}
		fmt.Fprintf(w, `{"name":"projects/123/secrets/%s"}`, id)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/versions/latest:access"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/versions/latest:access")
		if code := f.fail[id]; code != 0 {
			f.apiError(w, code, "PERMISSION_DENIED", "denied on "+id)
			return
		}
		vs, ok := f.secrets[id]
		if !ok || len(vs) == 0 {
			f.apiError(w, 404, "NOT_FOUND", "Secret ["+id+"] not found or has no versions.")
			return
		}
		v := []byte(vs[len(vs)-1])
		sum := crc32.Checksum(v, crc32.MakeTable(crc32.Castagnoli))
		if f.badSum {
			sum++
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name": fmt.Sprintf("projects/123/secrets/%s/versions/%d", id, len(vs)),
			"payload": map[string]string{
				"data": base64.StdEncoding.EncodeToString(v), "dataCrc32c": strconv.FormatUint(uint64(sum), 10),
			},
		})
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/versions/latest"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/versions/latest")
		if code := f.fail[id]; code != 0 {
			f.apiError(w, code, "PERMISSION_DENIED", "denied on "+id)
			return
		}
		vs, ok := f.secrets[id]
		if !ok || len(vs) == 0 {
			f.apiError(w, 404, "NOT_FOUND", "Secret ["+id+"] not found or has no versions.")
			return
		}
		state := "ENABLED"
		if f.disabled[id] {
			state = "DISABLED"
		}
		fmt.Fprintf(w, `{"name":"projects/123/secrets/%s/versions/%d","state":%q}`, id, len(vs), state)
	case r.Method == http.MethodPost && strings.HasSuffix(p, ":addVersion"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/"), ":addVersion")
		vs, ok := f.secrets[id]
		if !ok {
			f.apiError(w, 404, "NOT_FOUND", "Secret ["+id+"] not found.")
			return
		}
		var body struct {
			Payload struct{ Data, DataCrc32c string } `json:"payload"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.apiError(w, 400, "INVALID_ARGUMENT", "bad body")
			return
		}
		v, _ := base64.StdEncoding.DecodeString(body.Payload.Data)
		if strconv.FormatUint(uint64(crc32.Checksum(v, crc32.MakeTable(crc32.Castagnoli))), 10) != body.Payload.DataCrc32c {
			f.apiError(w, 400, "INVALID_ARGUMENT", "checksum")
			return
		}
		f.secrets[id] = append(vs, string(v))
		fmt.Fprintf(w, `{"name":"projects/123/secrets/%s/versions/%d"}`, id, len(f.secrets[id]))
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		f.apiError(w, 400, "INVALID_ARGUMENT", "unexpected")
	}
}

func (f *fakeSM) set(id string, vals ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.secrets[id] = append(f.secrets[id], vals...)
}

func (f *fakeSM) setFail(id string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[id] = code
}

func (f *fakeSM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// gcpReports records Deps.Report calls for the "managed" store.
type gcpReports struct {
	mu   sync.Mutex
	errs []error
}

func (r *gcpReports) report(store string, err error) {
	if store != "managed" {
		panic("report for store " + store)
	}
	r.mu.Lock()
	r.errs = append(r.errs, err)
	r.mu.Unlock()
}

func newTestGCP(t *testing.T, c Config) (*GCP, *fakeSM, *clock, *gcpReports) {
	t.Helper()
	fake, srv := newFakeSM(t)
	clk := &clock{t: time.Unix(2_000_000, 0)}
	rep := &gcpReports{}
	c.Name, c.Kind, c.Project = "managed", KindGCP, "acme"
	if c.Prefix == "" {
		c.Prefix = "jam-"
	}
	s, err := New(c, Deps{Report: rep.report, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	g := s.(*GCP)
	g.endpoint = srv.URL + "/v1/"
	g.newTokenSource = func(data []byte) (oauth2.TokenSource, error) {
		tok := "adc"
		if data != nil {
			tok = "json:" + string(data)
		}
		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: tok}), nil
	}
	return g, fake, clk, rep
}

func TestGCPRegistered(t *testing.T) {
	found := false
	for _, k := range Kinds() {
		found = found || k == KindGCP
	}
	if !found {
		t.Fatalf("Kinds = %v, want gcp", Kinds())
	}
}

func TestGCPLookup(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1", "secret-value\n")
	sec, ok, err := g.Lookup(context.Background(), "pat")
	if err != nil || !ok {
		t.Fatalf("Lookup = %v, %v", ok, err)
	}
	if string(sec.Value) != "secret-value" || sec.Version != "2" {
		t.Fatalf("got %q version %q; want the trimmed latest, version 2", sec.Value, sec.Version)
	}
	if got := fake.requests[0]; got != "GET /v1/projects/acme/secrets/jam-pat/versions/latest:access" {
		t.Fatalf("request = %s", got)
	}
	if fake.tokens[0] != "Bearer adc" {
		t.Fatalf("token = %q; want ADC's", fake.tokens[0])
	}
}

func TestGCPTrimsOneNewline(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-two", "v\n\n")
	if v, _ := lookup(t, g, "two"); v != "v\n" {
		t.Fatalf("got %q; want one newline trimmed", v)
	}
}

func TestGCPNotFound(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	if _, ok := lookup(t, g, "missing"); ok {
		t.Fatal("missing: want not found")
	}
	// Asked again within GCPMissRetry: answered from memory.
	clk.advance(GCPMissRetry - time.Second)
	if _, ok := lookup(t, g, "missing"); ok || fake.count() != 1 {
		t.Fatalf("ok %v after %d requests; want not found from memory", ok, fake.count())
	}
	// Created meanwhile: found once GCPMissRetry has passed.
	fake.set("jam-missing", "now")
	clk.advance(time.Second)
	if v, ok := lookup(t, g, "missing"); !ok || v != "now" || fake.count() != 2 {
		t.Fatalf("got %q, %v after %d requests; want it read again", v, ok, fake.count())
	}
	if len(rep.errs) != 0 {
		t.Fatalf("reports %v; a missing secret is not a failure", rep.errs)
	}
}

func TestGCPError(t *testing.T) {
	g, fake, _, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "hunter2")
	fake.setFail("jam-pat", http.StatusForbidden)
	_, ok, err := g.Lookup(context.Background(), "pat")
	if err == nil || ok {
		t.Fatalf("Lookup = %v, %v; want an error", ok, err)
	}
	if !strings.Contains(err.Error(), "PERMISSION_DENIED") || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v; want Google's status and no value", err)
	}
	if len(rep.errs) != 1 || rep.errs[0] == nil {
		t.Fatalf("reports %v; want the failure", rep.errs)
	}
	// A failure isn't remembered as a miss: the next lookup asks again.
	fake.setFail("jam-pat", 0)
	if v, ok := lookup(t, g, "pat"); !ok || v != "hunter2" {
		t.Fatalf("got %q, %v; want it read again", v, ok)
	}
	if len(rep.errs) != 2 || rep.errs[1] != nil {
		t.Fatalf("reports %v; want nil after the good read", rep.errs)
	}
}

// Exists asks for the latest version's metadata, never its payload, and keeps
// nothing: the name isn't held, so it isn't read on refresh, and a miss doesn't
// make Lookup answer "not found" from memory.
func TestGCPExists(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "hunter2")
	ok, err := g.Exists(context.Background(), "pat")
	if err != nil || !ok {
		t.Fatalf("Exists(pat) = %v, %v; want true", ok, err)
	}
	ok, err = g.Exists(context.Background(), "missing")
	if err != nil || ok {
		t.Fatalf("Exists(missing) = %v, %v; want false", ok, err)
	}
	if ok, err := g.Exists(context.Background(), "bad.name"); err != nil || ok {
		t.Fatalf("Exists(bad.name) = %v, %v; want false", ok, err)
	}
	want := []string{
		"GET /v1/projects/acme/secrets/jam-pat/versions/latest",
		"GET /v1/projects/acme/secrets/jam-missing/versions/latest",
	}
	if !slices.Equal(fake.requests, want) {
		t.Fatalf("requests = %v; want only the metadata reads %v", fake.requests, want)
	}
	if len(g.held) != 0 || len(g.missed) != 0 {
		t.Fatalf("held %v, missed %v; want nothing kept", g.held, g.missed)
	}
	clk.advance(time.Hour)
	g.Refresh(context.Background())
	if fake.count() != len(want) {
		t.Fatalf("refresh made %d requests; want none", fake.count()-len(want))
	}
	// Added after the probe missed it: a lookup reads it at once.
	fake.set("jam-missing", "now")
	if v, ok := lookup(t, g, "missing"); !ok || v != "now" {
		t.Fatalf("got %q, %v; want it read though the probe missed it", v, ok)
	}
	if len(rep.errs) != 0 {
		t.Fatalf("reports %v; want none", rep.errs)
	}
}

// A store that fails to answer, or a latest version that can't be read, is an
// error: the plan fails closed on it. The failure is not reported.
func TestGCPExistsError(t *testing.T) {
	g, fake, _, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "hunter2")
	fake.setFail("jam-pat", http.StatusForbidden)
	ok, err := g.Exists(context.Background(), "pat")
	if err == nil || ok || !strings.Contains(err.Error(), "PERMISSION_DENIED") {
		t.Fatalf("Exists = %v, %v; want Google's error", ok, err)
	}
	fake.setFail("jam-pat", 0)
	fake.disabled["jam-pat"] = true
	ok, err = g.Exists(context.Background(), "pat")
	if err == nil || ok || !strings.Contains(err.Error(), "DISABLED") {
		t.Fatalf("Exists = %v, %v; want the disabled version named", ok, err)
	}
	if len(g.held) != 0 || len(g.missed) != 0 || len(rep.errs) != 0 {
		t.Fatalf("held %v, missed %v, reports %v; want nothing kept or reported", g.held, g.missed, rep.errs)
	}
}

func TestGCPChecksumMismatch(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "v")
	fake.badSum = true
	if _, _, err := g.Lookup(context.Background(), "pat"); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v; want a checksum error", err)
	}
}

func TestGCPRefresh(t *testing.T) {
	g, fake, clk, _ := newTestGCP(t, Config{Refresh: "2m"})
	fake.set("jam-pat", "v1")
	first, _, _ := g.Lookup(context.Background(), "pat")

	fake.set("jam-pat", "v2")
	clk.advance(2*time.Minute - time.Second)
	if v, _ := lookup(t, g, "pat"); v != "v1" || fake.count() != 1 {
		t.Fatalf("got %q after %d requests; want the held value", v, fake.count())
	}
	clk.advance(time.Second)
	sec, ok, err := g.Lookup(context.Background(), "pat")
	if err != nil || !ok || string(sec.Value) != "v2" || sec.Version != "2" {
		t.Fatalf("got %q version %q, %v, %v; want v2", sec.Value, sec.Version, ok, err)
	}
	if !sec.Updated.After(first.Updated) {
		t.Fatalf("Updated %v not after %v", sec.Updated, first.Updated)
	}
	// The same version read again keeps its Updated.
	clk.advance(2 * time.Minute)
	again, _, _ := g.Lookup(context.Background(), "pat")
	if !again.Updated.Equal(sec.Updated) || fake.count() != 3 {
		t.Fatalf("Updated %v, want %v; %d requests", again.Updated, sec.Updated, fake.count())
	}
}

func TestGCPRefreshInBackground(t *testing.T) {
	g, fake, clk, _ := newTestGCP(t, Config{})
	fake.set("jam-a", "a1")
	fake.set("jam-b", "b1")
	lookup(t, g, "a")
	clk.advance(time.Minute)
	lookup(t, g, "b")
	fake.set("jam-a", "a2")
	fake.set("jam-b", "b2")

	clk.advance(DefaultRefresh - time.Minute)
	g.Refresh(context.Background()) // a is due, b isn't
	if fake.count() != 3 {
		t.Fatalf("%d requests; want a read again only", fake.count())
	}
	before := fake.count()
	if v, _ := lookup(t, g, "a"); v != "a2" || fake.count() != before {
		t.Fatalf("a = %q; want a2 from memory", v)
	}
	if v, _ := lookup(t, g, "b"); v != "b1" {
		t.Fatalf("b = %q; want b1 until its refresh", v)
	}
}

func TestGCPKeepsValueOnFailure(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")

	fake.set("jam-pat", "v2")
	fake.setFail("jam-pat", http.StatusServiceUnavailable)
	for range 3 {
		clk.advance(DefaultRefresh)
		if v, ok := lookup(t, g, "pat"); !ok || v != "v1" {
			t.Fatalf("got %q, %v; want the held value", v, ok)
		}
	}
	if len(rep.errs) != 3 {
		t.Fatalf("reports %v; want each failed read", rep.errs)
	}
	fake.setFail("jam-pat", 0)
	clk.advance(DefaultRefresh)
	if v, _ := lookup(t, g, "pat"); v != "v2" {
		t.Fatalf("got %q; want v2 after recovery", v)
	}
	if len(rep.errs) != 4 || rep.errs[3] != nil {
		t.Fatalf("reports %v; want nil after recovery", rep.errs)
	}
}

// Once one lookup has used up a shared deadline, the store still answers the
// names it holds, and those it found missing, from memory.
func TestGCPAnswersFromMemoryPastTheDeadline(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	lookup(t, g, "missing")
	before := fake.count()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sec, ok, err := g.Lookup(ctx, "pat"); err != nil || !ok || string(sec.Value) != "v1" {
		t.Fatalf("Lookup(pat) = %q, %v, %v; want v1 from memory", sec.Value, ok, err)
	}
	if _, ok, err := g.Lookup(ctx, "missing"); err != nil || ok {
		t.Fatalf("Lookup(missing) = %v, %v; want not found from memory", ok, err)
	}
	if ok, err := g.Exists(ctx, "pat"); err != nil || !ok {
		t.Fatalf("Exists(pat) = %v, %v; want true from memory", ok, err)
	}
	if ok, err := g.Exists(ctx, "missing"); err != nil || ok {
		t.Fatalf("Exists(missing) = %v, %v; want false from memory", ok, err)
	}
	if _, _, err := g.Lookup(ctx, "other"); err == nil {
		t.Fatal("Lookup(other) past the deadline: want ctx's error")
	}
	if _, err := g.Exists(ctx, "other"); err == nil {
		t.Fatal("Exists(other) past the deadline: want ctx's error")
	}
	if fake.count() != before {
		t.Fatalf("%d requests past the deadline; want none", fake.count()-before)
	}
}

// Past the deadline, a held value whose refresh has passed is returned as a
// failed read would, without a read, and is read again on the next lookup.
func TestGCPStaleValuePastTheDeadline(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	fake.set("jam-pat", "v2")
	clk.advance(DefaultRefresh)
	before := fake.count()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sec, ok, err := g.Lookup(ctx, "pat"); err != nil || !ok || string(sec.Value) != "v1" {
		t.Fatalf("Lookup = %q, %v, %v; want the held v1", sec.Value, ok, err)
	}
	if ok, err := g.Exists(ctx, "pat"); err != nil || !ok {
		t.Fatalf("Exists = %v, %v; want the held name found", ok, err)
	}
	if fake.count() != before || slices.ContainsFunc(rep.errs, func(err error) bool { return err != nil }) {
		t.Fatalf("%d requests, reports %v; want no read and no failure", fake.count()-before, rep.errs)
	}
	if v, _ := lookup(t, g, "pat"); v != "v2" {
		t.Fatalf("got %q; want v2 read on the next lookup", v)
	}
}

func TestGCPDeletedIsNotFound(t *testing.T) {
	g, fake, clk, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	fake.mu.Lock()
	delete(fake.secrets, "jam-pat")
	fake.mu.Unlock()
	clk.advance(DefaultRefresh)
	if _, ok := lookup(t, g, "pat"); ok {
		t.Fatal("deleted secret: want not found")
	}
}

func TestGCPNameRules(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{Prefix: "jam_"})
	long := strings.Repeat("a", gcpMaxSecretID-len("jam_"))
	fake.set("jam_"+long, "ok")
	if _, ok := lookup(t, g, long); !ok {
		t.Fatal("a 255-character secret id: want found")
	}
	n := fake.count()
	for _, name := range []string{"", "a.b", "a/b", "a b", "é", "../x", long + "a"} {
		if _, ok := lookup(t, g, name); ok {
			t.Errorf("%q: want never in the store", name)
		}
	}
	if fake.count() != n {
		t.Fatalf("%d requests for names no gcp store holds", fake.count()-n)
	}
}

func TestGCPPut(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{Writable: true})
	ctx := context.Background()

	v, err := g.Put(ctx, "new", []byte("first"))
	if err != nil || v != "1" {
		t.Fatalf("Put new = %q, %v; want version 1", v, err)
	}
	want := []string{
		"POST /v1/projects/acme/secrets/jam-new:addVersion",
		"POST /v1/projects/acme/secrets",
		"POST /v1/projects/acme/secrets/jam-new:addVersion",
	}
	if strings.Join(fake.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests\n%s\nwant\n%s", strings.Join(fake.requests, "\n"), strings.Join(want, "\n"))
	}
	if v, err = g.Put(ctx, "new", []byte("second")); err != nil || v != "2" {
		t.Fatalf("Put again = %q, %v; want version 2", v, err)
	}
	// The store holds what it wrote, without reading it back.
	n := fake.count()
	if s, ok := lookup(t, g, "new"); !ok || s != "second" || fake.count() != n {
		t.Fatalf("got %q, %v after %d requests; want second from memory", s, ok, fake.count()-n)
	}
}

func TestGCPPutClearsMiss(t *testing.T) {
	g, _, _, _ := newTestGCP(t, Config{Writable: true})
	if _, ok := lookup(t, g, "x"); ok {
		t.Fatal("x: want not found")
	}
	if _, err := g.Put(context.Background(), "x", []byte("v")); err != nil {
		t.Fatal(err)
	}
	if v, ok := lookup(t, g, "x"); !ok || v != "v" {
		t.Fatalf("got %q, %v; want the value just put", v, ok)
	}
}

func TestGCPPutRefused(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	if _, err := g.Put(context.Background(), "x", []byte("v")); err == nil {
		t.Fatal("Put to a store that isn't writable: want an error")
	}
	g.writable = true
	if _, err := g.Put(context.Background(), "a.b", []byte("v")); err == nil {
		t.Fatal("Put of a bad name: want an error")
	}
	if fake.count() != 0 {
		t.Fatalf("%d requests; want none", fake.count())
	}
}

func TestGCPCred(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{Cred: "gcp-key"})
	fake.set("jam-pat", "v")
	if _, _, err := g.Lookup(context.Background(), "pat"); err == nil || !strings.Contains(err.Error(), "not bound") {
		t.Fatalf("err = %v; want cred not bound", err)
	}
	local := &mapStore{name: "local", vals: map[string]string{"gcp-key": "KEY1"}}
	fileLike := &kindStore{Store: local, kind: KindFile}
	other := &mapStore{name: "other", vals: map[string]string{"gcp-key": "WRONG"}}
	if err := BindGCPCreds(context.Background(), Chain{g, other, fileLike}); err != nil {
		t.Fatal(err)
	}
	lookup(t, g, "pat")
	if got := fake.tokens[len(fake.tokens)-1]; got != "Bearer json:KEY1" {
		t.Fatalf("token = %q; want one from the file store's cred", got)
	}
	// A rotated key is picked up at the next read.
	local.vals["gcp-key"] = "KEY2"
	g.held = map[string]gcpEntry{}
	lookup(t, g, "pat")
	if got := fake.tokens[len(fake.tokens)-1]; got != "Bearer json:KEY2" {
		t.Fatalf("token = %q; want the rotated key's", got)
	}
}

func TestBindGCPCredsMissing(t *testing.T) {
	g, _, _, _ := newTestGCP(t, Config{Cred: "gcp-key"})
	files := &kindStore{Store: &mapStore{name: "local"}, kind: KindFile}
	err := BindGCPCreds(context.Background(), Chain{g, files})
	if err == nil || !strings.Contains(err.Error(), `"gcp-key"`) {
		t.Fatalf("err = %v; want the missing cred named", err)
	}
}

func TestGCPTokenSourceTypes(t *testing.T) {
	for _, tc := range []struct {
		data, want string
	}{
		{"not json", "not a Google credentials JSON"},
		{`{"type":"gdch_service_account"}`, "not supported"},
	} {
		_, err := gcpTokenSource([]byte(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret-bits") {
			t.Errorf("%s: err = %v; want %q", tc.data, err, tc.want)
		}
	}
	key := `{"type":"authorized_user","client_id":"c","client_secret":"s","refresh_token":"r"}`
	if _, err := gcpTokenSource([]byte(key)); err != nil {
		t.Fatalf("authorized_user: %v", err)
	}
}

func TestGCPTokenError(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "v")
	g.newTokenSource = func([]byte) (oauth2.TokenSource, error) {
		return failingTokenSource{}, nil
	}
	_, _, err := g.Lookup(context.Background(), "pat")
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("err = %v; want the token error code", err)
	}
	if fake.count() != 0 {
		t.Fatal("request sent without a token")
	}
}

type failingTokenSource struct{}

func (failingTokenSource) Token() (*oauth2.Token, error) {
	return nil, &oauth2.RetrieveError{ErrorCode: "invalid_grant", Body: []byte("secret-body")}
}

// kindStore gives a test Store another kind.
type kindStore struct {
	Store
	kind string
}

func (k *kindStore) Kind() string { return k.kind }

func TestGCPWatchStops(t *testing.T) {
	g, _, _, _ := newTestGCP(t, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.Watch(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not return")
	}
}

func TestGCPOutageReadsOncePerRetry(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")

	fake.setFail("jam-pat", http.StatusServiceUnavailable)
	clk.advance(DefaultRefresh)
	n := fake.count()
	for range 10 {
		if v, ok := lookup(t, g, "pat"); !ok || v != "v1" {
			t.Fatalf("got %q, %v; want the held value", v, ok)
		}
	}
	if fake.count() != n+1 || len(rep.errs) != 1 {
		t.Fatalf("%d requests, reports %v; want one failed read", fake.count()-n, rep.errs)
	}
	clk.advance(GCPFailRetry)
	g.Refresh(context.Background())
	if fake.count() != n+2 || len(rep.errs) != 2 {
		t.Fatalf("%d requests, reports %v; want a read again after GCPFailRetry", fake.count()-n, rep.errs)
	}
}

func TestGCPCancelledReadNotReported(t *testing.T) {
	g, fake, _, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	ctx, cancel := context.WithCancel(context.Background())
	g.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	})
	if _, _, err := g.Lookup(ctx, "pat"); err == nil {
		t.Fatal("cancelled read: want an error")
	}
	if len(rep.errs) != 0 {
		t.Fatalf("reports %v; want none for a cancelled read", rep.errs)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// pauseReads holds each GET's response until release is closed, after telling
// arrived it has one.
func pauseReads(g *GCP) (arrived chan struct{}, release chan struct{}) {
	arrived, release = make(chan struct{}, 1), make(chan struct{})
	g.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res, err := http.DefaultTransport.RoundTrip(r)
		if r.Method == http.MethodGet {
			arrived <- struct{}{}
			<-release
		}
		return res, err
	})
	return arrived, release
}

func TestGCPSlowReadKeepsNewerPut(t *testing.T) {
	g, fake, clk, _ := newTestGCP(t, Config{Writable: true})
	ctx := context.Background()
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	clk.advance(DefaultRefresh)

	arrived, release := pauseReads(g)
	done := make(chan Secret)
	go func() {
		sec, _, _ := g.Lookup(ctx, "pat")
		done <- sec
	}()
	<-arrived // the read has the value v1
	if _, err := g.Put(ctx, "pat", []byte("v2")); err != nil {
		t.Fatal(err)
	}
	close(release)
	if sec := <-done; string(sec.Value) != "v2" {
		t.Fatalf("lookup got %q; want v2", sec.Value)
	}
	if v, _ := lookup(t, g, "pat"); v != "v2" {
		t.Fatalf("got %q; want the value put, not the slow read's", v)
	}
}

func TestGCPSlowNotFoundKeepsNewerPut(t *testing.T) {
	g, _, _, _ := newTestGCP(t, Config{Writable: true})
	ctx := context.Background()
	arrived, release := pauseReads(g)
	done := make(chan bool)
	go func() {
		_, ok, _ := g.Lookup(ctx, "new")
		done <- ok
	}()
	<-arrived // the read has a 404
	if _, err := g.Put(ctx, "new", []byte("v")); err != nil {
		t.Fatal(err)
	}
	close(release)
	if ok := <-done; !ok {
		t.Fatal("lookup: want the value put")
	}
	if v, ok := lookup(t, g, "new"); !ok || v != "v" {
		t.Fatalf("got %q, %v; want the value put", v, ok)
	}
}

func TestGCPLookupReturnsACopy(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{})
	fake.set("jam-pat", "secret")
	sec, _, _ := g.Lookup(context.Background(), "pat")
	clear(sec.Value)
	if v, _ := lookup(t, g, "pat"); v != "secret" {
		t.Fatalf("got %q; zeroing a returned value changed the held one", v)
	}
}

func TestGCPPutCreateConflict(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{Writable: true})
	// Another writer creates the secret between the first addVersion and the create.
	g.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Query().Get("secretId") != "" {
			fake.set("jam-new")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	if v, err := g.Put(context.Background(), "new", []byte("v")); err != nil || v != "1" {
		t.Fatalf("Put = %q, %v; want version 1", v, err)
	}
}

func TestGCPCredReadUnlocked(t *testing.T) {
	g, fake, _, _ := newTestGCP(t, Config{Cred: "gcp-sa"})
	fake.set("jam-pat", "v1")
	g.credFn = func(context.Context) ([]byte, error) {
		if !g.srcMu.TryLock() {
			t.Error("cred read with srcMu held")
		} else {
			g.srcMu.Unlock()
		}
		return []byte(`{}`), nil
	}
	lookup(t, g, "pat")
}

func TestGCPResponseWithoutVersion(t *testing.T) {
	g, _, _, rep := newTestGCP(t, Config{})
	g.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"payload":{"data":"dg==","dataCrc32c":"` + strconv.FormatUint(uint64(crc32.Checksum([]byte("v"), crc32.MakeTable(crc32.Castagnoli))), 10) + `"}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})
	if _, _, err := g.Lookup(context.Background(), "pat"); err == nil || !strings.Contains(err.Error(), "no version") {
		t.Fatalf("err = %v; want no version", err)
	}
	if len(rep.errs) != 1 {
		t.Fatalf("reports %v", rep.errs)
	}
}

func TestGCPTimedOutReadReported(t *testing.T) {
	g, fake, clk, rep := newTestGCP(t, Config{})
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	// A blackholed store: each request hangs until its context ends.
	g.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	for range 3 {
		clk.advance(DefaultRefresh)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		sec, ok, err := g.Lookup(ctx, "pat")
		cancel()
		if err != nil || !ok || string(sec.Value) != "v1" {
			t.Fatalf("got %q, %v, %v; want the held value", sec.Value, ok, err)
		}
	}
	if len(rep.errs) != 3 {
		t.Fatalf("reports %v; want each timed-out read", rep.errs)
	}
}

func TestGCPFailedReadReturnsNewerPut(t *testing.T) {
	g, fake, clk, _ := newTestGCP(t, Config{Writable: true})
	ctx := context.Background()
	fake.set("jam-pat", "v1")
	lookup(t, g, "pat")
	clk.advance(DefaultRefresh)
	arrived, release := pauseReads(g)
	fake.setFail("jam-pat", http.StatusServiceUnavailable)
	done := make(chan string)
	go func() {
		sec, _, _ := g.Lookup(ctx, "pat")
		done <- string(sec.Value)
	}()
	<-arrived
	if _, err := g.Put(ctx, "pat", []byte("v2")); err != nil {
		t.Fatal(err)
	}
	close(release)
	if v := <-done; v != "v2" {
		t.Fatalf("got %q; want the value put during the failed read", v)
	}
}

func TestGCPVersionOf(t *testing.T) {
	for name, want := range map[string]string{
		"projects/1/secrets/a/versions/7": "7",
		"projects/1/secrets/a/versions/":  "",
		"projects/1/secrets/a":            "",
		"":                                "",
	} {
		got, err := versionOf(name)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("versionOf(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
}
