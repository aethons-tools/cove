package adminui

import (
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/collabhttp"
	"github.com/aethons-tools/cove/internal/jam/collabwire"
)

// The Access card shows one row per (user, right), with a count.
func TestAccessCardGroupsLive(t *testing.T) {
	t0 := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	card := accessCardOf(accessCard{Enabled: true, View: collabwire.AccessView{Live: []collabwire.LiveConn{
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0.Add(time.Minute)},
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0},
		{User: "usr_a", Name: "ann", Right: "preview", Since: t0},
	}}})
	want := []LiveRow{
		{Name: "ann", Right: "ssh", Since: "Jan 2 10:00", Count: 2},
		{Name: "ann", Right: "preview", Since: "Jan 2 10:00", Count: 1},
	}
	if !slices.Equal(card.Live, want) {
		t.Fatalf("Live = %+v, want %+v", card.Live, want)
	}
}

// sshOn follows WithStudioSharing: a previews-only Jam serves no share grants.
func TestAccessCardSSHOn(t *testing.T) {
	for _, sharing := range []bool{false, true} {
		c := buildAccessCard(jam.NewMemStore(), accessDeps{live: collabhttp.NewLive(), sharing: sharing}, jam.Instance{ActorID: "ses_a"})
		if got := accessCardOf(c).SSHOn; got != sharing {
			t.Errorf("sharing=%v: sshOn = %v", sharing, got)
		}
	}
	if accessCardOf(buildAccessCard(jam.NewMemStore(), accessDeps{sharing: true}, jam.Instance{ActorID: "ses_a"})).SSHOn {
		t.Error("sshOn with collaboration off")
	}
}
