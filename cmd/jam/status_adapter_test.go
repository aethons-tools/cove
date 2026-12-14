package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
)

// statusAdapterFixture is a store with project app, whose team site reads
// with connection team-site, whose credential is cred, and whose
// requisitioner block reads Linear team COV; and an empty units store.
func statusAdapterFixture(t *testing.T, cred string) (statusBoards, ident.ID) {
	t.Helper()
	st := jam.NewMemStore()
	cid, pid := ident.New(ident.Connection), ident.New(ident.Project)
	if err := st.ApplyConfig(jam.ConfigWrite{
		Connections: []jam.Connection{{ID: cid, Kind: jam.AccessKind, Name: "team-site", CredName: cred, Status: jam.StatusLive}},
		Projects: []jam.Project{{ID: pid, Name: "app", TeamSite: &jam.TeamSite{URL: "https://team.example.com/", Connection: cid},
			Requisitioner: &jam.ProjectRequisitioner{Role: "worker", Linear: &kit.LinearTracker{Team: "COV"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	return statusBoards{st: st, units: jam.NewMemUnitStore(nil, nil),
		demanded: func(n string) bool { return n == "cf-token" },
		creds:    jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"cf-token": {Name: "cf-token", Value: "id-1:secret-1", Literal: true}}),
	}, pid
}

func TestStatusAdapterNoRequisitioner(t *testing.T) {
	b, _ := statusAdapterFixture(t, "cf-token")
	if _, _, _, err := b.Board(context.Background(), string(ident.New(ident.Project))); !errors.Is(err, userui.ErrNoBoard) {
		t.Fatalf("Board(no requisitioner) err = %v; want ErrNoBoard", err)
	}
}

func TestStatusAdapterBoardAndTeamSite(t *testing.T) {
	b, pid := statusAdapterFixture(t, "cf-token")
	board, s, own, err := b.Board(context.Background(), string(pid))
	if err != nil {
		t.Fatal(err)
	}
	if ub, ok := board.(unitBoard); !ok || ub.project != pid || own != "COV" {
		t.Errorf("board %T, own team %q; want the project's units, on COV", board, own)
	}
	if s.URL != "https://team.example.com/" || s.Connection != "team-site" ||
		s.Header.Get("CF-Access-Client-Id") != "id-1" || s.Header.Get("CF-Access-Client-Secret") != "secret-1" {
		t.Errorf("site = %+v; want the team site with both Access headers", s)
	}
}

func TestStatusAdapterCredentialNotDemanded(t *testing.T) {
	b, pid := statusAdapterFixture(t, "other-token")
	_, _, _, err := b.Board(context.Background(), string(pid))
	var ce *site.ConnectionError
	if !errors.As(err, &ce) || ce.Connection != "team-site" || !strings.Contains(err.Error(), "team-site") {
		t.Fatalf("Board(undemanded credential) err = %v; want a ConnectionError naming team-site", err)
	}
}

func TestStatusAdapterCredentialWithoutColon(t *testing.T) {
	b, pid := statusAdapterFixture(t, "cf-token")
	b.creds = jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"cf-token": {Name: "cf-token", Value: "no-colon", Literal: true}})
	_, _, _, err := b.Board(context.Background(), string(pid))
	if !errors.As(err, new(*site.ConnectionError)) || strings.Contains(err.Error(), "no-colon") {
		t.Fatalf("Board(credential without ':') err = %v; want a ConnectionError without the value", err)
	}
}

// A project whose requisitioner block was removed has no board.
func TestStatusAdapterNoBoard(t *testing.T) {
	b, pid := statusAdapterFixture(t, "cf-token")
	p, _ := b.st.GetProject(string(pid))
	p.Requisitioner = nil
	if err := b.st.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{p}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.Board(context.Background(), string(pid)); !errors.Is(err, userui.ErrNoBoard) {
		t.Errorf("err = %v; want ErrNoBoard", err)
	}
}

// teamSiteConnection re-applies the fixture's connection as c.
func teamSiteConnection(t *testing.T, b statusBoards, pid ident.ID, c jam.Connection) {
	t.Helper()
	p, _ := b.st.GetProject(string(pid))
	c.ID = p.TeamSite.Connection
	if err := b.st.ApplyConfig(jam.ConfigWrite{Connections: []jam.Connection{c}, Projects: []jam.Project{p}}); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAdapterConnectionErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		c    jam.Connection
		want string
	}{
		"wrong kind": {jam.Connection{Kind: "linear", Name: "team-site", CredName: "cf-token", Status: jam.StatusLive}, "is a linear connection"},
		"not live":   {jam.Connection{Kind: jam.AccessKind, Name: "team-site", CredName: "cf-token", Status: jam.StatusRemoved}, "not live"},
	} {
		b, pid := statusAdapterFixture(t, "cf-token")
		teamSiteConnection(t, b, pid, tc.c)
		_, _, _, err := b.Board(context.Background(), string(pid))
		var ce *site.ConnectionError
		if !errors.As(err, &ce) || ce.Connection != "team-site" || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v; want a ConnectionError naming team-site that %s", name, err, tc.want)
		}
	}
}

func TestStatusAdapterConnectionMissing(t *testing.T) {
	b, pid := statusAdapterFixture(t, "cf-token")
	p, _ := b.st.GetProject(string(pid))
	p.TeamSite.Connection = ident.New(ident.Connection)
	if err := b.st.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{p}}); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := b.Board(context.Background(), string(pid))
	var ce *site.ConnectionError
	if !errors.As(err, &ce) || ce.Connection != string(p.TeamSite.Connection) {
		t.Fatalf("err = %v; want a ConnectionError naming the missing connection's id", err)
	}
}
