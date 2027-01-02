package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// recNotifier records the notices the nagger posts (Intercom.Notify's own
// behaviour — as the session, into its chat with its owner — is jam's test).
type recNotifier struct{ got []intercom.Squawk }

func (r *recNotifier) Notify(inst jam.Instance, id, body string) (intercom.Squawk, error) {
	if id == "" {
		id = "n" + string(rune('0'+len(r.got)))
	}
	m := intercom.Squawk{Seq: int64(len(r.got) + 1), ID: id, From: ident.ID(inst.ActorID), Body: body}
	r.got = append(r.got, m)
	return m, nil
}

var nagInst = jam.Instance{
	ActorID: "pers-1", Project: "acme", Role: "pair", Owner: "alice",
	SessionKind: jam.SessionKindPersonal, Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting,
}

// Nag and NotifyReclaimed append a squawk from the cove to its owner, stamped
// with the project, through the log's normal append path (id, time and Seq
// assigned like any squawk). The nag offers keep/release: the dm has only its
// owner and the session.
func TestIntercomNaggerAppendsSquawks(t *testing.T) {
	lg := &recNotifier{}
	n := intercomNagger{log: lg}
	ctx := context.Background()
	if err := n.Nag(ctx, nagInst, 4*time.Hour+29*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyReclaimed(ctx, nagInst, 72*time.Hour+30*time.Minute); err != nil {
		t.Fatal(err)
	}
	got := lg.got
	if len(got) != 2 {
		t.Fatalf("posted %d notices, want 2: %+v", len(got), got)
	}
	if want := `Your personal session pers-1 (pair) has been idle for 4h. Reply to this message to pick it back up, or release it with: jam session release pers-1. Reply "keep" to keep it, or "release" to end it.`; got[0].Body != want {
		t.Fatalf("nag body = %q\nwant       %q", got[0].Body, want)
	}
	if want := "Reclaimed your personal session pers-1 (pair) after 3d 0h 30m without a reply."; got[1].Body != want {
		t.Fatalf("reclaim body = %q\nwant         %q", got[1].Body, want)
	}
}

// A nag carries a recognizable id (jam.NagMessageID) so a reply to it can be
// told apart from a reply to anything else the cove sent.
func TestNagCarriesNagID(t *testing.T) {
	lg := &recNotifier{}
	at := time.Date(2026, 9, 27, 10, 0, 0, 0, time.UTC)
	n := intercomNagger{log: lg, now: func() time.Time { return at }}
	if err := n.Nag(context.Background(), nagInst, 5*time.Hour); err != nil {
		t.Fatal(err)
	}
	got := lg.got
	if len(got) != 1 || got[0].ID != jam.NagMessageID("pers-1", at) || !jam.IsNagReply(got[0].ID, "pers-1") {
		t.Fatalf("nag = %+v, want id %q", got, jam.NagMessageID("pers-1", at))
	}
}

// The keep/release confirmations are sent as the cove to its owner, like nags.
func TestNaggerConfirmations(t *testing.T) {
	lg := &recNotifier{}
	n := intercomNagger{log: lg}
	ctx := context.Background()
	if err := n.NotifyKept(ctx, nagInst, 4*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyReleased(ctx, nagInst); err != nil {
		t.Fatal(err)
	}
	got := lg.got
	if len(got) != 2 {
		t.Fatalf("posted %d, want 2", len(got))
	}
	for _, m := range got {
		if jam.IsNagReply(m.ID, "pers-1") {
			t.Fatalf("a confirmation is not a nag: %q", m.ID)
		}
	}
	if want := "Keeping your personal session pers-1 (pair). Next reminder in 4h."; got[0].Body != want {
		t.Fatalf("kept body = %q\nwant      %q", got[0].Body, want)
	}
	if want := "Released your personal session pers-1 (pair)."; got[1].Body != want {
		t.Fatalf("released body = %q\nwant          %q", got[1].Body, want)
	}
}

func TestFormatIdle(t *testing.T) {
	for d, want := range map[time.Duration]string{
		45 * time.Second:                 "1m",
		59 * time.Minute:                 "59m",
		4 * time.Hour:                    "4h",
		4*time.Hour + 30*time.Minute:     "4h 30m",
		24 * time.Hour:                   "1d",
		49*time.Hour + 10*time.Second:    "2d 1h",
		72*time.Hour + 30*time.Minute:    "3d 0h 30m",
		4*time.Hour + 29*time.Second:     "4h",
		26*time.Hour + 5*time.Minute + 1: "1d 2h 5m",
	} {
		if got := formatIdle(d); got != want {
			t.Errorf("formatIdle(%v) = %q, want %q", d, got, want)
		}
	}
}

// NotifyEnded tells a personal session's owner it ended itself; an ownerless
// session (standing, ticket) gets no notice.
func TestIntercomNaggerNotifyEnded(t *testing.T) {
	lg := &recNotifier{}
	n := intercomNagger{log: lg}
	if err := n.NotifyEnded(context.Background(), nagInst, "wrapped up"); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyEnded(context.Background(), jam.Instance{ActorID: "s1", Project: "acme"}, "x"); err != nil {
		t.Fatal(err)
	}
	got := lg.got
	if len(got) != 1 || got[0].From != "pers-1" || !strings.Contains(got[0].Body, "wrapped up") {
		t.Fatalf("sent %+v; want one notice from pers-1, none for the ownerless session", got)
	}
}

// The hold notice is posted as the session into its default channel, whatever
// its kind (no owner needed), and says how long the tunnels held it.
func TestHoldNotifierPostsNotice(t *testing.T) {
	lg := &recNotifier{}
	inst := jam.Instance{ActorID: "tkt-1", Project: "acme", Role: "coder"}
	if err := (holdNotifier{log: lg}).NotifyHoldEnded(context.Background(), inst, 8*time.Hour+15*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(lg.got) != 1 {
		t.Fatalf("posted %d notices, want 1", len(lg.got))
	}
	if want := "Closed the SSH and preview connections to tkt-1 (coder): they held its studio open for 8h, past the collaboration hold limit. Its wait timers run again; a new connection doesn't hold it open until the session next runs."; lg.got[0].Body != want {
		t.Fatalf("body = %q\nwant   %q", lg.got[0].Body, want)
	}
}
