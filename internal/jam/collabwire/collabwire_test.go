package collabwire

import (
	"slices"
	"testing"
	"time"
)

func TestGroupLive(t *testing.T) {
	t0 := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	live := []LiveConn{
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0.Add(time.Minute)},
		{User: "usr_b", Name: "bob", Right: "ssh", Since: t0.Add(2 * time.Minute)},
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0},
		{User: "usr_a", Name: "ann", Right: "preview", Since: t0.Add(3 * time.Minute)},
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0.Add(4 * time.Minute)},
	}
	want := []LiveGroup{
		{User: "usr_a", Name: "ann", Right: "ssh", Since: t0, Count: 3},
		{User: "usr_b", Name: "bob", Right: "ssh", Since: t0.Add(2 * time.Minute), Count: 1},
		{User: "usr_a", Name: "ann", Right: "preview", Since: t0.Add(3 * time.Minute), Count: 1},
	}
	if got := GroupLive(live); !slices.Equal(got, want) {
		t.Fatalf("GroupLive =\n%+v\nwant\n%+v", got, want)
	}
	if got := GroupLive(nil); got == nil || len(got) != 0 {
		t.Fatalf("GroupLive(nil) = %#v, want empty", got)
	}
}
