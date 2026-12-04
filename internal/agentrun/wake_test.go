package agentrun

import (
	"testing"

	"github.com/aethons-tools/cove/internal/studioagent"
)

func TestRenderWakeNoReasonsIsLegacyPrompt(t *testing.T) {
	if got := renderWake(standingResumePrompt, nil); got != standingResumePrompt {
		t.Fatalf("got %q", got)
	}
	if got := renderWake(residentResumePrompt, []studioagent.WakeReason{{Kind: "squawk"}}); got != residentResumePrompt {
		t.Fatalf("squawk-only got %q", got)
	}
}

func TestRenderWakeAlarmAndSquawk(t *testing.T) {
	got := renderWake(standingResumePrompt, []studioagent.WakeReason{
		{Kind: "alarm", Alarm: "pr-watch", Note: "check the PR", Detail: "CI red"},
		{Kind: "squawk"},
	})
	want := "Alarm \"pr-watch\" fired: check the PR\nGate output:\nCI red\n" + standingResumePrompt
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestRenderWakeWithoutSquawk(t *testing.T) {
	got := renderWake(standingResumePrompt, []studioagent.WakeReason{{Kind: "idle"}, {Kind: "mystery", Detail: "x"}})
	want := "Idle timeout: no other wake arrived.\nWoken (mystery): x\nContinue."
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestWakeBoxMergesAndDedups(t *testing.T) {
	b := newWakeBox()
	b.post([]studioagent.WakeReason{{Kind: "squawk"}})
	b.post([]studioagent.WakeReason{{Kind: "squawk"}, {Kind: "alarm", Alarm: "a"}})
	b.post(nil) // a bare Wake from an older Jam: the legacy marker
	select {
	case <-b.signal():
	default:
		t.Fatal("no signal")
	}
	got := b.take()
	if len(got) != 3 || got[0].Kind != "squawk" || got[1].Alarm != "a" || got[2] != legacyWake {
		t.Fatalf("take = %+v", got)
	}
	if len(b.take()) != 0 {
		t.Fatal("take must drain")
	}
}

// A bare Wake (older Jam) is recorded as a legacy marker, so an empty take()
// always means "already answered", never "a bare wake".
func TestWakeBoxBareWakeIsLegacyMarker(t *testing.T) {
	b := newWakeBox()
	b.post(nil)
	rs := b.take()
	if len(rs) != 1 {
		t.Fatalf("bare wake take = %+v, want one legacy marker", rs)
	}
	if got := renderWake(residentResumePrompt, rs); got != residentResumePrompt {
		t.Fatalf("legacy marker renders %q", got)
	}
}

// restore puts the reasons of a delivered-but-unanswered prompt back.
func TestWakeBoxRestore(t *testing.T) {
	b := newWakeBox()
	b.post([]studioagent.WakeReason{{Kind: "alarm", Alarm: "nightly"}})
	b.take()
	b.restore()
	if rs := b.take(); len(rs) != 1 || rs[0].Alarm != "nightly" {
		t.Fatalf("after restore take = %+v", rs)
	}
	b.take() // empty take clears what is in flight
	b.restore()
	if rs := b.take(); len(rs) != 0 {
		t.Fatalf("restore after an empty take = %+v, want none", rs)
	}
}

func TestWakeLineCacheReasons(t *testing.T) {
	for kind, want := range map[string]string{
		"keep-warm":   "Keep-warm: nothing to do. End the turn with no text.",
		"compact-due": "Compact due: the cache expires soon. Put what you need next in compact_instructions or resume, and end with turn_end next: compact.",
	} {
		if got, ok := wakeLine(studioagent.WakeReason{Kind: kind}); !ok || got != want {
			t.Errorf("%s: got %q, %v; want %q", kind, got, ok, want)
		}
	}
}

// A keep-warm wake alone asks for nothing else; beside another reason it adds
// nothing to the prompt.
func TestRenderWakeKeepWarm(t *testing.T) {
	if got, want := renderWake(standingResumePrompt, []studioagent.WakeReason{{Kind: "keep-warm"}}), "Keep-warm: nothing to do. End the turn with no text."; got != want {
		t.Fatalf("keep-warm alone = %q", got)
	}
	if got := renderWake(standingResumePrompt, []studioagent.WakeReason{{Kind: "keep-warm"}, {Kind: "squawk"}}); got != standingResumePrompt {
		t.Fatalf("keep-warm with squawk = %q", got)
	}
}

// An alarm a signal fired names the signal by its source and subject, and
// nothing more of it.
func TestRenderWakeAlarmOnSignal(t *testing.T) {
	got := renderWake(standingResumePrompt, []studioagent.WakeReason{
		{Kind: "alarm", Alarm: "pr", Note: "check the PR", Detail: "reviewed", Signal: "github:aethons-tools/cove#812 pull_request_review.submitted"},
		{Kind: "gate-failed", Alarm: "ci", Detail: "exit 127 (command not found)", Signal: "github:aethons-tools/cove@main push"},
	})
	want := "Alarm \"pr\" fired on signal github:aethons-tools/cove#812 pull_request_review.submitted: check the PR\nGate output:\nreviewed\n" +
		"Alarm \"ci\" gate could not run on signal github:aethons-tools/cove@main push: exit 127 (command not found)\nContinue."
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
