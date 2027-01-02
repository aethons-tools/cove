package adminui

import (
	"slices"
	"testing"
	"time"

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
