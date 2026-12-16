package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// fakeCommander connects after connectAfter Connected polls and records the
// commands it is sent.
type fakeCommander struct {
	connectAfter, polls int
	sent                []string
}

func (f *fakeCommander) live() bool { return f.polls >= f.connectAfter }

func (f *fakeCommander) Interrupt(id, by string) bool {
	f.sent = append(f.sent, "interrupt "+id+" "+by)
	return f.live()
}

func (f *fakeCommander) Compact(id, by, instructions string) bool {
	f.sent = append(f.sent, "compact "+id+" "+by+" "+instructions)
	return f.live()
}

func (f *fakeCommander) Clear(id, by string) bool {
	f.sent = append(f.sent, "clear "+id+" "+by)
	return f.live()
}

func (f *fakeCommander) Connected(string) bool {
	f.polls++
	return f.live()
}

type stubResumer struct{ resumed []string }

func (s *stubResumer) Resume(_ context.Context, id string) error {
	s.resumed = append(s.resumed, id)
	return nil
}

func TestSessionOpsCommandResumesIdled(t *testing.T) {
	cmd, res := &fakeCommander{connectAfter: 2}, &stubResumer{}
	o := sessionOps{res: res, cmd: cmd, connectWait: time.Second, connectPoll: time.Millisecond}
	if err := o.Command(t.Context(), jam.Instance{ActorID: "w1", Phase: jam.PhaseIdled}, jam.CmdClear, "Bob"); err != nil {
		t.Fatalf("Command: %v", err)
	}
	if len(res.resumed) != 1 || res.resumed[0] != "w1" {
		t.Errorf("resumed %v, want [w1]", res.resumed)
	}
	if len(cmd.sent) != 1 || cmd.sent[0] != "clear w1 Bob" {
		t.Errorf("sent %v, want [clear w1 Bob]", cmd.sent)
	}
}

func TestSessionOpsCommandNeverConnects(t *testing.T) {
	cmd, res := &fakeCommander{connectAfter: 1 << 30}, &stubResumer{}
	o := sessionOps{res: res, cmd: cmd, connectWait: 50 * time.Millisecond, connectPoll: time.Millisecond}
	if err := o.Command(t.Context(), jam.Instance{ActorID: "w1", Phase: jam.PhaseIdled}, jam.CmdClear, "Bob"); err == nil {
		t.Fatal("Command succeeded with no stream")
	}
	if len(cmd.sent) != 0 {
		t.Errorf("sent %v to a session that never connected", cmd.sent)
	}
}

func TestSessionOpsCommandLive(t *testing.T) {
	tests := []struct {
		name string
		cmd  jam.SessionCommand
		want string
	}{
		{"interrupt", jam.CmdInterrupt, "interrupt w1 Bob"},
		{"compact", jam.CmdCompact, "compact w1 Bob " + jam.CompactInstructions},
		{"clear", jam.CmdClear, "clear w1 Bob"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, res := &fakeCommander{}, &stubResumer{}
			o := sessionOps{res: res, cmd: cmd}
			if err := o.Command(t.Context(), jam.Instance{ActorID: "w1", Phase: jam.PhaseLive}, tt.cmd, "Bob"); err != nil {
				t.Fatalf("Command: %v", err)
			}
			if len(res.resumed) != 0 {
				t.Errorf("resumed a live session: %v", res.resumed)
			}
			if len(cmd.sent) != 1 || cmd.sent[0] != tt.want {
				t.Errorf("sent %v, want [%s]", cmd.sent, tt.want)
			}
		})
	}
	// No live stream: the sender's false is an error.
	o := sessionOps{res: &stubResumer{}, cmd: &fakeCommander{connectAfter: 1 << 30}}
	if err := o.Command(t.Context(), jam.Instance{ActorID: "w1", Phase: jam.PhaseLive}, jam.CmdInterrupt, "Bob"); err == nil {
		t.Error("Command succeeded with no stream")
	}
}

type stubLines struct {
	calls []string
	err   error
}

func (s *stubLines) SetMission(id, mission string) error {
	s.calls = append(s.calls, "mission:"+id+"="+mission)
	return s.err
}

func (s *stubLines) SetFocus(id, focus string) error {
	s.calls = append(s.calls, "focus:"+id+"="+focus)
	return s.err
}

func TestSessionOpsClearResetsMissionAndFocus(t *testing.T) {
	inst := jam.Instance{ActorID: "w1", Phase: jam.PhaseLive}
	tests := []struct {
		name      string
		cmd       jam.SessionCommand
		connected bool
		setErr    error
		wantCalls []string
		wantErr   bool
	}{
		{"clear sent", jam.CmdClear, true, nil, []string{"mission:w1=", "focus:w1="}, false},
		{"interrupt leaves it", jam.CmdInterrupt, true, nil, nil, false},
		{"compact leaves it", jam.CmdCompact, true, nil, nil, false},
		{"clear not sent", jam.CmdClear, false, nil, nil, true},
		{"setter error is not fatal", jam.CmdClear, true, errors.New("boom"), []string{"mission:w1=", "focus:w1="}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connectAfter := 0
			if !tt.connected {
				connectAfter = 1 << 30
			}
			m := &stubLines{err: tt.setErr}
			o := sessionOps{res: &stubResumer{}, cmd: &fakeCommander{connectAfter: connectAfter}, lines: m}
			err := o.Command(t.Context(), inst, tt.cmd, "Bob")
			if (err != nil) != tt.wantErr {
				t.Errorf("Command err = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(m.calls, tt.wantCalls) {
				t.Errorf("status-line calls %v, want %v", m.calls, tt.wantCalls)
			}
		})
	}
}

var _ sessionCommander = (*fakeCommander)(nil)

// Upgrade queues by session id for an ephemeral and a personal session,
// unforced, and answers its state; UpgradeState reads it back by id. A
// session that ended is refused.
func TestSessionOpsUpgradeBySessionID(t *testing.T) {
	store := jam.NewMemStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := jam.NewSupervisor(store, aliveLauncher{}, "holder-test", time.Minute, 30*time.Second, nil, log)
	o := sessionOps{store: store, sup: sup}
	for _, kind := range []string{"", jam.SessionKindPersonal} {
		inst := jam.Instance{ActorID: "ses_" + kind, Project: "p", Role: "dev", SessionKind: kind,
			Phase: jam.PhaseLive, Recoverable: true, ImageTag: "jam-dev:old"}
		if err := store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		if got, err := o.Upgrade(context.Background(), inst); err != nil || got != jam.UpgradeQueued {
			t.Fatalf("%q Upgrade = %q, %v; want %q", kind, got, err, jam.UpgradeQueued)
		}
		if st := o.UpgradeState(inst); st != jam.UpgradeQueued {
			t.Errorf("%q UpgradeState = %q, want %q", kind, st, jam.UpgradeQueued)
		}
	}
	gone := jam.Instance{ActorID: "ses_gone", Project: "p", Role: "dev", Phase: jam.PhaseGone}
	if err := store.PutInstance(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Upgrade(context.Background(), gone); err == nil {
		t.Error("Upgrade of an ended session succeeded")
	}
	if st := o.UpgradeState(gone); st != "" {
		t.Errorf("ended session's UpgradeState = %q, want none", st)
	}
}
