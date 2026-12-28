package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gocloud.dev/pubsub"

	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/webhook"
)

const (
	ghSecret  = "gh-s3cret"
	linSecret = "lin-s3cret"
	glSecret  = "gl-s3cret"
)

var topicN atomic.Int64

// env is a getenv over m.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// goodEnv is a config with one GitHub and one GitLab source, and one Linear
// source it skips, on a fresh mem:// topic.
func goodEnv() map[string]string {
	return map[string]string{
		"JAM_HUB_TOPIC":              fmt.Sprintf("mem://jam-hub-test-%d", topicN.Add(1)),
		"JAM_HUB_SOURCES":            "gh-acme=github  linear-acme=linear gl-acme=gitlab",
		"JAM_HUB_SECRET_GH_ACME":     ghSecret,
		"JAM_HUB_SECRET_LINEAR_ACME": linSecret,
		"JAM_HUB_SECRET_GL_ACME":     glSecret,
	}
}

func TestLoadConfig(t *testing.T) {
	m := goodEnv()
	cfg, err := loadConfig(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Topic != m["JAM_HUB_TOPIC"] {
		t.Errorf("topic = %q", cfg.Topic)
	}
	if gh := cfg.Sources["gh-acme"]; gh.Kind != signal.SourceGitHub || string(gh.Secret) != ghSecret {
		t.Errorf("gh-acme = %v, %q", gh.Kind, gh.Secret)
	}
	if gl := cfg.Sources["gl-acme"]; gl.Kind != signal.SourceGitLab || string(gl.Secret) != glSecret {
		t.Errorf("gl-acme = %v, %q", gl.Kind, gl.Secret)
	}
	if len(cfg.Sources) != 2 || !slices.Equal(cfg.Skipped, []string{"linear-acme"}) {
		t.Errorf("sources = %d, skipped %v; want 2, and the linear source skipped", len(cfg.Sources), cfg.Skipped)
	}
	// A skipped linear source needs no secret.
	delete(m, "JAM_HUB_SECRET_LINEAR_ACME")
	if _, err := loadConfig(env(m)); err != nil {
		t.Errorf("a linear source without a secret: %v", err)
	}
}

func TestLoadConfigRefuses(t *testing.T) {
	cases := []struct {
		name string
		edit func(map[string]string)
		want string
	}{
		{"no topic", func(m map[string]string) { delete(m, "JAM_HUB_TOPIC") }, "JAM_HUB_TOPIC"},
		{"no sources", func(m map[string]string) { m["JAM_HUB_SOURCES"] = " " }, "JAM_HUB_SOURCES"},
		{"no secret", func(m map[string]string) { delete(m, "JAM_HUB_SECRET_GL_ACME") }, "JAM_HUB_SECRET_GL_ACME"},
		{"unknown kind", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "gh-acme=bitbucket" }, `unknown kind "bitbucket"`},
		{"intercom is not a webhook kind", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "gh-acme=intercom" }, `unknown kind "intercom"`},
		{"no kind", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "gh-acme" }, "<name>=<kind>"},
		{"no name", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "=github" }, "<name>=<kind>"},
		{"bad name", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "gh/acme=github" }, "name"},
		{"twice", func(m map[string]string) { m["JAM_HUB_SOURCES"] = "gh-acme=github gh-acme=gitlab" }, "twice"},
		{"two names, one secret", func(m map[string]string) {
			m["JAM_HUB_SOURCES"] = "gh-acme=github gh_acme=github"
		}, "JAM_HUB_SECRET_GH_ACME"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := goodEnv()
			c.edit(m)
			_, err := loadConfig(env(m))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one naming %q", err, c.want)
			}
		})
	}
}

func TestErrorsNeverNameTheSecret(t *testing.T) {
	m := goodEnv()
	m["JAM_HUB_SOURCES"] = "gh-acme=bitbucket"
	_, err := loadConfig(env(m))
	if err == nil || strings.Contains(err.Error(), ghSecret) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRefusesToStart(t *testing.T) {
	m := goodEnv()
	delete(m, "JAM_HUB_SECRET_GH_ACME")
	var stderr bytes.Buffer
	code := run(context.Background(), env(m), &stderr)
	if code == 0 {
		t.Fatal("run started without a secret")
	}
	if !strings.Contains(stderr.String(), "JAM_HUB_SECRET_GH_ACME") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

// harness is a hub on a mem:// topic, with a subscription to read what it
// published, and its log.
type harness struct {
	srv   *httptest.Server
	topic *pubsub.Topic
	sub   *pubsub.Subscription
	log   *bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	cfg, err := loadConfig(env(goodEnv()))
	if err != nil {
		t.Fatal(err)
	}
	topic, err := pubsub.OpenTopic(ctx, cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := pubsub.OpenSubscription(ctx, cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := newHub(cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	h.ready(topic)
	srv := httptest.NewServer(h.handler())
	t.Cleanup(func() {
		srv.Close()
		_ = sub.Shutdown(ctx)
		_ = topic.Shutdown(ctx)
	})
	return &harness{srv: srv, topic: topic, sub: sub, log: &logs}
}

func fixture(t *testing.T, kind, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "signal", "webhook", "testdata", kind, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hexMAC(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *harness) post(t *testing.T, source string, hdr http.Header, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.srv.URL+"/hooks/"+source, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

func ghHeader(event string, body []byte) http.Header {
	h := http.Header{}
	h.Set("X-GitHub-Event", event)
	h.Set("X-GitHub-Delivery", "d-1")
	h.Set("X-Hub-Signature-256", "sha256="+hexMAC(ghSecret, body))
	return h
}

func linHeader(body []byte) http.Header {
	h := http.Header{}
	h.Set("Linear-Delivery", "ld-1")
	h.Set("Linear-Signature", hexMAC(linSecret, body))
	return h
}

// received is the one message the hub published, decoded.
func (h *harness) received(t *testing.T) (signal.Signal, map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m, err := h.sub.Receive(ctx)
	if err != nil {
		t.Fatalf("nothing published: %v", err)
	}
	m.Ack()
	s, err := signal.Decode(m.Body)
	if err != nil {
		t.Fatal(err)
	}
	return s, m.Metadata
}

// nothingPublished fails if the hub published a message.
func (h *harness) nothingPublished(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if m, err := h.sub.Receive(ctx); err == nil {
		m.Ack()
		t.Fatalf("published %s", m.Body)
	}
}

func (h *harness) logHasNo(t *testing.T, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(h.log.String(), s) {
			t.Errorf("log holds %q:\n%s", s, h.log.String())
		}
	}
}

func TestGitHubWebhookPublishesOneSignal(t *testing.T) {
	h := newHarness(t)
	body := fixture(t, "github", "pull_request_review")
	resp := h.post(t, "gh-acme", ghHeader("pull_request_review", body), body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	s, attrs := h.received(t)
	if s.Source != signal.SourceGitHub || s.Connection != "gh-acme" || s.ID != "github:d-1" || s.GitHub == nil {
		t.Fatalf("signal = %+v", s)
	}
	if s.Origin != "" {
		t.Errorf("origin = %q, want none", s.Origin)
	}
	if attrs["source"] != "github" || attrs["repo"] != s.GitHub.Repo {
		t.Errorf("attributes = %v", attrs)
	}
	h.nothingPublished(t)
	h.logHasNo(t, ghSecret, s.GitHub.Repo)
}

// TestLinearSourceIsSkipped: the receiver skips a linear source, so its
// webhook is an unknown source's, and warns of it at start.
func TestLinearSourceIsSkipped(t *testing.T) {
	h := newHarness(t)
	body := []byte(`{"type":"Issue","action":"update"}`)
	if resp := h.post(t, "linear-acme", linHeader(body), body); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	h.nothingPublished(t)
}

func glHeader(hook, token string) http.Header {
	h := http.Header{}
	h.Set("X-Gitlab-Event", hook)
	h.Set("X-Gitlab-Event-UUID", "e-1")
	h.Set("X-Gitlab-Token", token)
	return h
}

func TestGitLabWebhookPublishesOneSignal(t *testing.T) {
	h := newHarness(t)
	body := fixture(t, "gitlab", "merge_request_open")
	resp := h.post(t, "gl-acme", glHeader("Merge Request Hook", glSecret), body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	s, attrs := h.received(t)
	if s.Source != signal.SourceGitLab || s.Connection != "gl-acme" || s.ID != "gitlab:e-1" || s.GitLab == nil || s.GitLab.MR != "acme/ops/app!7" {
		t.Fatalf("signal = %+v", s)
	}
	if attrs["source"] != "gitlab" || attrs["mr"] != "acme/ops/app!7" {
		t.Errorf("attributes = %v", attrs)
	}
	h.nothingPublished(t)
	h.logHasNo(t, glSecret, s.GitLab.MR)
	// A wrong or missing token is a 401; another source's secret is a
	// wrong token.
	for _, token := range []string{"", ghSecret} {
		if resp := h.post(t, "gl-acme", glHeader("Merge Request Hook", token), body); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status = %d, want 401", token, resp.StatusCode)
		}
	}
	h.nothingPublished(t)
	h.logHasNo(t, glSecret, ghSecret)
}

func TestNothingToPublishIs200(t *testing.T) {
	h := newHarness(t)
	body := fixture(t, "github", "ping")
	resp := h.post(t, "gh-acme", ghHeader("ping", body), body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	h.nothingPublished(t)
}

func TestBadSignatureIs401(t *testing.T) {
	h := newHarness(t)
	body := fixture(t, "github", "pull_request")
	cases := map[string]http.Header{
		"missing": func() http.Header {
			hdr := ghHeader("pull_request", body)
			hdr.Del("X-Hub-Signature-256")
			return hdr
		}(),
		// Signed with the other source's secret.
		"wrong secret": func() http.Header {
			hdr := ghHeader("pull_request", body)
			hdr.Set("X-Hub-Signature-256", "sha256="+hexMAC(linSecret, body))
			return hdr
		}(),
	}
	for name, hdr := range cases {
		t.Run(name, func(t *testing.T) {
			if resp := h.post(t, "gh-acme", hdr, body); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", resp.StatusCode)
			}
		})
	}
	// A Linear signature on a GitHub source is no signature at all.
	if resp := h.post(t, "gh-acme", linHeader(body), body); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	h.nothingPublished(t)
	h.logHasNo(t, ghSecret, linSecret)
}

func TestUnknownSourceIs404(t *testing.T) {
	h := newHarness(t)
	body := fixture(t, "github", "pull_request")
	if resp := h.post(t, "gh-other", ghHeader("pull_request", body), body); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	h.nothingPublished(t)
}

func TestBodyOver5MiBIs413(t *testing.T) {
	h := newHarness(t)
	body := bytes.Repeat([]byte(" "), webhook.MaxBody+1)
	if resp := h.post(t, "gh-acme", ghHeader("pull_request", body), body); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", resp.StatusCode)
	}
	h.nothingPublished(t)
}

func TestBadPayloadIs400(t *testing.T) {
	h := newHarness(t)
	body := []byte(`{"not": "a webhook"`)
	if resp := h.post(t, "gh-acme", ghHeader("pull_request", body), body); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	h.nothingPublished(t)
	h.logHasNo(t, "not", "a webhook")
}

func TestPublishFailureIs503(t *testing.T) {
	h := newHarness(t)
	if err := h.topic.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	body := fixture(t, "github", "pull_request")
	if resp := h.post(t, "gh-acme", ghHeader("pull_request", body), body); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

func TestOnlyPost(t *testing.T) {
	h := newHarness(t)
	resp, err := http.Get(h.srv.URL + "/hooks/gh-acme")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

func TestHealthz(t *testing.T) {
	cfg, err := loadConfig(env(goodEnv()))
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	get := func() int {
		resp, err := http.Get(srv.URL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(); c != http.StatusServiceUnavailable {
		t.Fatalf("before the topic opens: %d, want 503", c)
	}
	topic, err := pubsub.OpenTopic(context.Background(), cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = topic.Shutdown(context.Background()) }()
	h.ready(topic)
	if c := get(); c != http.StatusOK {
		t.Fatalf("once the topic is open: %d, want 200", c)
	}
}

// freePort is a loopback port nothing listens on.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func TestRunServesOnPort(t *testing.T) {
	port := freePort(t)
	m := goodEnv()
	m["PORT"] = port
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { done <- run(ctx, env(m), &stderr) }()

	var code int
	for range 100 {
		resp, err := http.Get("http://127.0.0.1:" + port + "/healthz")
		if err == nil {
			code = resp.StatusCode
			_ = resp.Body.Close()
			if code == http.StatusOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200; stderr: %s", code, stderr.String())
	}
	cancel()
	select {
	case c := <-done:
		if c != 0 {
			t.Fatalf("run = %d; stderr: %s", c, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop")
	}
	if !strings.Contains(stderr.String(), "skipping a linear source") || !strings.Contains(stderr.String(), "linear-acme") {
		t.Errorf("no warning of the skipped linear source; stderr: %s", stderr.String())
	}
}
