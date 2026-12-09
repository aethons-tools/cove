package filter

import (
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/signal"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Entry
	}{
		{"github:aethons-tools/cove", Entry{Source: "github", Subject: "aethons-tools/cove"}},
		{"github:aethons-tools/cove#812", Entry{Source: "github", Subject: "aethons-tools/cove", Number: 812}},
		{"github:aethons-tools/cove@main push", Entry{Source: "github", Subject: "aethons-tools/cove", Ref: "main", What: []What{{Name: "push"}}}},
		{"GitHub:a/b#1 pull_request_review.submitted, check_suite.completed", Entry{Source: "github", Subject: "a/b", Number: 1,
			What: []What{{"pull_request_review", "submitted"}, {"check_suite", "completed"}}}},
		{"github:aethons-tools/cove@manual/goal-signal-hub push", Entry{Source: "github", Subject: "aethons-tools/cove", Ref: "manual/goal-signal-hub", What: []What{{Name: "push"}}}},
		{"linear:COV", Entry{Source: "linear", Subject: "COV"}},
		{"linear:COV-470 Comment.create", Entry{Source: "linear", Subject: "COV-470", Issue: true, What: []What{{"Comment", "create"}}}},
		{"gitlab:acme/board", Entry{Source: "gitlab", Subject: "acme/board"}},
		{"gitlab:Acme/Ops/Board#12 issues.labeled", Entry{Source: "gitlab", Subject: "Acme/Ops/Board", Number: 12, What: []What{{"issues", "labeled"}}}},
		{"intercom:chn_01abc", Entry{Source: "intercom", Subject: "chn_01abc"}},
		{"studio:w1 waiting,holding", Entry{Source: "studio", Subject: "w1", What: []What{{Name: "waiting"}, {Name: "holding"}}}},
	} {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if got.Source != c.want.Source || got.Subject != c.want.Subject || got.Issue != c.want.Issue ||
			got.Number != c.want.Number || got.Ref != c.want.Ref || len(got.What) != len(c.want.What) {
			t.Fatalf("Parse(%q) = %+v, want %+v", c.in, got, c.want)
		}
		for i := range got.What {
			if got.What[i] != c.want.What[i] {
				t.Fatalf("Parse(%q).What = %+v, want %+v", c.in, got.What, c.want.What)
			}
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, in := range []string{
		"", "github", "github:", "github:cove", "github:a/b/c", "github:a/b#", "github:a/b#0", "github:a/b#x", "github:a/b#-1",
		"github:a/b@", "github:a/*", "github:a/b@x,y", "github:a/b@x#1", "github:a/b@feat/*", "github:a/b push.x.y", "github:a/b push,", "linear:COV-", "linear:C/V",
		"gitlab:board", "gitlab:acme/board#", "gitlab:acme/board#0", "gitlab:acme//board", "gitlab:acme/../board#1", "gitlab:acme/board@main",
		"intercom:chn_1 push", "studio:w1 waiting.now", "board:brd_1", "slack:x", "intercom:" + strings.Repeat("x", MaxEntryBytes),
	} {
		if _, err := Parse(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q) err = %v, want ErrInvalid", in, err)
		}
	}
}

func TestParseListLimits(t *testing.T) {
	eight := make([]string, MaxEntries)
	for i := range eight {
		eight[i] = "linear:COV"
	}
	if got, err := ParseList(eight); err != nil || len(got) != MaxEntries {
		t.Fatalf("8 entries: %v, %v", got, err)
	}
	if _, err := ParseList(append(eight, "linear:COV")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("9 entries: err = %v", err)
	}
	if _, err := ParseList([]string{"linear:COV", "github:*"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad entry: err = %v", err)
	}
	if _, err := ParseList([]string{"intercom:" + strings.Repeat("x", MaxEntryBytes-len("intercom:"))}); err != nil {
		t.Fatalf("an entry of exactly %d bytes: %v", MaxEntryBytes, err)
	}
	if got, err := ParseList(nil); err != nil || len(got) != 0 {
		t.Fatalf("nil: %v, %v", got, err)
	}
}

func gh(g signal.GitHub) signal.Signal {
	return signal.Signal{V: 1, ID: "x", Source: signal.SourceGitHub, GitHub: &g}
}

func TestMatch(t *testing.T) {
	review := gh(signal.GitHub{Repo: "aethons-tools/cove", Event: "pull_request_review", Action: "submitted", Number: 812, Ref: "feat"})
	suite := gh(signal.GitHub{Repo: "aethons-tools/cove", Event: "check_suite", Action: "completed", Numbers: []int{811, 812}, Ref: "feat"})
	push := gh(signal.GitHub{Repo: "Aethons-Tools/Cove", Event: "push", Ref: "main"})
	branch := gh(signal.GitHub{Repo: "aethons-tools/cove", Event: "push", Ref: "manual/goal-signal-hub"})
	issue := signal.Signal{V: 1, ID: "x", Source: signal.SourceLinear, Linear: &signal.Linear{Team: "COV", Issue: "COV-470", Type: "Comment", Action: "create"}}
	note := signal.Signal{V: 1, ID: "x", Source: signal.SourceGitLab, GitLab: &signal.GitLab{
		Project: "acme/ops/board", Issue: "acme/ops/board#12", Number: 12, Event: "issue_comment", Action: "created"}}
	msg := signal.Signal{V: 1, ID: "x", Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "chn_01abc"}}
	card := signal.Signal{V: 1, ID: "x", Source: signal.SourceStudio, Studio: &signal.Studio{Session: "w1", Activity: "waiting"}}
	for _, c := range []struct {
		entry string
		sig   signal.Signal
		want  bool
	}{
		{"github:aethons-tools/cove", review, true},
		{"github:aethons-tools/other", review, false},
		{"github:aethons-tools/cove#812", review, true},
		{"github:aethons-tools/cove#812", suite, true}, // numbers holds it
		{"github:aethons-tools/cove#813", suite, false},
		{"github:aethons-tools/cove#812", push, false},
		{"github:aethons-tools/cove@main", push, true}, // case-insensitive repo
		{"github:aethons-tools/cove@MAIN push", push, true},
		{"github:aethons-tools/cove@main", review, false},
		{"github:aethons-tools/cove@manual/goal-signal-hub push", branch, true},
		{"github:aethons-tools/cove@manual/goal", branch, false},
		{"github:aethons-tools/cove@main", branch, false},
		{"github:aethons-tools/cove#812 pull_request_review", review, true},
		{"github:aethons-tools/cove#812 Pull_Request_Review.Submitted", review, true},
		{"github:aethons-tools/cove#812 pull_request_review.dismissed", review, false},
		{"github:aethons-tools/cove#812 push,check_suite.completed", suite, true},
		{"github:aethons-tools/cove#812 push", suite, false},
		{"linear:cov", issue, true},
		{"linear:AET", issue, false},
		{"linear:COV-470", issue, true},
		{"linear:COV-471", issue, false},
		{"linear:COV-470 comment.create", issue, true},
		{"linear:COV Issue", issue, false},
		{"gitlab:acme/ops/board", note, true},
		{"gitlab:Acme/Ops/Board#12", note, true},
		{"gitlab:acme/ops/board#13", note, false},
		{"gitlab:acme/ops", note, false},
		{"gitlab:acme/ops/board#12 issue_comment.created", note, true},
		{"gitlab:acme/ops/board#12 issues", note, false},
		{"github:acme/board", note, false},
		{"gitlab:acme/board", gh(signal.GitHub{Repo: "acme/board", Event: "issues"}), false},
		{"intercom:chn_01abc", msg, true},
		{"intercom:chn_01abd", msg, false},
		{"studio:w1", card, true},
		{"studio:W1 waiting", card, true},
		{"studio:w1 running", card, false},
		{"studio:w2", card, false},
		{"github:aethons-tools/cove", msg, false}, // another source
		{"intercom:chn_01abc", review, false},
	} {
		e, err := Parse(c.entry)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.entry, err)
		}
		if got := Match(e, c.sig); got != c.want {
			t.Errorf("Match(%q, %s) = %v, want %v", c.entry, c.sig.Source, got, c.want)
		}
	}
	es, _ := ParseList([]string{"linear:AET", "studio:w1"})
	if !MatchAny(es, card) || MatchAny(es, msg) {
		t.Fatal("MatchAny")
	}
}
