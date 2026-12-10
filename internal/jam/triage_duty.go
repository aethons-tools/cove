package jam

import (
	"context"
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/triage"
)

// InboundTriage is the session assistant's triage duty
// (session-assistant.adoc#triage) for the wake-on check (wakeon.Triager):
// it asks a session's assistant whether a message wakes the session, and
// posts a quiet result's reply. Wake-on decides when to ask, and what a
// result does.
type InboundTriage struct {
	Client   *assistant.Client
	Intercom *Intercom
	Log      intercom.Store // the channel log: the conversation's last messages
}

// TriageTimeout is actorID's triage timeout, and whether its assistant spec
// turns triage on. A spec that can't be resolved turns it off: the message
// wakes.
func (t *InboundTriage) TriageTimeout(actorID string) (time.Duration, bool) {
	spec, err := t.Client.Specs(actorID)
	if err != nil || spec == nil || !spec.Duties.Triage {
		return 0, false
	}
	return spec.Timeout(assistantspec.DutyTriage), true
}

// Triage asks inst's assistant whether m wakes it, with the conversation's
// last triage.HistoryLen messages before m and inst's mission and focus.
func (t *InboundTriage) Triage(ctx context.Context, inst Instance, m intercom.Squawk) (triage.Result, error) {
	var conv []triage.Message
	if m.Channel != "" {
		for _, h := range t.Log.ChannelBefore(m.Channel, m.Seq, triage.HistoryLen) {
			conv = append(conv, t.message(h))
		}
	}
	return assistant.Call(ctx, t.Client, inst.ActorID, assistant.Request{
		Duty: assistantspec.DutyTriage, Instruction: triage.Instruction,
		Input: triage.Input(t.message(m), conv, inst.Mission, inst.Focus),
	}, triage.Parse)
}

// message is m as the model reads it: its author's label, time and body as
// a session sees it.
func (t *InboundTriage) message(m intercom.Squawk) triage.Message {
	return triage.Message{From: t.Intercom.PartyOf(m.From).Label, At: m.At.UTC().Format(time.RFC3339), Body: intercom.DeliveredBody(m.Body)}
}

// Reply posts reply in m's conversation, a dm or a group, as inst: plain
// text, marked as its assistant's. Its id is derived from m, so a reply is
// posted at most once per message.
func (t *InboundTriage) Reply(_ context.Context, inst Instance, m intercom.Squawk, reply string) error {
	ch, ok := t.Intercom.store.GetChannel(m.Channel)
	if !ok || !IsChat(ch.Kind) {
		return fmt.Errorf("triage reply: %s is not a dm or a group", m.Channel)
	}
	_, err := t.Intercom.PostTrusted(ch, intercom.Squawk{
		ID: fmt.Sprintf("assistant:%s:%d", inst.ActorID, m.Seq), From: ident.ID(inst.ActorID),
		Body: reply, ContentType: intercom.ContentPlain,
		Parts: []intercom.Part{intercom.ByPart(intercom.ByAssistant)},
	})
	return err
}
