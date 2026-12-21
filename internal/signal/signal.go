// Package signal is the signal hub's format and bus: the Signal record every
// "something changed" signal carries (signal-format.md), its JSON encoding
// and Pub/Sub attributes, the Bus that carries it (opened by URL with
// gocloud.dev/pubsub), a coalescing helper for consumers, and a tracker of
// each connection's health. A signal names what changed and never carries
// content. Package webhook reduces a verified GitHub, Linear or GitLab
// webhook to one signal.
package signal

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// Version is the signal format's version, the envelope's v.
const Version = 1

// MaxSize caps an encoded signal: a list that would exceed it is cut and its
// block marked truncated.
const MaxSize = 4 << 10

// Source names where a signal comes from, and so which block it carries.
type Source string

const (
	SourceGitHub   Source = "github"
	SourceLinear   Source = "linear"
	SourceGitLab   Source = "gitlab"
	SourceIntercom Source = "intercom"
	SourceStudio   Source = "studio"
	SourceBoard    Source = "board"
	SourceUnit     Source = "unit"
	SourceBooks    Source = "books"
)

// Signal is one signal: the v1 envelope and exactly the block its Source
// names (signal-format.md#the-envelope). A field that doesn't apply is left
// out of the JSON.
type Signal struct {
	V          int       `json:"v"`
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Source     Source    `json:"source"`
	Connection string    `json:"connection,omitempty"`
	Origin     string    `json:"origin,omitempty"`

	GitHub   *GitHub   `json:"github,omitempty"`
	Linear   *Linear   `json:"linear,omitempty"`
	GitLab   *GitLab   `json:"gitlab,omitempty"`
	Intercom *Intercom `json:"intercom,omitempty"`
	Studio   *Studio   `json:"studio,omitempty"`
	Board    *Board    `json:"board,omitempty"`
	Unit     *Unit     `json:"unit,omitempty"`
	Books    *Books    `json:"books,omitempty"`
}

// GitHub is a GitHub webhook's block.
type GitHub struct {
	Repo       string `json:"repo"`
	Event      string `json:"event"`
	Action     string `json:"action,omitempty"`
	Number     int    `json:"number,omitempty"`
	Numbers    []int  `json:"numbers,omitempty"`
	Ref        string `json:"ref,omitempty"`
	SHA        string `json:"sha,omitempty"`
	State      string `json:"state,omitempty"`
	Conclusion string `json:"conclusion,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// Linear is a Linear webhook's block.
type Linear struct {
	Team   string `json:"team,omitempty"`
	Issue  string `json:"issue,omitempty"`
	Type   string `json:"type"`
	Action string `json:"action,omitempty"`
	State  string `json:"state,omitempty"`
}

// GitLab is a GitLab webhook's block: an issue or a note on one, in the
// github block's shape (Event issues or issue_comment, GitHub's actions and
// states), or a merge request or a pipeline (Event merge_request or
// pipeline), which has no Issue and no Number and names its merge request
// by MR (a pipeline only when it ran for one).
type GitLab struct {
	Project string `json:"project"`
	Issue   string `json:"issue,omitempty"`
	Number  int    `json:"number,omitempty"`
	MR      string `json:"mr,omitempty"`
	Event   string `json:"event"`
	Action  string `json:"action,omitempty"`
	State   string `json:"state,omitempty"`
	SHA     string `json:"sha,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Status  string `json:"status,omitempty"`
}

// Intercom is a channel-log append's block.
type Intercom struct {
	Channel   string   `json:"channel"`
	Message   string   `json:"message,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Sessions  []string `json:"sessions,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// Studio is a session's status-card change's block.
type Studio struct {
	Session   string   `json:"session"`
	Project   string   `json:"project,omitempty"`
	Role      string   `json:"role,omitempty"`
	Phase     string   `json:"phase,omitempty"`
	Activity  string   `json:"activity,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// Board is a whiteboard change's block.
type Board struct {
	Board   string `json:"board"`
	Channel string `json:"channel,omitempty"`
}

// Unit is a unit of work's append's block (work-unit-stream.md#the-store):
// the unit's wrk_ id, its project (or each project a reference unit
// blocks), its issue's key when it has one, and the last event appended.
type Unit struct {
	Unit      string   `json:"unit"`
	Projects  []string `json:"projects,omitempty"`
	Key       string   `json:"key,omitempty"`
	Kind      string   `json:"kind"`
	Seq       int64    `json:"seq"`
	Truncated bool     `json:"truncated,omitempty"`
}

// Books is a books import's block (books.md, "The import"): the project
// whose books, requests, or map it changed, and the commit it imported.
type Books struct {
	Project string `json:"project"`
	Commit  string `json:"commit"`
}

// UnitID is a unit signal's id: the unit's id and the seq of the last event
// appended.
func UnitID(unit string, seq int64) string {
	return "unit:" + unit + ":" + strconv.FormatInt(seq, 10)
}

var (
	// ErrUnknownVersion is a signal whose v this Jam doesn't know: it is
	// dropped.
	ErrUnknownVersion = errors.New("signal: unknown version")
	// ErrInvalid is a signal that breaks the format: no id, an unknown
	// source, or not exactly its source's block.
	ErrInvalid = errors.New("signal: invalid")
	// ErrTooLarge is a signal over MaxSize even with its lists cut.
	ErrTooLarge = errors.New("signal: over 4 KiB")
)

// Validate reports whether s is a well-formed v1 signal.
func (s Signal) Validate() error {
	if s.V != Version {
		return fmt.Errorf("%w: v %d", ErrUnknownVersion, s.V)
	}
	if s.ID == "" {
		return fmt.Errorf("%w: no id", ErrInvalid)
	}
	blocks := map[Source]bool{
		SourceGitHub:   s.GitHub != nil,
		SourceLinear:   s.Linear != nil,
		SourceGitLab:   s.GitLab != nil,
		SourceIntercom: s.Intercom != nil,
		SourceStudio:   s.Studio != nil,
		SourceBoard:    s.Board != nil,
		SourceUnit:     s.Unit != nil,
		SourceBooks:    s.Books != nil,
	}
	has, ok := blocks[s.Source]
	if !ok {
		return fmt.Errorf("%w: unknown source %q", ErrInvalid, s.Source)
	}
	if !has {
		return fmt.Errorf("%w: no %s block", ErrInvalid, s.Source)
	}
	for src, present := range blocks {
		if present && src != s.Source {
			return fmt.Errorf("%w: %s block on a %s signal", ErrInvalid, src, s.Source)
		}
	}
	return nil
}

// Encode returns s as JSON, at most MaxSize: a list that would exceed it is
// cut from the end and its block marked truncated. s itself is not changed.
func Encode(s Signal) ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	s.At = s.At.UTC()
	s = s.clone()
	for {
		b, err := json.Marshal(s)
		if err != nil {
			return nil, fmt.Errorf("signal: encode: %w", err)
		}
		if len(b) <= MaxSize {
			return b, nil
		}
		if !s.cut() {
			return nil, ErrTooLarge
		}
	}
}

// clone copies s's block so cut never changes the caller's lists.
func (s Signal) clone() Signal {
	if s.GitHub != nil {
		g := *s.GitHub
		s.GitHub = &g
	}
	if s.Intercom != nil {
		c := *s.Intercom
		s.Intercom = &c
	}
	if s.Studio != nil {
		st := *s.Studio
		s.Studio = &st
	}
	if s.Unit != nil {
		u := *s.Unit
		s.Unit = &u
	}
	return s
}

// cut halves the list in s's block (dropping at least one item from its
// end), marks the block truncated, and reports whether there was a list to
// cut. A signal has one block, and each block has at most one list.
func (s *Signal) cut() bool {
	n := func(l int) int { return min(l-1, l/2) }
	switch g, c, st, u := s.GitHub, s.Intercom, s.Studio, s.Unit; {
	case g != nil && len(g.Numbers) > 0:
		g.Numbers, g.Truncated = g.Numbers[:n(len(g.Numbers))], true
	case c != nil && len(c.Sessions) > 0:
		c.Sessions, c.Truncated = c.Sessions[:n(len(c.Sessions))], true
	case st != nil && len(st.Changed) > 0:
		st.Changed, st.Truncated = st.Changed[:n(len(st.Changed))], true
	case u != nil && len(u.Projects) > 0:
		u.Projects, u.Truncated = u.Projects[:n(len(u.Projects))], true
	default:
		return false
	}
	return true
}

// unknownVersionOnce keeps Decode's warning to one per process.
var unknownVersionOnce sync.Once

// Decode parses one signal. A signal whose v is unknown returns
// ErrUnknownVersion, and the first such signal in this process logs one
// warning; a consumer drops it either way.
func Decode(b []byte) (Signal, error) {
	var s Signal
	if err := json.Unmarshal(b, &s); err != nil {
		return Signal{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if s.V != Version {
		unknownVersionOnce.Do(func() {
			slog.Warn("signal: dropping signals of an unknown version", "v", s.V, "known", Version)
		})
		return Signal{}, fmt.Errorf("%w: v %d", ErrUnknownVersion, s.V)
	}
	if err := s.Validate(); err != nil {
		return Signal{}, err
	}
	return s, nil
}

// Subject is the value a consumer filters on first: the github block's
// repo, the linear block's team, the gitlab block's issue (its ticket key),
// else its mr, else its project, the intercom block's channel, the studio
// block's session, the board block's board, the unit block's unit, or the
// books block's project.
func (s Signal) Subject() (key, value string) {
	switch {
	case s.GitHub != nil:
		return "repo", s.GitHub.Repo
	case s.Linear != nil:
		return "team", s.Linear.Team
	case s.GitLab != nil:
		switch g := s.GitLab; {
		case g.Issue != "":
			return "issue", g.Issue
		case g.MR != "":
			return "mr", g.MR
		default:
			return "project", g.Project
		}
	case s.Intercom != nil:
		return "channel", s.Intercom.Channel
	case s.Studio != nil:
		return "session", s.Studio.Session
	case s.Board != nil:
		return "board", s.Board.Board
	case s.Unit != nil:
		return "unit", s.Unit.Unit
	case s.Books != nil:
		return "project", s.Books.Project
	}
	return "", ""
}

// Attributes are s's Pub/Sub message attributes: source, v, and its subject
// when it has one (signal-format.md#pubsub-attributes).
func (s Signal) Attributes() map[string]string {
	a := map[string]string{"source": string(s.Source), "v": strconv.Itoa(s.V)}
	if k, v := s.Subject(); k != "" && v != "" {
		a[k] = v
	}
	return a
}
