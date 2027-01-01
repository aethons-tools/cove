package main

import (
	"context"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// statusBoards is the app's userui.StatusSource: a project's board listed
// from Jam's units (unitBoard), never from its tracker
// (the architecture book's status-page.md).
type statusBoards struct {
	st    jam.Store
	units jam.UnitStore
}

func (b statusBoards) Board(_ context.Context, project string) (status.BoardLister, string, error) {
	board, own, err := newUnitBoard(b.st, b.units, project)
	if err != nil {
		return nil, "", err
	}
	return board, own, nil
}
