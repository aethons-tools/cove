package jam

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/links"
)

// OutboundLinks is the session assistant's links duty in the squawk path
// (session-assistant-links.md): before Jam appends a session's markdown
// post, the assistant finds its references, and Jam checks and links them.
// Every failure, and running past the duty's timeout, sends the text as it
// was.
type OutboundLinks struct {
	Client   *assistant.Client
	Resolver *links.Resolver
	Log      *slog.Logger // nil = slog.Default()
}

// SetLinks turns on the links duty for sessions whose assistant has it.
func (ic *Intercom) SetLinks(l *OutboundLinks) { ic.links = l }

// linkOutbound is text, a post by from of content type contentType, with
// its references linked, and the links part recording them (nil: none
// added, the text unchanged). Only a session's markdown text is linked.
func (ic *Intercom) linkOutbound(ctx context.Context, from ident.ID, contentType, text string) (string, []intercom.Part) {
	l := ic.links
	if l == nil || contentType == intercom.ContentPlain || !isSessionID(from) {
		return text, nil
	}
	inst, ok := ic.store.GetInstance(string(from))
	if !ok {
		return text, nil
	}
	timeout := assistantspec.DefaultTimeout(assistantspec.DutyLinks)
	if spec, err := l.Client.Specs(inst.ActorID); err == nil && spec != nil {
		if !spec.Duties.Links {
			return text, nil
		}
		timeout = spec.Timeout(assistantspec.DutyLinks)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	m := ic.LinkMap(inst)
	refs, err := assistant.Call(ctx, l.Client, inst.ActorID, assistant.Request{
		Duty: assistantspec.DutyLinks, Instruction: links.Instruction, Input: links.Input(m, text),
	}, links.Parse)
	if err != nil || len(refs) == 0 { // the client logged and recorded a failure
		return text, nil
	}
	linked, added, err := l.Resolver.Link(ctx, m, text, refs)
	if err != nil {
		l.log().Warn("assistant links not added", "session", inst.ActorID, "duty", assistantspec.DutyLinks, "error", err.Error())
		return text, nil
	}
	if len(added) == 0 {
		return text, nil
	}
	return linked, []intercom.Part{intercom.LinksPart(added)}
}

func (l *OutboundLinks) log() *slog.Logger {
	if l.Log != nil {
		return l.Log
	}
	return slog.Default()
}

// LinkMap is inst's link map: its project's tracker (the Requisitioner's
// connection), or, with no tracker configured, its units of Jam's own (a
// cut-over project's), repos:, docs-site: and live sessions, and inst's own
// open pull request. A connection that isn't live gives nothing.
func (ic *Intercom) LinkMap(inst Instance) links.Map {
	var m links.Map
	p, ok := ic.store.GetProject(orDefaultProject(inst.Project))
	if !ok {
		return m
	}
	live := func(id ident.ID, kind string) (Connection, bool) {
		c, ok := ic.store.GetConnection(id)
		return c, ok && c.Status == StatusLive && (kind == "" || c.Kind == kind)
	}
	if r := p.Requisitioner; r != nil {
		if c, ok := live(r.Connection, r.TrackerKind()); ok {
			t := &links.Tracker{Kind: c.Kind, Cred: c.CredName}
			switch {
			case r.GitHub != nil:
				t.Repo = r.GitHub.Repo
			case r.GitLab != nil:
				t.Repo, t.BaseURL = r.GitLab.Project, r.GitLab.BaseURL()
			}
			m.Tracker = t
		}
	}
	if !namesTracker(p) && ic.units != nil {
		// A cut-over project's tickets are its units: checked against
		// Jam's records, never a tracker's API.
		m.Unit = func(key string) (string, bool) {
			u, ok := ic.jamUnit(p.ID, key)
			if !ok {
				return "", false
			}
			return "/app/user/w/" + url.PathEscape(u.Key()), true
		}
	}
	for _, r := range p.Repos {
		if c, ok := live(r.Connection, "github"); ok {
			m.Repos = append(m.Repos, links.Repo{Name: r.Repo, Cred: c.CredName})
		}
	}
	m.DocsSite = p.DocsSite
	m.Session = func(label string) (string, bool) {
		var found []string
		for _, s := range ic.store.ListInstances() {
			if s.Phase != PhaseGone && sessionLabel(s) == label && SameProject(ic.store, s.Project, inst.Project) {
				found = append(found, s.ActorID)
			}
		}
		if len(found) != 1 {
			return "", false
		}
		short, err := ic.store.ShortID(context.Background(), ident.ID(found[0]))
		if err == nil {
			return "/app/user/s/" + short, true // the app links by short id (ids.md)
		}
		if !errors.Is(err, ErrNotFound) && ic.log != nil {
			ic.log.Warn("links: reading a session's short id failed", "session", found[0], "err", err.Error())
		}
		return "/app/user/s/" + found[0], true
	}
	if u, ok := ic.unitOf(inst); ok {
		for _, pr := range slices.Backward(u.PRs) {
			if pr.State == PROpen {
				m.OwnPR = pr.URL
				break
			}
		}
	}
	return m
}
