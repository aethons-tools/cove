package wakeon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/triage"
)

const (
	trSelf   = ident.ID("ses_01j9q3dddddddddddddddddddd")
	trOther  = ident.ID("ses_01j9q3eeeeeeeeeeeeeeeeeeee")
	trPerson = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa")
	trDM     = ident.ID("chn_01j9q3dm000000000000000000")
	trGroup  = ident.ID("chn_01j9q3gr000000000000000000")
	trRoom   = ident.ID("chn_01j9q3rm000000000000000000")
	trWork   = ident.ID("chn_01j9q3wk000000000000000000")
)

// fakeTriager answers every triage with result (or err), after release is
// closed when it is set; off turns triage off.
type fakeTriager struct {
	off     bool
	result  triage.Result
	err     error
	release chan struct{} // nil: answer at once
	ignore  bool          // with release: wait for it even past the deadline
	timeout time.Duration // 0: a second

	replyRelease chan struct{} // nil: post a reply at once
	replyErr     error


	mu      sync.Mutex
	calls   int
	replies []string
	replyIn []ident.ID
}

func (f *fakeTriager) TriageTimeout(string) (time.Duration, bool) {
	if f.timeout > 0 {
		return f.timeout, !f.off
	}
	return time.Second, !f.off
}

func (f *fakeTriager) Triage(ctx context.Context, _ jam.Instance, _ intercom.Squawk) (triage.Result, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.release != nil {
		if f.ignore {
			<-f.release
		} else {
			select {
			case <-f.release:
			case <-ctx.Done():
				return triage.Result{}, ctx.Err()
			}
		}
	}
	return f.result, f.err
}

func (f *fakeTriager) Reply(_ context.Context, _ jam.Instance, m intercom.Squawk, reply string) error {
	if f.replyRelease != nil {
		<-f.replyRelease
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, reply)
	f.replyIn = append(f.replyIn, m.Channel)
	return f.replyErr
}

func (f *fakeTriager) replied() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.replies)
}

func (f *fakeTriager) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// triageKit is a waiting session (trSelf) with tr as its assistant's
// triage, the dm, group, room (it joined with wake: all) and work log (it is
// the worker), and msgs in its inbox past WaitSeq 5.
type triageKit struct {
	e    *Engine
	reg  *fakeReg
	wake *fakeWaker
	tr   *fakeTriager
	now  time.Time
}

func newTriageKit(tr *fakeTriager, inst jam.Instance, msgs ...intercom.Squawk) *triageKit {
	inst.ActorID, inst.Phase, inst.WaitSeq = string(trSelf), jam.PhaseLive, 5
	if inst.Activity == "" {
		inst.Activity, inst.WaitingSince = jam.ActivityWaiting, time.Unix(1000, 0)
	}
	for i := range msgs {
		msgs[i].Seq = int64(6 + i)
		if msgs[i].ID == "" {
			msgs[i].ID = "m" + string(rune('a'+i))
		}
		if msgs[i].Body == "" {
			msgs[i].Body = "thanks!"
		}
		if msgs[i].From == "" {
			msgs[i].From = trPerson
		}
		if msgs[i].Channel == "" {
			msgs[i].Channel = trDM
		}
	}
	k := &triageKit{reg: &fakeReg{insts: []jam.Instance{inst}}, wake: &fakeWaker{}, tr: tr, now: time.Unix(2000, 0)}
	k.e = New(k.reg, k.wake, &fakeReaper{}, &fakeIdler{}, &fakeInbox{byActor: map[string][]intercom.Squawk{string(trSelf): msgs}},
		Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	k.e.SetSessionWakes(fakeHistory{}, nil, AgentWakes{Count: 8, Window: 10 * time.Minute})
	k.e.SetConversations(fakeConversations{
		chans: map[ident.ID]jam.Channel{
			trDM: {ID: trDM, Kind: jam.SourceDM}, trGroup: {ID: trGroup, Kind: jam.SourceGroup},
			trRoom: {ID: trRoom, Kind: jam.SourceRoom}, trWork: {ID: trWork, Kind: jam.SourceWork, Worker: trSelf},
		},
		members: map[ident.ID][]jam.ChannelMember{trRoom: {{ParticipantID: trSelf, Wake: jam.WakeAll}}},
	})
	k.e.SetRunningWake(&fakeCursor{reg: k.reg})
	if tr != nil {
		k.e.SetTriage(tr)
	}
	k.e.now = func() time.Time { return k.now }
	return k
}

// settle ticks until every triage started has finished, then ticks once
// more, and reports whether the session woke.
func (k *triageKit) settle(t *testing.T) bool {
	t.Helper()
	k.e.tick(context.Background())
	waitFor(t, func() bool {
		k.e.triageMu.Lock()
		defer k.e.triageMu.Unlock()
		for _, r := range k.e.triaged {
			if !r.done {
				return false
			}
		}
		return true
	}, "triage to finish")
	k.e.tick(context.Background())
	return contains(k.wake.woke, string(trSelf))
}

// A quiet result keeps the message from waking the session; a wake result
// wakes it, as without an assistant. The result is cached by (session,
// seq): later ticks don't call the model again.
func TestTriage_QuietAndWake(t *testing.T) {
	quiet := newTriageKit(&fakeTriager{result: triage.Result{}}, jam.Instance{}, intercom.Squawk{})
	if quiet.settle(t) {
		t.Fatal("a quiet message must not wake the session")
	}
	quiet.e.tick(context.Background())
	if n := quiet.tr.count(); n != 1 {
		t.Fatalf("triage calls = %d, want 1 (cached by session and seq)", n)
	}
	if _, ok := quiet.e.Quiet(string(trSelf), 6); !ok {
		t.Fatal("Quiet must report the quiet delivery")
	}

	wake := newTriageKit(&fakeTriager{result: triage.Result{Wake: true}}, jam.Instance{}, intercom.Squawk{Body: "please rebase"})
	if !wake.settle(t) {
		t.Fatal("a wake result must wake the session")
	}
	if _, ok := wake.e.Quiet(string(trSelf), 6); ok {
		t.Fatal("a woken delivery isn't quiet")
	}
}

// While its triage runs, a message doesn't wake the session; another
// message that wakes still does, at once.
func TestTriage_PendingHoldsOnlyItsMessage(t *testing.T) {
	tr := &fakeTriager{result: triage.Result{Wake: true}, release: make(chan struct{})}
	k := newTriageKit(tr, jam.Instance{}, intercom.Squawk{})
	k.e.tick(context.Background())
	if contains(k.wake.woke, string(trSelf)) {
		t.Fatal("a message still being triaged must not wake yet")
	}
	close(tr.release)
	if !k.settle(t) {
		t.Fatal("once triaged as wake, the message wakes the session")
	}

	held := &fakeTriager{release: make(chan struct{})}
	defer close(held.release)
	k = newTriageKit(held, jam.Instance{}, intercom.Squawk{}, intercom.Squawk{Body: "!! now"})
	k.e.tick(context.Background())
	if !contains(k.wake.woke, string(trSelf)) {
		t.Fatal("a message that wakes wakes at once, beside one being triaged")
	}
}

// A triage that fails or times out wakes the session, as without an
// assistant; so does one that hasn't returned past its deadline.
func TestTriage_FailureAndTimeoutWake(t *testing.T) {
	failed := newTriageKit(&fakeTriager{err: errors.New("provider error")}, jam.Instance{}, intercom.Squawk{})
	if !failed.settle(t) {
		t.Fatal("a failed triage must wake the session")
	}

	// The call honours its context: the duty's timeout (1s here) ends it.
	timedOut := newTriageKit(&fakeTriager{release: make(chan struct{})}, jam.Instance{}, intercom.Squawk{})
	if !timedOut.settle(t) {
		t.Fatal("a timed-out triage must wake the session")
	}

	// A call that never returns: past timeout and grace, the message wakes.
	stuck := &fakeTriager{release: make(chan struct{}), ignore: true}
	defer close(stuck.release)
	k := newTriageKit(stuck, jam.Instance{}, intercom.Squawk{})
	k.e.tick(context.Background())
	k.now = k.now.Add(time.Second + triageGrace - time.Millisecond)
	k.e.tick(context.Background())
	if contains(k.wake.woke, string(trSelf)) {
		t.Fatal("before its deadline a running triage holds the message")
	}
	k.now = k.now.Add(time.Millisecond)
	k.e.tick(context.Background())
	if !contains(k.wake.woke, string(trSelf)) {
		t.Fatal("an overdue triage must wake the session")
	}
}

// A call that ignores its context wakes the session at its deadline
// (timeout and grace), not on the next poll: a timer kicks the tick.
func TestTriage_OverdueKicksAtDeadline(t *testing.T) {
	stuck := &fakeTriager{release: make(chan struct{}), ignore: true, timeout: 50 * time.Millisecond}
	defer close(stuck.release)
	k := newTriageKit(stuck, jam.Instance{}, intercom.Squawk{})
	start := time.Now()
	k.e.tick(context.Background())
	select {
	case <-k.e.kick:
	case <-time.After(stuck.timeout + triageGrace + time.Second):
		t.Fatal("no kick at the overdue deadline")
	}
	if d := time.Since(start); d < stuck.timeout+triageGrace {
		t.Fatalf("kicked after %v, before the deadline", d)
	}
	k.now = k.now.Add(stuck.timeout + triageGrace)
	k.e.tick(context.Background())
	if !contains(k.wake.woke, string(trSelf)) {
		t.Fatal("the kicked tick must wake the session")
	}
}

// The quiet result is cached before its reply posts: a slow post doesn't
// make the delivery overdue, and the batch shows the reply. A triage that
// went overdue (and woke the session) posts no reply.
func TestTriage_ReplyAfterResult(t *testing.T) {
	tr := &fakeTriager{result: triage.Result{Reply: "You're welcome!"}, replyRelease: make(chan struct{})}
	k := newTriageKit(tr, jam.Instance{}, intercom.Squawk{})
	k.e.tick(context.Background())
	waitFor(t, func() bool { _, quiet := k.e.Quiet(string(trSelf), 6); return quiet }, "the quiet result")
	k.now = k.now.Add(time.Hour) // the post outlasts the deadline
	k.e.tick(context.Background())
	if contains(k.wake.woke, string(trSelf)) {
		t.Fatal("a slow reply post must not make the delivery overdue")
	}
	close(tr.replyRelease)
	waitFor(t, func() bool { return tr.replied() == 1 }, "the reply")
	if reply, _ := k.e.Quiet(string(trSelf), 6); reply != "You're welcome!" {
		t.Fatalf("reply = %q, want it shown", reply)
	}

	late := &fakeTriager{result: triage.Result{Reply: "You're welcome!"}, release: make(chan struct{}), ignore: true}
	k = newTriageKit(late, jam.Instance{}, intercom.Squawk{})
	k.e.tick(context.Background())
	k.now = k.now.Add(time.Second + triageGrace)
	k.e.tick(context.Background())
	if !contains(k.wake.woke, string(trSelf)) {
		t.Fatal("an overdue triage must wake the session")
	}
	close(late.release)
	select {
	case <-k.e.kick: // runTriage's, after it returned
	case <-time.After(time.Second):
		t.Fatal("the late triage never finished")
	}
	time.Sleep(20 * time.Millisecond)
	if n := late.replied(); n != 0 {
		t.Fatalf("an overdue triage posted %d replies, want 0", n)
	}
}

// A reply already posted by an earlier triage of the same message (its id
// is a duplicate) is kept for the batch; any other post failure drops it.
func TestTriage_ReplyPostErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"duplicate id": {fmt.Errorf("%w: %q", intercom.ErrDuplicateID, "assistant:x:6"), "You're welcome!"},
		"other error":  {errors.New("store down"), ""},
	} {
		tr := &fakeTriager{result: triage.Result{Reply: "You're welcome!"}, replyErr: tc.err}
		k := newTriageKit(tr, jam.Instance{}, intercom.Squawk{})
		if k.settle(t) {
			t.Errorf("%s: a quiet result must not wake", name)
		}
		waitFor(t, func() bool { return tr.replied() == 1 }, "the reply")
		waitFor(t, func() bool { reply, _ := k.e.Quiet(string(trSelf), 6); return reply == tc.want }, name+": the batch's reply")
		if _, quiet := k.e.Quiet(string(trSelf), 6); !quiet {
			t.Errorf("%s: the result must stay quiet", name)
		}
	}
}

// Messages that always wake: Jam doesn't call the model for them.
func TestTriage_AlwaysWakes(t *testing.T) {
	answer := intercom.AskPart(intercom.AskEvent{Event: intercom.AskEventAnswer, AskID: "ask1", Choice: "yes"})
	file := intercom.Part{Type: "image/png", Ref: "blb_01j9q3ffffffffffffffffffff", Name: "a.png", Size: 1}
	for name, tc := range map[string]struct {
		inst jam.Instance
		m    intercom.Squawk
	}{
		"!! bypass":                     {m: intercom.Squawk{Body: "!! thanks"}},
		"!! after whitespace":           {m: intercom.Squawk{Body: "  !!thanks"}},
		"a person, while it has an ask": {inst: jam.Instance{OpenAsks: 1}, m: intercom.Squawk{}},
		"a person, after needs-input":   {inst: jam.Instance{Report: &jam.TicketReport{State: jam.ReportNeedsInput}}, m: intercom.Squawk{}},
		"a person, after escalate":      {inst: jam.Instance{EscalationAsked: true}, m: intercom.Squawk{}},
		"an account, after escalate":    {inst: jam.Instance{EscalationAsked: true}, m: intercom.Squawk{From: "acc_01j9q3aaaaaaaaaaaaaaaaaaaa"}},
		"an ask answer":                 {m: intercom.Squawk{Parts: []intercom.Part{answer}}},
		"a call-in notice":              {m: intercom.Squawk{ID: "callin:" + string(trRoom) + ":" + string(trSelf) + ":1", Channel: trRoom}},
		"an attachment":                 {m: intercom.Squawk{Parts: []intercom.Part{file}}},
		"a room mention":                {m: intercom.Squawk{Channel: trRoom, Parts: []intercom.Part{intercom.MentionsPart([]ident.ID{trSelf})}}},
		"a nag command": {inst: jam.Instance{SessionKind: jam.SessionKindPersonal},
			m: intercom.Squawk{Body: "keep", ReplyTo: jam.NagMessageID(string(trSelf), time.Unix(50_000, 7))}},
	} {
		tr := &fakeTriager{}
		k := newTriageKit(tr, tc.inst, tc.m)
		k.e.tick(context.Background())
		if !contains(k.wake.woke, string(trSelf)) {
			t.Errorf("%s: must wake at once", name)
		}
		if tr.count() != 0 {
			t.Errorf("%s: triage called %d times, want 0", name, tr.count())
		}
	}

	// Another session's message while it asks for a person is triaged.
	tr := &fakeTriager{}
	k := newTriageKit(tr, jam.Instance{OpenAsks: 1}, intercom.Squawk{From: trOther})
	if k.settle(t) || tr.count() != 1 {
		t.Fatalf("a session's message is triaged even while asking for a person (woke, calls = %v, %d)", contains(k.wake.woke, string(trSelf)), tr.count())
	}
	// A room message it gets by wake: all, unmentioned, is triaged.
	tr = &fakeTriager{}
	k = newTriageKit(tr, jam.Instance{}, intercom.Squawk{Channel: trRoom})
	if k.settle(t) || tr.count() != 1 {
		t.Fatal("an unmentioned room message is triaged")
	}
}

// Without a triager, with triage off, or with messages muted, nothing is
// triaged: every message wakes as before (muted: none does).
func TestTriage_OffBehavesAsBefore(t *testing.T) {
	none := newTriageKit(nil, jam.Instance{}, intercom.Squawk{})
	none.e.tick(context.Background())
	if !contains(none.wake.woke, string(trSelf)) {
		t.Fatal("without triage a message wakes at once")
	}
	off := &fakeTriager{off: true}
	k := newTriageKit(off, jam.Instance{}, intercom.Squawk{})
	k.e.tick(context.Background())
	if !contains(k.wake.woke, string(trSelf)) || off.count() != 0 {
		t.Fatal("with triage off a message wakes at once, untriaged")
	}
	muted := &fakeTriager{}
	k = newTriageKit(muted, jam.Instance{MessagesMuted: true}, intercom.Squawk{})
	k.e.tick(context.Background())
	if muted.count() != 0 {
		t.Fatal("a muted session's messages aren't triaged")
	}
}

// A quiet message never advances WaitSeq, and a running session isn't
// woken (its resume prompt doesn't get it); a later message that wakes
// does advance past it.
func TestTriage_QuietRunningSession(t *testing.T) {
	tr := &fakeTriager{}
	k := newTriageKit(tr, jam.Instance{Activity: jam.ActivityRunning}, intercom.Squawk{})
	if k.settle(t) {
		t.Fatal("a quiet message must not wake a running session")
	}
	if got := k.reg.insts[0].WaitSeq; got != 5 {
		t.Fatalf("WaitSeq = %d, want 5: a quiet message doesn't advance it", got)
	}
}

// The reply is posted only in a dm or a group, and only when it is at most
// 280 characters with no URL, @ or line break; otherwise it is dropped and
// the result stays quiet.
func TestTriage_ReplyRules(t *testing.T) {
	for name, tc := range map[string]struct {
		channel ident.ID
		reply   string
		posted  bool
	}{
		"dm":                {trDM, "You're welcome!", true},
		"group":             {trGroup, "You're welcome!", true},
		"room":              {trRoom, "You're welcome!", false},
		"work log":          {trWork, "You're welcome!", false},
		"280 characters":    {trDM, strings.Repeat("é", 280), true},
		"281 characters":    {trDM, strings.Repeat("é", 281), false},
		"a URL":             {trDM, "see https://example.com", false},
		"a www host":        {trDM, "see www.example.com", false},
		"an @":              {trDM, "thanks @alice", false},
		"a line break":      {trDM, "thanks\nbye", false},
		"a carriage return": {trDM, "thanks\rbye", false},
	} {
		tr := &fakeTriager{result: triage.Result{Reply: tc.reply}}
		k := newTriageKit(tr, jam.Instance{}, intercom.Squawk{Channel: tc.channel})
		if k.settle(t) {
			t.Errorf("%s: a quiet result must not wake", name)
		}
		if tc.posted { // posted after the result is cached
			waitFor(t, func() bool { return tr.replied() == 1 }, name+": the reply")
		}
		reply, quiet := k.e.Quiet(string(trSelf), 6)
		if !quiet {
			t.Errorf("%s: the result must stay quiet", name)
		}
		if got := tr.replied() == 1; got != tc.posted {
			t.Errorf("%s: posted = %v, want %v", name, got, tc.posted)
			continue
		}
		if tc.posted && (reply != tc.reply || tr.replyIn[0] != tc.channel) {
			t.Errorf("%s: reply %q in %s, want %q in %s", name, reply, tr.replyIn[0], tc.reply, tc.channel)
		}
		if !tc.posted && reply != "" {
			t.Errorf("%s: a dropped reply isn't shown, got %q", name, reply)
		}
	}
}

// An assistant's reply wakes no session, and doesn't count toward the
// agent-to-agent limit.
func TestTriage_ReplyWakesNoSessionNorCounts(t *testing.T) {
	by := []intercom.Part{intercom.ByPart(intercom.ByAssistant)}
	k := newTriageKit(nil, jam.Instance{}, intercom.Squawk{From: trOther, Body: "You're welcome!", Parts: by})
	k.e.tick(context.Background())
	if contains(k.wake.woke, string(trSelf)) {
		t.Fatal("an assistant's reply must wake no session")
	}

	// Two sessions' messages and, between them, an assistant's reply: with a
	// limit of 3 the reply doesn't count, so a person's message before them
	// keeps the limit from tripping.
	p, s := limitPerson, limitSes
	reply := limitMsg(3, s, 3)
	reply.Parts = by
	if !limitRun([]intercom.Squawk{limitMsg(1, p, 1), limitMsg(2, s, 2), reply, limitMsg(4, s, 4), limitMsg(5, s, 5)}, fakeResumes{}) {
		t.Fatal("an assistant's reply must not count toward the agent-to-agent limit")
	}
}
