// Package filter is an alarm's signal filter (alarms.md#alarm-signals-on): the
// entries of its on list, `<source>:<subject>[ <what>,…]`, their limits, and
// Match, which says whether a signal matches one. It is pure: who may name
// what is the caller's check.
package filter

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// Limits on an alarm's on list.
const (
	MaxEntries    = 8
	MaxEntryBytes = 200
)

// ErrInvalid is an on list or entry that doesn't parse or breaks a limit.
var ErrInvalid = errors.New("invalid on entry")

// Entry is one parsed entry of an on list.
type Entry struct {
	Source signal.Source
	// Subject is the repo (github), the team or issue key (linear), the
	// project path (gitlab), the channel (intercom), the session (studio),
	// as written, or the unit's issue key or wrk_ id (unit), a GitHub or
	// GitLab key canonical.
	Subject string
	// Issue reports that a linear Subject is an issue key, not a team.
	Issue bool
	// Number is a github entry's #<n>, or a gitlab entry's #<iid>; 0 = none.
	Number int
	// MR is a gitlab entry's !<iid>, a merge request; 0 = none.
	MR int
	// Ref is a github entry's @<ref>; "" = none.
	Ref string
	// What narrows the entry to these events, types or activities; empty =
	// any.
	What []What
}

// What is one <what>: a GitHub or GitLab event, a Linear type or a studio
// activity, optionally with an action, or a unit event's whole kind
// (ci.changed: Name only).
type What struct {
	Name   string
	Action string // "" = any
}

var (
	repoRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	teamRe     = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	issueRe    = regexp.MustCompile(`^[A-Za-z0-9_]+-[0-9]+$`)
	nameRe     = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`) // a channel or a session
	refRe      = regexp.MustCompile(`^[^\s,#*]+$`)        // a branch or tag, slashes and all
	whatRe     = regexp.MustCompile(`^[A-Za-z_]+(\.[A-Za-z_]+)?$`)
	activityRe = regexp.MustCompile(`^[A-Za-z_]+$`)
)

// ParseList parses an alarm's on list: at most MaxEntries entries, each at
// most MaxEntryBytes and with no '*'. A nil or empty list is no filter.
func ParseList(on []string) ([]Entry, error) {
	if len(on) > MaxEntries {
		return nil, fmt.Errorf("%w: on takes at most %d entries", ErrInvalid, MaxEntries)
	}
	out := make([]Entry, 0, len(on))
	for _, s := range on {
		e, err := Parse(s)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Parse parses one entry.
func Parse(s string) (Entry, error) {
	bad := func(why string) (Entry, error) {
		return Entry{}, fmt.Errorf("%w %q: %s", ErrInvalid, s, why)
	}
	switch {
	case len(s) > MaxEntryBytes:
		return bad(fmt.Sprintf("at most %d bytes", MaxEntryBytes))
	case strings.Contains(s, "*"):
		return bad("no wildcards")
	}
	head, whats, _ := strings.Cut(strings.TrimSpace(s), " ")
	src, subject, ok := strings.Cut(head, ":")
	if !ok || subject == "" {
		return bad("want <source>:<subject>[ <what>,…]")
	}
	e := Entry{Source: signal.Source(strings.ToLower(src)), Subject: subject}
	switch e.Source {
	case signal.SourceGitHub:
		repo := subject
		if r, ref, ok := strings.Cut(subject, "@"); ok {
			if !refRe.MatchString(ref) {
				return bad("want github:<owner/repo>@<ref>")
			}
			repo, e.Ref = r, ref
		} else if r, n, ok := strings.Cut(subject, "#"); ok {
			num, err := strconv.Atoi(n)
			if err != nil || num <= 0 || n[0] == '+' {
				return bad("want github:<owner/repo>#<n>")
			}
			repo, e.Number = r, num
		}
		if !repoRe.MatchString(repo) {
			return bad("want github:<owner/repo>")
		}
		e.Subject = repo
	case signal.SourceGitLab:
		project := subject
		if p, n, ok := strings.Cut(subject, "!"); ok {
			num, err := strconv.Atoi(n)
			if err != nil || num <= 0 || n[0] == '+' {
				return bad("want gitlab:<group/project>!<iid>")
			}
			project, e.MR = p, num
		} else if p, n, ok := strings.Cut(subject, "#"); ok {
			num, err := strconv.Atoi(n)
			if err != nil || num <= 0 || n[0] == '+' {
				return bad("want gitlab:<group/project>#<iid>")
			}
			project, e.Number = p, num
		}
		if ticketkey.ValidProject(project) != nil {
			return bad("want gitlab:<group/project>, its full path")
		}
		e.Subject = project
	case signal.SourceLinear:
		switch {
		case issueRe.MatchString(subject):
			e.Issue = true
		case !teamRe.MatchString(subject):
			return bad("want linear:<TEAM> or linear:<KEY-n>")
		}
	case signal.SourceUnit:
		if id, err := ident.Parse(subject); err == nil && id.Kind() == ident.WorkUnit {
			break
		}
		if issueRe.MatchString(subject) {
			e.Subject = strings.ToUpper(subject) // a Linear key
			break
		}
		key, err := ticketkey.Canonical(subject)
		if err != nil {
			return bad("want unit:<key> or unit:<wrk id>")
		}
		e.Subject = key
	case signal.SourceIntercom, signal.SourceStudio:
		if !nameRe.MatchString(subject) {
			return bad(fmt.Sprintf("want %s:<%s>", e.Source, map[signal.Source]string{signal.SourceIntercom: "channel", signal.SourceStudio: "session"}[e.Source]))
		}
	default:
		return bad("source must be github, linear, gitlab, intercom, studio or unit")
	}
	if whats = strings.TrimSpace(whats); whats != "" {
		if e.Source == signal.SourceIntercom {
			return bad("an intercom entry takes no <what>")
		}
		for w := range strings.SplitSeq(whats, ",") {
			w = strings.TrimSpace(w)
			re := whatRe
			if e.Source == signal.SourceStudio {
				re = activityRe
			}
			if !re.MatchString(w) {
				return bad(fmt.Sprintf("bad <what> %q", w))
			}
			if e.Source == signal.SourceUnit {
				// A unit event's kind is whole: ci.changed has no action.
				e.What = append(e.What, What{Name: w})
				continue
			}
			name, action, _ := strings.Cut(w, ".")
			e.What = append(e.What, What{Name: name, Action: action})
		}
	}
	return e, nil
}

// Match reports whether signal s matches entry e (alarms.md#alarm-signals-on),
// case-insensitively.
func Match(e Entry, s signal.Signal) bool {
	eq := strings.EqualFold
	if !eq(string(e.Source), string(s.Source)) {
		return false
	}
	switch g, l, gl, c, st, u := s.GitHub, s.Linear, s.GitLab, s.Intercom, s.Studio, s.Unit; {
	case g != nil:
		return eq(e.Subject, g.Repo) &&
			(e.Number == 0 || g.Number == e.Number || slices.Contains(g.Numbers, e.Number)) &&
			(e.Ref == "" || eq(e.Ref, g.Ref)) &&
			e.matchWhat(g.Event, g.Action)
	case l != nil:
		subject := l.Team
		if e.Issue {
			subject = l.Issue
		}
		return eq(e.Subject, subject) && e.matchWhat(l.Type, l.Action)
	case gl != nil:
		return eq(e.Subject, gl.Project) &&
			(e.Number == 0 || gl.Number == e.Number) &&
			(e.MR == 0 || e.isMR(gl.MR)) &&
			e.matchWhat(gl.Event, gl.Action)
	case c != nil:
		return eq(e.Subject, c.Channel)
	case st != nil:
		return eq(e.Subject, st.Session) && e.matchWhat(st.Activity, "")
	case u != nil:
		return (eq(e.Subject, u.Unit) || u.Key != "" && eq(e.Subject, u.Key)) && e.matchWhat(u.Kind, "")
	}
	return false
}

// isMR reports whether mr, a gitlab signal's merge request key
// (acme/ops/app!7), is the one e names.
func (e Entry) isMR(mr string) bool {
	i := strings.LastIndex(mr, "!")
	if i < 0 {
		return false
	}
	n, err := strconv.Atoi(mr[i+1:])
	return err == nil && n == e.MR && strings.EqualFold(mr[:i], e.Subject)
}

// matchWhat reports whether name (and action) is one of e's whats; true
// when e names none.
func (e Entry) matchWhat(name, action string) bool {
	if len(e.What) == 0 {
		return true
	}
	return slices.ContainsFunc(e.What, func(w What) bool {
		return strings.EqualFold(w.Name, name) && (w.Action == "" || strings.EqualFold(w.Action, action))
	})
}

// MatchAny reports whether s matches any of entries.
func MatchAny(entries []Entry, s signal.Signal) bool {
	return slices.ContainsFunc(entries, func(e Entry) bool { return Match(e, s) })
}
