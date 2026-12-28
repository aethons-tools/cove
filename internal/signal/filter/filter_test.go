package filter

import (
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/signal"
)

const wrk = "wrk_01m9x24essn2bjxx9xcy82mct7"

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
		{"gitlab:acme/board", Entry{Source: "gitlab", Subject: "acme/board"}},
		{"gitlab:Acme/Ops/App!7 merge_request.approved,pipeline", Entry{Source: "gitlab", Subject: "Acme/Ops/App", MR: 7,
			What: []What{{"merge_request", "approved"}, {Name: "pipeline"}}}},
		{"unit:COV-812 ci.changed,pr.reviewed", Entry{Source: "unit", Subject: "COV-812", What: []What{{Name: "ci.changed"}, {Name: "pr.reviewed"}}}},
		{"unit:cov-812", Entry{Source: "unit", Subject: "COV-812"}},
		{"unit:Acme/App#012", Entry{Source: "unit", Subject: "acme/app#12"}},
		{"unit:acme/ops/board#3", Entry{Source: "unit", Subject: "acme/ops/board#3"}},
		{"unit:" + wrk, Entry{Source: "unit", Subject: wrk}},
		{"intercom:chn_01abc", Entry{Source: "intercom", Subject: "chn_01abc"}},
		{"studio:w1 waiting,holding", Entry{Source: "studio", Subject: "w1", What: []What{{Name: "waiting"}, {Name: "holding"}}}},
	} {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if got.Source != c.want.Source || got.Subject != c.want.Subject ||
			got.Number != c.want.Number || got.MR != c.want.MR || got.Ref != c.want.Ref || len(got.What) != len(c.want.What) {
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
		"github:a/b@", "github:a/*", "github:a/b@x,y", "github:a/b@x#1", "github:a/b@feat/*", "github:a/b push.x.y", "github:a/b push,", "linear:COV", "linear:COV-470", "linear:COV-", "linear:C/V",
		"gitlab:board", "gitlab:acme/board#", "gitlab:acme/board#0", "gitlab:acme/board#12", "gitlab:Acme/Ops/Board#12 issues.labeled", "gitlab:acme//board", "gitlab:acme/../board#1", "gitlab:acme/board@main",
		"gitlab:acme/board!", "gitlab:acme/board!0", "gitlab:acme/board!+1", "gitlab:acme/board!x", "gitlab:board!1", "gitlab:acme/board!1#2", "gitlab:acme/board#1!2",
		"unit:", "unit:COV", "unit:wrk_1", "unit:ses_01m9x24essn2bjxx9xcy82mct7", "unit:acme/app!7", "unit:COV-812 ci.changed.x", "unit:COV-812 ci-changed",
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
		eight[i] = "studio:w1"
	}
	if got, err := ParseList(eight); err != nil || len(got) != MaxEntries {
		t.Fatalf("8 entries: %v, %v", got, err)
	}
	if _, err := ParseList(append(eight, "studio:w1")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("9 entries: err = %v", err)
	}
	if _, err := ParseList([]string{"studio:w1", "github:*"}); !errors.Is(err, ErrInvalid) {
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
	msg := signal.Signal{V: 1, ID: "x", Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "chn_01abc"}}
	card := signal.Signal{V: 1, ID: "x", Source: signal.SourceStudio, Studio: &signal.Studio{Session: "w1", Activity: "waiting"}}
	gl := func(g signal.GitLab) signal.Signal {
		return signal.Signal{V: 1, ID: "x", Source: signal.SourceGitLab, GitLab: &g}
	}
	approved := gl(signal.GitLab{Project: "acme/ops/app", MR: "acme/ops/app!7", Event: "merge_request", Action: "approved"})
	mrPipeline := gl(signal.GitLab{Project: "acme/ops/app", MR: "acme/ops/app!7", Event: "pipeline", SHA: "abc", Ref: "feat", Status: "success"})
	branchPipeline := gl(signal.GitLab{Project: "acme/ops/app", Event: "pipeline", SHA: "abc", Ref: "feat", Status: "success"})
	otherMR := gl(signal.GitLab{Project: "acme/ops/app", MR: "acme/ops/app!70", Event: "merge_request", Action: "approved"})
	unit := func(kind string) signal.Signal {
		return signal.Signal{V: 1, ID: "x", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: wrk, Key: "COV-812", Kind: kind, Seq: 4}}
	}
	ghUnit := signal.Signal{V: 1, ID: "x", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: wrk, Key: "acme/app#12", Kind: "pr.observed"}}
	native := signal.Signal{V: 1, ID: "x", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: wrk, Kind: "unit.created"}}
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
		{"gitlab:acme/ops", approved, false},
		{"github:acme/app", approved, false},
		{"gitlab:acme/board", gh(signal.GitHub{Repo: "acme/board", Event: "pull_request"}), false},
		{"gitlab:acme/ops/app!7", approved, true},
		{"gitlab:Acme/Ops/App!7 merge_request.approved", approved, true},
		{"gitlab:acme/ops/app!7 merge_request.merged", approved, false},
		{"gitlab:acme/ops/app!7 pipeline", mrPipeline, true}, // its merge request pipelines
		{"gitlab:acme/ops/app!7", branchPipeline, false},     // a branch pipeline names none
		{"gitlab:acme/ops/app!7", otherMR, false},
		{"gitlab:acme/ops/app", branchPipeline, true},
		{"unit:COV-812", unit("ci.changed"), true},
		{"unit:cov-812 ci.changed", unit("ci.changed"), true}, // the whole kind
		{"unit:COV-812 CI.Changed", unit("ci.changed"), true},
		{"unit:COV-812 ci", unit("ci.changed"), false}, // no name and action split
		{"unit:COV-812 ci.changed", unit("pr.reviewed"), false},
		{"unit:COV-812 ci.changed,pr.reviewed", unit("pr.reviewed"), true},
		{"unit:COV-813", unit("ci.changed"), false},
		{"unit:" + wrk, unit("ci.changed"), true},
		{"unit:Acme/App#12 pr.observed", ghUnit, true},
		{"unit:" + wrk + " unit.created", native, true},
		{"unit:COV-812", native, false},
		{"unit:COV-812", approved, false}, // another source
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
	es, _ := ParseList([]string{"intercom:chn_01abd", "studio:w1"})
	if !MatchAny(es, card) || MatchAny(es, msg) {
		t.Fatal("MatchAny")
	}
}

// TestParseRefusesTrackers: Jam reads no tracker, so a linear entry, and a
// gitlab entry naming an issue, are refused with a message that says so.
func TestParseRefusesTrackers(t *testing.T) {
	for _, in := range []string{"linear:COV", "Linear:COV-470 Comment.create", "gitlab:acme/board#12"} {
		_, err := Parse(in)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Jam reads no tracker") || !strings.Contains(err.Error(), "unit:<key>") {
			t.Errorf("Parse(%q) err = %v, want a refusal naming the unit instead", in, err)
		}
	}
}
