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
	body := []byte(`{"object_kind":"merge_request"}`)
	h := glHeader("Merge Request Hook")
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
	h = ghHeader("pull_request", body)
	if _, err := Verify(signal.SourceGitLab, secret, h, bytes.NewReader(body)); !errors.Is(err, ErrSignature) {
		t.Errorf("a GitHub signature: %v, want ErrSignature", err)
	}
}

func TestReduceGitLabMergeRequest(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "merge_request_open")
	for action, want := range map[string]string{
		"open": "opened", "update": "updated", "approval": "approved", "approved": "approved",
		"unapproval": "unapproved", "unapproved": "unapproved", "merge": "merged", "close": "closed", "reopen": "reopened",
	} {
		t.Run(action, func(t *testing.T) {
			body := bytes.Replace(raw, []byte(`"action": "open"`), []byte(`"action": "`+action+`"`), 1)
			s, ok, err := Reduce(signal.SourceGitLab, "gl-acme", glHeader("Merge Request Hook"), body, received)
			if err != nil || !ok {
				t.Fatalf("Reduce = %v, %v", ok, err)
			}
			wantSig := signal.Signal{V: 1, ID: "gitlab:e-1", At: at("2026-12-03T21:30:00Z"), Source: signal.SourceGitLab, Connection: "gl-acme",
				GitLab: &signal.GitLab{Project: "acme/ops/app", MR: "acme/ops/app!7", Event: "merge_request", Action: want}}
			if !reflect.DeepEqual(s, wantSig) {
				t.Errorf("Reduce =\n %+v %+v\nwant\n %+v %+v", s, s.GitLab, wantSig, wantSig.GitLab)
			}
			if k, v := s.Subject(); k != "mr" || v != "acme/ops/app!7" {
				t.Errorf("subject = %s %q, want mr acme/ops/app!7", k, v)
			}
			noContent(t, s)
		})
	}
}

func TestReduceGitLabPipeline(t *testing.T) {
	cases := []struct {
		fixture  string
		at       time.Time
		want     signal.GitLab
		key, sub string
	}{
		{"pipeline_merge_request", at("2026-12-03T21:35:00Z"),
			signal.GitLab{Project: "acme/ops/app", MR: "acme/ops/app!7", Event: "pipeline", SHA: "abc123", Ref: "feature", Status: "success"},
			"mr", "acme/ops/app!7"},
		{"pipeline_branch", at("2026-12-03T21:36:00Z"),
			signal.GitLab{Project: "acme/ops/app", Event: "pipeline", SHA: "def456", Ref: "main", Status: "running"},
			"project", "acme/ops/app"},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			s, ok, err := Reduce(signal.SourceGitLab, "gl-acme", glHeader("Pipeline Hook"), fixture(t, signal.SourceGitLab, c.fixture), received)
			if err != nil || !ok {
				t.Fatalf("Reduce = %v, %v", ok, err)
			}
			wantSig := signal.Signal{V: 1, ID: "gitlab:e-1", At: c.at, Source: signal.SourceGitLab, Connection: "gl-acme", GitLab: &c.want}
			if !reflect.DeepEqual(s, wantSig) {
				t.Errorf("Reduce =\n %+v %+v\nwant\n %+v %+v", s, s.GitLab, wantSig, wantSig.GitLab)
			}
			if k, v := s.Subject(); k != c.key || v != c.sub {
				t.Errorf("subject = %s %q, want %s %q", k, v, c.key, c.sub)
			}
			noContent(t, s)
			b, _ := signal.Encode(s)
			if bytes.Contains(b, []byte(`"issue"`)) || bytes.Contains(b, []byte(`"number"`)) {
				t.Errorf("a pipeline names an issue: %s", b)
			}
		})
	}
}

func TestReduceGitLabDelivery(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "merge_request_open")
	h := glHeader("Merge Request Hook")
	h.Set("Idempotency-Key", "k-9")
	if s, _, err := Reduce(signal.SourceGitLab, "gl", h, raw, received); err != nil || s.ID != "gitlab:k-9" {
		t.Errorf("id = %q, %v; want the Idempotency-Key", s.ID, err)
	}
	h = glHeader("Merge Request Hook")
	h.Del("X-Gitlab-Event-UUID")
	if _, _, err := Reduce(signal.SourceGitLab, "gl", h, raw, received); !errors.Is(err, ErrPayload) {
		t.Errorf("no delivery: %v, want ErrPayload", err)
	}
}

// TestReduceGitLabPublishesNothing: every hook but a merge request's and a
// pipeline's publishes nothing, an issue's and a note's among them: Jam
// reads no tracker.
func TestReduceGitLabPublishesNothing(t *testing.T) {
	issue := fixture(t, signal.SourceGitLab, "issue_open")
	closed := fixture(t, signal.SourceGitLab, "issue_close")
	note := fixture(t, signal.SourceGitLab, "note_issue")
	mr := fixture(t, signal.SourceGitLab, "note_merge_request")
	commit := []byte(`{"object_kind":"note","project":{"path_with_namespace":"acme/board"},"object_attributes":{"noteable_type":"Commit"},"commit":{"id":"secret"}}`)
	snippet := []byte(`{"object_kind":"note","project":{"path_with_namespace":"acme/board"},"object_attributes":{"noteable_type":"Snippet"},"snippet":{"id":1}}`)
	push := []byte(`{"object_kind":"push","project":{"path_with_namespace":"acme/board"}}`)
	for name, c := range map[string]struct {
		hook string
		body []byte
	}{
		"issue":              {"Issue Hook", issue},
		"closed issue":       {"Issue Hook", closed},
		"confidential issue": {"Confidential Issue Hook", issue},
		"issue note":         {"Note Hook", note},
		"confidential note":  {"Confidential Note Hook", note},
		"merge request note": {"Note Hook", mr},
		"commit note":        {"Note Hook", commit},
		"snippet note":       {"Note Hook", snippet},
		"push":               {"Push Hook", push},
		"tag push":           {"Tag Push Hook", push},
		"job":                {"Job Hook", push},
	} {
		s, ok, err := Reduce(signal.SourceGitLab, "gl", glHeader(c.hook), c.body, received)
		if err != nil || ok {
			t.Errorf("%s: Reduce = %+v, %v, %v; want nothing", name, s, ok, err)
		}
	}
}

func TestReduceGitLabErrors(t *testing.T) {
	raw := fixture(t, signal.SourceGitLab, "merge_request_open")
	h := glHeader("Merge Request Hook")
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
		if _, _, err := Reduce(signal.SourceGitLab, "gl", glHeader("Merge Request Hook"), body, received); !errors.Is(err, ErrPayload) {
			t.Errorf("%s: %v, want ErrPayload", name, err)
		}
	}
	for name, c := range map[string]struct {
		hook string
		body []byte
	}{
		"merge request without iid": {"Merge Request Hook", []byte(`{"project":{"path_with_namespace":"acme/app"},"object_attributes":{"action":"open"}}`)},
		"merge request no project":  {"Merge Request Hook", []byte(`{"object_attributes":{"iid":7,"action":"open"}}`)},
		"pipeline without sha":      {"Pipeline Hook", []byte(`{"project":{"path_with_namespace":"acme/app"},"object_attributes":{"ref":"main","status":"success"}}`)},
	} {
		if _, _, err := Reduce(signal.SourceGitLab, "gl", glHeader(c.hook), c.body, received); !errors.Is(err, ErrPayload) {
			t.Errorf("%s: %v, want ErrPayload", name, err)
		}
	}
}
