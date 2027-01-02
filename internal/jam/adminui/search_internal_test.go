package adminui

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

type squawkList []Logged

func (l squawkList) Squawks(legacy bool) []Logged {
	if legacy {
		return nil
	}
	return l
}

// Squawk hits link straight to the Channel log, not the old intercom page
// that only redirects there.
func TestSearchSquawkLinksChannelLog(t *testing.T) {
	msgs := squawkList{{At: time.Now(), From: "zoe", Body: "deploy started", Channel: "eng"}}
	d := search(context.Background(), jam.NewMemStore(), msgs, "deploy started")
	var g *searchGroup
	for i := range d.Groups {
		if d.Groups[i].Key == "squawks" {
			g = &d.Groups[i]
		}
	}
	if g == nil || len(g.Hits) != 1 {
		t.Fatalf("squawks group = %+v", g)
	}
	const want = "/app/admin/health/intercom?q=deploy+started"
	if g.MoreURL != want || g.Hits[0].URL != want {
		t.Errorf("more = %q, hit = %q, want %q", g.MoreURL, g.Hits[0].URL, want)
	}
	if got := searchResultOf(d).Groups[0]; got.More != "health/intercom?q=deploy+started" || got.Hits[0].Path != got.More {
		t.Errorf("api group = %+v", got)
	}
}
