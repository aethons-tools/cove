package main

import (
	"context"
	"errors"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/tracker"
)

// statusAdapterFixture is a store with project app, whose requisitioner
// block reads Linear team COV, and an empty units store.
func statusAdapterFixture(t *testing.T) (statusBoards, ident.ID) {
	t.Helper()
	st := jam.NewMemStore()
	pid := ident.New(ident.Project)
	if err := st.ApplyConfig(jam.ConfigWrite{
		Projects: []jam.Project{{ID: pid, Name: "app",
			Requisitioner: &jam.ProjectRequisitioner{Role: "worker", Linear: &tracker.Linear{Team: "COV"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	return statusBoards{st: st, units: jam.NewMemUnitStore(nil, nil)}, pid
}

func TestStatusAdapterUnknownProject(t *testing.T) {
	b, _ := statusAdapterFixture(t)
	if _, _, err := b.Board(context.Background(), string(ident.New(ident.Project))); !errors.Is(err, userui.ErrNoBoard) {
		t.Fatalf("Board(unknown project) err = %v; want ErrNoBoard", err)
	}
}

func TestStatusAdapterBoard(t *testing.T) {
	b, pid := statusAdapterFixture(t)
	board, own, err := b.Board(context.Background(), string(pid))
	if err != nil {
		t.Fatal(err)
	}
	if ub, ok := board.(unitBoard); !ok || ub.project != pid || own != "COV" {
		t.Errorf("board %T, own team %q; want the project's units, on COV", board, own)
	}
}

// A project whose requisitioner block was removed, with no units and no work
// block, has no board.
func TestStatusAdapterNoBoard(t *testing.T) {
	b, pid := statusAdapterFixture(t)
	p, _ := b.st.GetProject(string(pid))
	p.Requisitioner = nil
	if err := b.st.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{p}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Board(context.Background(), string(pid)); !errors.Is(err, userui.ErrNoBoard) {
		t.Errorf("err = %v; want ErrNoBoard", err)
	}
}
