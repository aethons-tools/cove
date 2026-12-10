package jam

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/triage"
)

// triageFixture is the /squawks fixture with a fake provider answering the
// triage duty with answer, recording each call's input.
type triageFixture struct {
	*sqFixture
	mu     sync.Mutex
	inputs []string
	answer string
	spec   *assistantspec.Spec
	duty   *InboundTriage
}

func newTriageFixture(t *testing.T) *triageFixture {
	t.Helper()
	f := &triageFixture{sqFixture: newSqFixture(t), answer: `{"wake": false, "reply": "You're welcome!"}`}
	f.spec = &assistantspec.Spec{Name: "a", Model: assistantspec.Model{ID: "claude-haiku-4-5"}, Provider: "anthropic",
		Principal: assistantspec.Principal{Credential: "anthropic"}, Duties: assistantspec.Duties{Triage: true}, Timeouts: assistantspec.Timeouts{Triage: "2s"}}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.inputs = append(f.inputs, req.Messages[0].Content)
		answer := f.answer
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"stop_reason": "end_turn", "content": []map[string]any{{"type": "text", "text": answer}}})
	}))
	t.Cleanup(provider.Close)
	f.duty = &InboundTriage{
		Client: &assistant.Client{
			Specs:   func(string) (*assistantspec.Spec, error) { return f.spec, nil },
			Creds:   linkCreds{"anthropic": "sk-ant-api03-x"},
			Record:  func(string, time.Time, []byte) error { return nil },
			BaseURL: provider.URL,
			Log:     testLogger(),
		},
		Intercom: f.ic, Log: f.log,
	}
	return f
}

// The duty is on only when the spec turns triage on, with its timeout.
func TestInboundTriageTimeout(t *testing.T) {
	f := newTriageFixture(t)
	if d, on := f.duty.TriageTimeout(f.personal.ActorID); !on || d != 2*time.Second {
		t.Fatalf("TriageTimeout = %v, %v; want 2s, on", d, on)
	}
	f.spec.Duties = assistantspec.Duties{Links: true}
	if _, on := f.duty.TriageTimeout(f.personal.ActorID); on {
		t.Fatal("a spec without triage turns it off")
	}
	f.spec = nil
	if _, on := f.duty.TriageTimeout(f.personal.ActorID); on {
		t.Fatal("no spec: off")
	}
}

// The model gets the message (as the session sees it), the conversation's
// messages before it, and the session's mission and focus; its answer is
// the result.
func TestInboundTriageAsks(t *testing.T) {
	f := newTriageFixture(t)
	inst := f.personal
	inst.Mission, inst.Focus = "ship it", "tests"
	f.reply(inst, f.alice.ID, "can you rebase?")
	m := f.reply(inst, f.alice.ID, "!! thanks!")
	r, err := f.duty.Triage(context.Background(), inst, m)
	if err != nil || r != (triage.Result{Reply: "You're welcome!"}) {
		t.Fatalf("Triage = %+v, %v", r, err)
	}
	var in struct {
		Message      triage.Message   `json:"message"`
		Conversation []triage.Message `json:"conversation"`
		Mission      string           `json:"mission"`
		Focus        string           `json:"focus"`
	}
	if err := json.Unmarshal([]byte(f.inputs[0]), &in); err != nil {
		t.Fatal(err)
	}
	if in.Message.Body != "thanks!" || in.Message.From != "alice" || len(in.Conversation) != 1 || in.Conversation[0].Body != "can you rebase?" ||
		in.Mission != "ship it" || in.Focus != "tests" {
		t.Fatalf("input = %+v", in)
	}

	f.answer = "I think so"
	if _, err := f.duty.Triage(context.Background(), inst, m); err == nil {
		t.Fatal("an answer that isn't a result is an error (the message wakes)")
	}
}

// The reply is posted as the session in the dm, in plain text, with the by
// part, once per message; never in a room.
func TestInboundTriageReply(t *testing.T) {
	f := newTriageFixture(t)
	inst := f.personal
	m := f.reply(inst, f.alice.ID, "thanks!")
	for range 2 {
		f.duty.Reply(context.Background(), inst, m, "You're welcome!")
	}
	got := f.log.ChannelBefore(m.Channel, 0, 0)
	if len(got) != 2 {
		t.Fatalf("the dm holds %d messages, want the message and one reply", len(got))
	}
	r := got[1]
	if string(r.From) != inst.ActorID || r.Body != "You're welcome!" || r.ContentType != intercom.ContentPlain || intercom.By(r) != intercom.ByAssistant {
		t.Fatalf("reply = %+v", r)
	}

	room, err := f.ic.PostTrusted(f.room, intercom.Squawk{From: f.alice.ID, Body: "thanks!"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.duty.Reply(context.Background(), inst, room, "You're welcome!"); err == nil {
		t.Fatal("a reply in a room must be refused")
	}
}

type quietNotes map[int64]string

func (q quietNotes) Quiet(_ string, seq int64) (string, bool) {
	r, ok := q[seq]
	return r, ok
}

// A read marks the deliveries the assistant kept from waking the session.
func TestSquawksReadQuietNote(t *testing.T) {
	f := newSqFixture(t)
	inst := f.personal
	quiet := f.reply(inst, f.alice.ID, "thanks!")
	f.reply(inst, f.alice.ID, "please rebase")
	f.h.SetQuietNotes(quietNotes{quiet.Seq: "You're welcome!"})
	r := f.read(inst, "")
	if len(r.Squawks) != 2 || r.Squawks[0].Quiet == nil || r.Squawks[0].Quiet.Reply != "You're welcome!" || r.Squawks[1].Quiet != nil {
		t.Fatalf("read = %+v", r.Squawks)
	}
}
