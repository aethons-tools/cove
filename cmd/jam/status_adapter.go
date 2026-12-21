package main

import (
	"context"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// statusBoards is the app's userui.StatusSource: a project's board listed
// from Jam's units (unitBoard), never from its tracker
// (metafore/books/architecture/usage/jam/status-page.md).
type statusBoards struct {
	st    jam.Store
	units jam.UnitStore
}

func (b statusBoards) Board(_ context.Context, project string) (tracker.BoardLister, string, error) {
	board, own, err := newUnitBoard(b.st, b.units, project)
	if err != nil {
		return nil, "", err
	}
	return board, own, nil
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
