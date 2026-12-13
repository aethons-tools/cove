package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/tracker"
)

// statusBoards is the app's userui.StatusSource: a project's tracker from
// serve's lookup, and its team site with the Access service token's
// headers, its credential resolved as serveTrackerOpener resolves a
// tracker's, its board read through boards
// (metafore/books/architecture/usage/jam/status-page.md).
type statusBoards struct {
	st       jam.Store
	trackers *trackerLookup
	demanded func(string) bool // serve's full demand set (serveConfig.demandSet)
	creds    jam.CredResolver  // read when the board is opened
	boards   *boardCache       // each project's board answer, across requests
}

func (b statusBoards) Board(_ context.Context, project string) (tracker.BoardLister, site.Site, string, error) {
	pt, ok := b.trackers.forProject(project)
	if !ok || pt.draining {
		return nil, site.Site{}, "", userui.ErrNoBoard
	}
	board, ok := pt.tracker.(tracker.BoardLister)
	if !ok {
		return nil, site.Site{}, "", userui.ErrNoBoard
	}
	s, err := b.teamSite(project)
	if err != nil {
		return nil, site.Site{}, "", err
	}
	return b.boards.lister(project, board), s, ownTeam(pt.config), nil
}

// teamSite is project's team site with its Access headers; the zero Site
// for a project with no team-site.
func (b statusBoards) teamSite(project string) (site.Site, error) {
	p, ok := b.st.GetProject(project)
	if !ok || p.TeamSite == nil {
		return site.Site{}, nil
	}
	c, ok := b.st.GetConnection(p.TeamSite.Connection)
	if !ok { // no name to give: the id is all the project holds
		return site.Site{}, &site.ConnectionError{Connection: string(p.TeamSite.Connection), Err: errors.New("is not in Jam")}
	}
	connErr := func(err error) error { return &site.ConnectionError{Connection: c.Name, Err: err} }
	if c.Status != jam.StatusLive {
		return site.Site{}, connErr(fmt.Errorf("is %s, not live", c.Status))
	}
	if c.Kind != jam.AccessKind {
		return site.Site{}, connErr(fmt.Errorf("is a %s connection, want %s", c.Kind, jam.AccessKind))
	}
	if c.CredName == "" || !b.demanded(c.CredName) {
		return site.Site{}, connErr(fmt.Errorf("credential %q is not a demanded credential", c.CredName))
	}
	tok, err := b.creds.Resolve(c.CredName)
	if err != nil {
		return site.Site{}, connErr(fmt.Errorf("credential %q: %w", c.CredName, err))
	}
	id, sec, ok := strings.Cut(tok, ":")
	if !ok || id == "" || sec == "" {
		return site.Site{}, connErr(fmt.Errorf("credential %q is not <client id>:<client secret>", c.CredName))
	}
	h := http.Header{}
	h.Set("CF-Access-Client-Id", id)
	h.Set("CF-Access-Client-Secret", sec)
	return site.Site{URL: p.TeamSite.URL, Connection: c.Name, Header: h}, nil
}

// ownTeam is the requisitioner block's own tracker team key or repository,
// as its tracker names a blocker's Team.
func ownTeam(r jam.ProjectRequisitioner) string {
	switch {
	case r.Linear != nil:
		return strings.TrimSpace(r.Linear.Team)
	case r.GitHub != nil:
		return strings.TrimSpace(r.GitHub.Repo)
	case r.GitLab != nil:
		return strings.Trim(strings.TrimSpace(r.GitLab.Project), "/")
	}
	return ""
}
