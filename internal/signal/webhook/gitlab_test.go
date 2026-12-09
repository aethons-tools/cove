package webhook

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

func glHeader(hook string) http.Header {
	h := http.Header{}
	h.Set("X-Gitlab-Event", hook)
	h.Set("X-Gitlab-Event-UUID", "e-1")
	h.Set("X-Gitlab-Token", string(secret))
	return h
}

func TestVerifyGitLab(t *testing.T) {
	body := []byte(`{"object_kind":"issue"}`)
	h := glHeader("Issue Hook")
	if got, err := Verify(signal.SourceGitLab, secret, h, bytes.NewReader(body)); err != nil || !bytes.Equal(got, body) {
		t.Errorf("good token: %q, %v", got, err)
	}
	cases := map[string]struct {
		token  string
		secret []byte
	}{
		"wrong token":    {"other", secret},
		"longer token":   {string(secret) + "x", secret},
		"missing header": {"", secret},
		"empty secret":   {"", nil},
		"no secret":      {string(secret), nil},
	}
	for name, c := range cases {
		h := http.Header{}
		if c.token != "" {
			h.Set("X-Gitlab-Token", c.token)
		}
		if _, err := Verify(signal.SourceGitLab, c.secret, h, bytes.NewReader(body)); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: Verify = %v, want ErrSignature", name, err)
		}
	}
	// GitLab signs nothing: a GitHub signature is no token.
	h = ghHeader("issues", body)
	if _, err := Verify(signal.SourceGitLab, secret, h, bytes.NewReader(body)); !errors.Is(err, ErrSignature) {
		t.Errorf("a GitHub signature: %v, want ErrSignature", err)
	}
}

func TestReduceGitLab(t *testing.T) {
	cases := []struct {
		fixture, hook string
		at            time.Time
		want          signal.GitLab
	}{
		{"issue_open", "Issue Hook", at("2026-12-03T21:20:00Z"), signal.GitLab{Event: "issues", Action: "opened", State: "open"}},
		{"issue_update", "Issue Hook", at("2026-12-03T21:21:00Z"), signal.GitLab{Event: "issues", Action: "edited", State: "open"}},
		{"issue_labeled", "Issue Hook", at("2026-12-03T21:22:00Z"), signal.GitLab{Event: "issues", Action: "labeled", State: "open"}},
		{"issue_unlabeled", "Issue Hook", at("2026-12-03T21:23:00Z"), signal.GitLab{Event: "issues", Action: "unlabeled", State: "open"}},
		{"issue_close", "Issue Hook", at("2026-12-03T21:24:00Z"), signal.GitLab{Event: "issues", Action: "closed", State: "closed"}},
		{"issue_reopen", "Issue Hook", at("2026-12-03T21:25:00Z"), signal.GitLab{Event: "issues", Action: "reopened", State: "open"}},
		{"issue_open", "Confidential Issue Hook", at("2026-12-03T21:20:00Z"), signal.GitLab{Event: "issues", Action: "opened", State: "open"}},
		{"note_issue", "Note Hook", at("2026-12-03T21:26:00Z"), signal.GitLab{Event: "issue_comment", Action: "created"}},
	}
	for _, c := range cases {
		t.Run(c.hook+"/"+c.fixture, func(t *testing.T) {
			raw := fixture(t, signal.SourceGitLab, c.fixture)
			h := glHeader(c.hook)
			body, err := Verify(signal.SourceGitLab, secret, h, bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			s, ok, err := Reduce(signal.SourceGitLab, "gl-acme", h, body, received)
			if err != nil || !ok {
				t.Fatalf("Reduce = %v, %v", ok, err)
			}
			want := c.want
			want.Project, want.Issue, want.Number = "acme/ops/board", "acme/ops/board#12", 12
			wantSig := signal.Signal{V: 1, ID: "gitlab:e-1", At: c.at, Source: signal.SourceGitLab, Connection: "gl-acme", GitLab: &want}
			if !reflect.DeepEqual(s, wantSig) {
				t.Errorf("Reduce =\n %+v %+v\nwant\n %+v %+v", s, s.GitLab, wantSig, wantSig.GitLab)
			}
			if _, v := s.Subject(); v != "acme/ops/board#12" {
				t.Errorf("subject = %q, want the ticket key", v)
			}
			noContent(t, s)
		})
	}
}

func TestReduceGitLabNestedGroup(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "issue_nested")
	s, ok, err := Reduce(signal.SourceGitLab, "gl", glHeader("Issue Hook"), raw, received)
	want := &signal.GitLab{Project: "acme/platform/ops/tracker", Issue: "acme/platform/ops/tracker#5", Number: 5, Event: "issues", Action: "opened", State: "open"}
	if err != nil || !ok || !reflect.DeepEqual(s.GitLab, want) {
		t.Errorf("Reduce = %+v, %v, %v; want %+v", s.GitLab, ok, err, want)
	}
}

func TestReduceGitLabDelivery(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "issue_close")
	h := glHeader("Issue Hook")
	h.Set("Idempotency-Key", "k-9")
	if s, _, err := Reduce(signal.SourceGitLab, "gl", h, raw, received); err != nil || s.ID != "gitlab:k-9" {
		t.Errorf("id = %q, %v; want the Idempotency-Key", s.ID, err)
	}
	h = glHeader("Issue Hook")
	h.Del("X-Gitlab-Event-UUID")
	if _, _, err := Reduce(signal.SourceGitLab, "gl", h, raw, received); !errors.Is(err, ErrPayload) {
		t.Errorf("no delivery: %v, want ErrPayload", err)
	}
}

func TestReduceGitLabPublishesNothing(t *testing.T) {
	mr := fixture(t, signal.SourceGitLab, "note_merge_request")
	commit := []byte(`{"object_kind":"note","project":{"path_with_namespace":"acme/board"},"object_attributes":{"noteable_type":"Commit"},"commit":{"id":"secret"}}`)
	snippet := []byte(`{"object_kind":"note","project":{"path_with_namespace":"acme/board"},"object_attributes":{"noteable_type":"Snippet"},"snippet":{"id":1}}`)
	push := []byte(`{"object_kind":"push","project":{"path_with_namespace":"acme/board"}}`)
	for name, c := range map[string]struct {
		hook string
		body []byte
	}{
		"merge request note": {"Note Hook", mr},
		"commit note":        {"Note Hook", commit},
		"snippet note":       {"Note Hook", snippet},
		"push":               {"Push Hook", push},
		"merge request":      {"Merge Request Hook", push},
	} {
		s, ok, err := Reduce(signal.SourceGitLab, "gl", glHeader(c.hook), c.body, received)
		if err != nil || ok {
			t.Errorf("%s: Reduce = %+v, %v, %v; want nothing", name, s, ok, err)
		}
	}
}

func TestReduceGitLabErrors(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "issue_open")
	h := glHeader("Issue Hook")
	h.Del("X-Gitlab-Event")
	if _, _, err := Reduce(signal.SourceGitLab, "gl", h, raw, received); !errors.Is(err, ErrPayload) {
		t.Errorf("no event: %v, want ErrPayload", err)
	}
	for name, body := range map[string][]byte{
		"not JSON":            []byte("not json"),
		"no project":          []byte(`{"object_attributes":{"iid":1,"action":"open"}}`),
		"one-segment project": []byte(`{"project":{"path_with_namespace":"board"},"object_attributes":{"iid":1}}`),
		"no iid":              []byte(`{"project":{"path_with_namespace":"acme/board"},"object_attributes":{"action":"open"}}`),
	} {
		if _, _, err := Reduce(signal.SourceGitLab, "gl", glHeader("Issue Hook"), body, received); !errors.Is(err, ErrPayload) {
			t.Errorf("%s: %v, want ErrPayload", name, err)
		}
	}
}
