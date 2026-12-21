package signal

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func prSignal() Signal {
	return Signal{
		V:          Version,
		ID:         "github:3f1c",
		At:         time.Date(2026, 12, 3, 20, 59, 4, 0, time.UTC),
		Source:     SourceGitHub,
		Connection: "gh-acme",
		GitHub: &GitHub{
			Repo: "aethons-tools/cove", Event: "pull_request_review", Action: "submitted",
			Number: 812, Ref: "manual/goal-signal-hub", SHA: "9c0e", State: "approved",
		},
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	for _, s := range []Signal{
		prSignal(),
		{V: 1, ID: "linear:d1", At: time.Unix(1, 0).UTC(), Source: SourceLinear, Connection: "linear-acme",
			Linear: &Linear{Team: "COV", Issue: "COV-470", Type: "Issue", Action: "update", State: "In Progress"}},
		{V: 1, ID: "gitlab:e1", At: time.Unix(5, 0).UTC(), Source: SourceGitLab, Connection: "gl-acme",
			GitLab: &GitLab{Project: "acme/ops/board", Issue: "acme/ops/board#12", Number: 12, Event: "issues", Action: "closed", State: "closed"}},
		{V: 1, ID: "sqk_1", At: time.Unix(2, 0).UTC(), Source: SourceIntercom, Origin: "jam-main",
			Intercom: &Intercom{Channel: "chn_1", Message: "sqk_1", Kind: "work", Sessions: []string{"a", "b"}, Unit: "COV-1"}},
		{V: 1, ID: "ses_1:4", At: time.Unix(3, 0).UTC(), Source: SourceStudio,
			Studio: &Studio{Session: "ses_1", Project: "jam", Role: "coder", Phase: "running", Changed: []string{"phase", "focus"}}},
		{V: 1, ID: "brd_1:2", At: time.Unix(4, 0).UTC(), Source: SourceBoard, Board: &Board{Board: "brd_1", Channel: "chn_2"}},
		{V: 1, ID: UnitID("wrk_1", 7), At: time.Unix(6, 0).UTC(), Source: SourceUnit,
			Unit: &Unit{Unit: "wrk_1", Projects: []string{"prj_1"}, Key: "COV-1", Kind: "unit.reported", Seq: 7}},
		{V: 1, ID: "books:prj_1:b86eb3b1", At: time.Unix(7, 0).UTC(), Source: SourceBooks, Books: &Books{Project: "prj_1", Commit: "b86eb3b1"}},
	} {
		b, err := Encode(s)
		if err != nil {
			t.Fatalf("Encode(%s): %v", s.Source, err)
		}
		got, err := Decode(b)
		if err != nil {
			t.Fatalf("Decode(%s): %v", b, err)
		}
		if !reflect.DeepEqual(got, s) {
			t.Errorf("round trip:\n got %+v\nwant %+v", got, s)
		}
	}
}

func TestEncodeLeavesOutWhatDoesNotApply(t *testing.T) {
	s := Signal{V: 1, ID: "brd_1:1", At: time.Unix(0, 0), Source: SourceBoard, Board: &Board{Board: "brd_1"}}
	b, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"v":1,"id":"brd_1:1","at":"1970-01-01T00:00:00Z","source":"board","board":{"board":"brd_1"}}`
	if string(b) != want {
		t.Errorf("Encode = %s\nwant %s", b, want)
	}
	if strings.Contains(string(b), "null") {
		t.Errorf("Encode wrote a null: %s", b)
	}
}

func TestEncodeTruncates(t *testing.T) {
	s := prSignal()
	s.GitHub.Event = "check_suite"
	for i := range 2000 {
		s.GitHub.Numbers = append(s.GitHub.Numbers, 100000+i)
	}
	b, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxSize {
		t.Fatalf("encoded %d bytes, over %d", len(b), MaxSize)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !got.GitHub.Truncated {
		t.Error("truncated not set")
	}
	if n := len(got.GitHub.Numbers); n == 0 || n >= 2000 {
		t.Errorf("kept %d numbers, want some but not all", n)
	}
	if !reflect.DeepEqual(got.GitHub.Numbers, s.GitHub.Numbers[:len(got.GitHub.Numbers)]) {
		t.Error("cut was not from the end")
	}
	if len(s.GitHub.Numbers) != 2000 || s.GitHub.Truncated {
		t.Error("Encode changed its argument")
	}
}

// A reference unit's projects are the unit block's list: they are what is cut.
func TestEncodeTruncatesUnitProjects(t *testing.T) {
	s := Signal{V: 1, ID: UnitID("wrk_1", 3), At: time.Unix(0, 0), Source: SourceUnit, Unit: &Unit{Unit: "wrk_1", Kind: "issue.observed", Seq: 3}}
	for i := range 500 {
		s.Unit.Projects = append(s.Unit.Projects, "prj_01j9q3zzzzzzzzzzzzzzzz"+strconv.Itoa(i))
	}
	b, err := Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Unit.Truncated || len(got.Unit.Projects) == 0 || len(got.Unit.Projects) >= 500 {
		t.Errorf("kept %d projects, truncated %v; want some, truncated", len(got.Unit.Projects), got.Unit.Truncated)
	}
	if len(s.Unit.Projects) != 500 || s.Unit.Truncated {
		t.Error("Encode changed its argument")
	}
}

func TestEncodeFitsWithoutTruncating(t *testing.T) {
	b, err := Encode(prSignal())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "truncated") {
		t.Errorf("a small signal was marked truncated: %s", b)
	}
}

func TestEncodeTooLargeWithNoList(t *testing.T) {
	s := prSignal()
	s.GitHub.Ref = strings.Repeat("x", MaxSize)
	if _, err := Encode(s); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Encode = %v, want ErrTooLarge", err)
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]func(*Signal){
		"version":     func(s *Signal) { s.V = 2 },
		"no id":       func(s *Signal) { s.ID = "" },
		"source":      func(s *Signal) { s.Source = "slack" },
		"no block":    func(s *Signal) { s.GitHub = nil },
		"extra block": func(s *Signal) { s.Board = &Board{Board: "brd_1"} },
		"unit block":  func(s *Signal) { s.Unit = &Unit{Unit: "wrk_1"} },
	}
	for name, mutate := range cases {
		s := prSignal()
		mutate(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s: Validate = nil, want an error", name)
		}
		if _, err := Encode(s); err == nil {
			t.Errorf("%s: Encode = nil error", name)
		}
	}
}

func TestDecodeUnknownVersion(t *testing.T) {
	for _, body := range []string{
		`{"v":2,"id":"x","at":"2026-12-03T00:00:00Z","source":"future","future":{}}`,
		`{"id":"x","source":"github","github":{"repo":"a/b","event":"push"}}`,
	} {
		if _, err := Decode([]byte(body)); !errors.Is(err, ErrUnknownVersion) {
			t.Errorf("Decode(%s) = %v, want ErrUnknownVersion", body, err)
		}
	}
}

func TestDecodeIgnoresUnknownFields(t *testing.T) {
	s, err := Decode([]byte(`{"v":1,"id":"x","at":"2026-12-03T00:00:00Z","source":"board","board":{"board":"brd_1","new":1},"extra":true}`))
	if err != nil || s.Board.Board != "brd_1" {
		t.Errorf("Decode = %+v, %v", s, err)
	}
}

func TestDecodeNotJSON(t *testing.T) {
	if _, err := Decode([]byte("nope")); !errors.Is(err, ErrInvalid) {
		t.Errorf("Decode = %v, want ErrInvalid", err)
	}
}

func TestAttributes(t *testing.T) {
	cases := []struct {
		s    Signal
		want map[string]string
	}{
		{prSignal(), map[string]string{"source": "github", "v": "1", "repo": "aethons-tools/cove"}},
		{Signal{V: 1, Source: SourceLinear, Linear: &Linear{Team: "COV", Type: "Issue"}}, map[string]string{"source": "linear", "v": "1", "team": "COV"}},
		{Signal{V: 1, Source: SourceLinear, Linear: &Linear{Type: "IssueLabel"}}, map[string]string{"source": "linear", "v": "1"}},
		{Signal{V: 1, Source: SourceGitLab, GitLab: &GitLab{Project: "acme/ops/board", Issue: "acme/ops/board#12", Number: 12, Event: "issues"}}, map[string]string{"source": "gitlab", "v": "1", "issue": "acme/ops/board#12"}},
		{Signal{V: 1, Source: SourceGitLab, GitLab: &GitLab{Project: "acme/ops/app", MR: "acme/ops/app!7", Event: "merge_request"}}, map[string]string{"source": "gitlab", "v": "1", "mr": "acme/ops/app!7"}},
		{Signal{V: 1, Source: SourceGitLab, GitLab: &GitLab{Project: "acme/ops/app", Event: "pipeline", SHA: "def456"}}, map[string]string{"source": "gitlab", "v": "1", "project": "acme/ops/app"}},
		{Signal{V: 1, Source: SourceIntercom, Intercom: &Intercom{Channel: "chn_1"}}, map[string]string{"source": "intercom", "v": "1", "channel": "chn_1"}},
		{Signal{V: 1, Source: SourceStudio, Studio: &Studio{Session: "ses_1"}}, map[string]string{"source": "studio", "v": "1", "session": "ses_1"}},
		{Signal{V: 1, Source: SourceBoard, Board: &Board{Board: "brd_1"}}, map[string]string{"source": "board", "v": "1", "board": "brd_1"}},
		{Signal{V: 1, Source: SourceUnit, Unit: &Unit{Unit: "wrk_1", Kind: "unit.created", Seq: 1}}, map[string]string{"source": "unit", "v": "1", "unit": "wrk_1"}},
		{Signal{V: 1, Source: SourceBooks, Books: &Books{Project: "prj_1", Commit: "b86eb3b1"}}, map[string]string{"source": "books", "v": "1", "project": "prj_1"}},
	}
	for _, c := range cases {
		if got := c.s.Attributes(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Attributes(%s) = %v, want %v", c.s.Source, got, c.want)
		}
	}
}

func TestEncodeIsJSONObject(t *testing.T) {
	b, _ := Encode(prSignal())
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["github"]; !ok {
		t.Errorf("no github block in %s", b)
	}
}
