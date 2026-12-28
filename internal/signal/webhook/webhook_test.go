package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

var (
	secret   = []byte("s3cret")
	received = time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC)
)

func sign(body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func fixture(t *testing.T, kind signal.Source, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", string(kind), name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ghHeader(event string, body []byte) http.Header {
	h := http.Header{}
	h.Set("X-GitHub-Event", event)
	h.Set("X-GitHub-Delivery", "d-"+event)
	h.Set("X-Hub-Signature-256", "sha256="+sign(body))
	return h
}

func linHeader(body []byte) http.Header {
	h := http.Header{}
	h.Set("Linear-Delivery", "ld-1")
	h.Set("Linear-Signature", sign(body))
	return h
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestReduceGitHub(t *testing.T) {
	cases := []struct {
		event string
		at    time.Time
		want  signal.GitHub
	}{
		{"pull_request", at("2026-12-03T20:59:04Z"), signal.GitHub{Action: "opened", Number: 812, Ref: "manual/goal-signal-hub", SHA: "9c0e", State: "open"}},
		{"pull_request_review", at("2026-12-03T21:00:00Z"), signal.GitHub{Action: "submitted", Number: 812, Ref: "manual/goal-signal-hub", SHA: "9c0e", State: "approved"}},
		{"pull_request_review_comment", at("2026-12-03T21:01:00Z"), signal.GitHub{Action: "created", Number: 812, Ref: "manual/goal-signal-hub", SHA: "9c0e"}},
		{"issues", at("2026-12-03T21:02:00Z"), signal.GitHub{Action: "closed", Number: 42, State: "closed"}},
		{"issue_comment", at("2026-12-03T21:03:00Z"), signal.GitHub{Action: "created", Number: 42}},
		{"push", at("2026-12-03T21:04:00Z"), signal.GitHub{Ref: "main", SHA: "2222"}},
		{"check_suite", at("2026-12-03T21:05:00Z"), signal.GitHub{Action: "completed", Numbers: []int{812, 813}, Ref: "cov-472", SHA: "9c0e", Conclusion: "success"}},
		{"check_run", at("2026-12-03T21:06:00Z"), signal.GitHub{Action: "created", Numbers: []int{812}, Ref: "cov-472", SHA: "9c0e", State: "in_progress"}},
		{"status", at("2026-12-03T21:07:00Z"), signal.GitHub{SHA: "9c0e", State: "failure"}},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			raw := fixture(t, signal.SourceGitHub, c.event)
			h := ghHeader(c.event, raw)
			body, err := Verify(signal.SourceGitHub, secret, h, bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			s, ok, err := Reduce(signal.SourceGitHub, "gh-acme", h, body, received)
			if err != nil || !ok {
				t.Fatalf("Reduce = %v, %v", ok, err)
			}
			want := c.want
			want.Repo, want.Event = "aethons-tools/cove", c.event
			wantSig := signal.Signal{V: 1, ID: "github:d-" + c.event, At: c.at, Source: signal.SourceGitHub, Connection: "gh-acme", GitHub: &want}
			if !reflect.DeepEqual(s, wantSig) {
				t.Errorf("Reduce =\n %+v %+v\nwant\n %+v %+v", s, s.GitHub, wantSig, wantSig.GitHub)
			}
			noContent(t, s)
		})
	}
}

// noContent checks that no text of a fixture's content reached the signal.
func noContent(t *testing.T, s signal.Signal) {
	t.Helper()
	b, err := signal.Encode(s)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(string(b), "secret") {
		t.Errorf("signal carries content: %s", b)
	}
}

func TestReduceGitHubMerged(t *testing.T) {
	body := []byte(`{"action":"closed","pull_request":{"number":9,"state":"closed","merged":true,"head":{"ref":"x","sha":"y"}},"repository":{"full_name":"a/b"}}`)
	s, ok, err := Reduce(signal.SourceGitHub, "gh", ghHeader("pull_request", body), body, received)
	if err != nil || !ok || s.GitHub.State != "merged" {
		t.Errorf("Reduce = %+v, %v, %v; want state merged", s.GitHub, ok, err)
	}
	if !s.At.Equal(received) {
		t.Errorf("at = %v, want the received time when the payload has none", s.At)
	}
}

func TestReducePublishesNothing(t *testing.T) {
	ping := fixture(t, signal.SourceGitHub, "ping")
	org := []byte(`{"action":"member_added","organization":{"login":"aethons-tools"}}`)
	for name, c := range map[string]struct {
		event string
		body  []byte
	}{"ping": {"ping", ping}, "no repository": {"organization", org}} {
		s, ok, err := Reduce(signal.SourceGitHub, "gh", ghHeader(c.event, c.body), c.body, received)
		if err != nil || ok {
			t.Errorf("%s: Reduce = %+v, %v, %v; want nothing", name, s, ok, err)
		}
	}
	lin := []byte(`{"action":"create"}`)
	if _, ok, err := Reduce(signal.SourceLinear, "lin", linHeader(lin), lin, received); err != nil || ok {
		t.Errorf("Linear without a type: %v, %v; want nothing", ok, err)
	}
}

func TestReduceOtherGitHubEvent(t *testing.T) {
	body := []byte(`{"action":"published","release":{"name":"secret"},"repository":{"full_name":"a/b"}}`)
	s, ok, err := Reduce(signal.SourceGitHub, "gh", ghHeader("release", body), body, received)
	want := &signal.GitHub{Repo: "a/b", Event: "release", Action: "published"}
	if err != nil || !ok || !reflect.DeepEqual(s.GitHub, want) {
		t.Errorf("Reduce = %+v, %v, %v; want %+v", s.GitHub, ok, err, want)
	}
}

func TestReduceLinear(t *testing.T) {
	cases := []struct {
		typ  string
		at   time.Time
		want signal.Linear
	}{
		{"Issue", at("2026-12-03T21:10:00Z"), signal.Linear{Team: "COV", Issue: "COV-470", Type: "Issue", Action: "update", State: "In Progress"}},
		{"Comment", at("2026-12-03T21:11:00Z"), signal.Linear{Team: "COV", Issue: "COV-470", Type: "Comment", Action: "create"}},
		{"IssueLabel", time.UnixMilli(1796332320000).UTC(), signal.Linear{Type: "IssueLabel", Action: "create"}},
	}
	for _, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			raw := fixture(t, signal.SourceLinear, c.typ)
			h := linHeader(raw)
			body, err := Verify(signal.SourceLinear, secret, h, bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			s, ok, err := Reduce(signal.SourceLinear, "linear-acme", h, body, received)
			if err != nil || !ok {
				t.Fatalf("Reduce = %v, %v", ok, err)
			}
			want := c.want
			wantSig := signal.Signal{V: 1, ID: "linear:ld-1", At: c.at, Source: signal.SourceLinear, Connection: "linear-acme", Linear: &want}
			if !reflect.DeepEqual(s, wantSig) {
				t.Errorf("Reduce =\n %+v %+v\nwant\n %+v %+v", s, s.Linear, wantSig, wantSig.Linear)
			}
			noContent(t, s)
		})
	}
}

func TestReduceErrors(t *testing.T) {
	body := fixture(t, signal.SourceGitHub, "push")
	h := ghHeader("push", body)
	h.Del("X-GitHub-Delivery")
	if _, _, err := Reduce(signal.SourceGitHub, "gh", h, body, received); !errors.Is(err, ErrPayload) {
		t.Errorf("no delivery: %v, want ErrPayload", err)
	}
	h = ghHeader("push", body)
	h.Del("X-GitHub-Event")
	if _, _, err := Reduce(signal.SourceGitHub, "gh", h, body, received); !errors.Is(err, ErrPayload) {
		t.Errorf("no event: %v, want ErrPayload", err)
	}
	if _, _, err := Reduce(signal.SourceGitHub, "gh", ghHeader("push", nil), []byte("not json"), received); !errors.Is(err, ErrPayload) {
		t.Errorf("not JSON: %v, want ErrPayload", err)
	}
	if _, _, err := Reduce(signal.SourceBoard, "x", http.Header{}, body, received); !errors.Is(err, ErrSource) {
		t.Errorf("board: %v, want ErrSource", err)
	}
}

func TestVerifySignatureFailures(t *testing.T) {
	body := []byte(`{"a":1}`)
	good := sign(body)
	cases := map[string]struct {
		kind   signal.Source
		header string
		value  string
		secret []byte
	}{
		"github missing":     {signal.SourceGitHub, "", "", secret},
		"github no prefix":   {signal.SourceGitHub, "X-Hub-Signature-256", good, secret},
		"github wrong":       {signal.SourceGitHub, "X-Hub-Signature-256", "sha256=" + strings.Repeat("0", 64), secret},
		"github not hex":     {signal.SourceGitHub, "X-Hub-Signature-256", "sha256=zz", secret},
		"github wrong key":   {signal.SourceGitHub, "X-Hub-Signature-256", "sha256=" + good, []byte("other")},
		"github empty key":   {signal.SourceGitHub, "X-Hub-Signature-256", "sha256=" + good, nil},
		"linear missing":     {signal.SourceLinear, "", "", secret},
		"linear wrong":       {signal.SourceLinear, "Linear-Signature", strings.Repeat("ab", 32), secret},
		"linear github head": {signal.SourceLinear, "X-Hub-Signature-256", "sha256=" + good, secret},
	}
	for name, c := range cases {
		h := http.Header{}
		if c.header != "" {
			h.Set(c.header, c.value)
		}
		if _, err := Verify(c.kind, c.secret, h, bytes.NewReader(body)); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: Verify = %v, want ErrSignature", name, err)
		}
	}
	h := http.Header{}
	h.Set("Linear-Signature", good)
	if got, err := Verify(signal.SourceLinear, secret, h, bytes.NewReader(body)); err != nil || !bytes.Equal(got, body) {
		t.Errorf("good Linear signature: %q, %v", got, err)
	}
	if _, err := Verify("slack", secret, h, bytes.NewReader(body)); !errors.Is(err, ErrSource) {
		t.Errorf("unknown source: %v, want ErrSource", err)
	}
}

func TestVerifySizeLimit(t *testing.T) {
	at := bytes.Repeat([]byte("x"), MaxBody)
	h := http.Header{}
	h.Set("X-Hub-Signature-256", "sha256="+sign(at))
	if _, err := Verify(signal.SourceGitHub, secret, h, bytes.NewReader(at)); err != nil {
		t.Errorf("a body of exactly 5 MiB: %v", err)
	}
	over := append(at, 'x')
	h.Set("X-Hub-Signature-256", "sha256="+sign(over))
	if _, err := Verify(signal.SourceGitHub, secret, h, bytes.NewReader(over)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a body over 5 MiB: %v, want ErrTooLarge", err)
	}
}
