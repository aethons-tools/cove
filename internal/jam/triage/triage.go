// Package triage is the session assistant's triage duty without the model:
// the instruction and input the model gets, the reading of its answer (wake,
// or quiet with an optional reply), and the rules a reply must meet to be
// posted. Wake-on (internal/wakeon) decides when to ask and what a result
// does. See docs/modules/ROOT/pages/usage/jam/session-assistant.adoc#triage.
package triage

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// HistoryLen is how many of the conversation's messages before the one
// being triaged the model gets.
const HistoryLen = 10

// MaxReply is the longest reply Jam posts, in characters.
const MaxReply = 280

// Result is a triage result: Wake, or quiet (Wake false) with an optional
// Reply.
type Result struct {
	Wake  bool
	Reply string
}

// MarshalJSON is the result as its assistant event records it: "wake" or
// "quiet" (session-assistant.adoc#cost); the reply is in the conversation.
func (r Result) MarshalJSON() ([]byte, error) {
	if r.Wake {
		return []byte(`"wake"`), nil
	}
	return []byte(`"quiet"`), nil
}

// Message is one message in the model's input.
type Message struct {
	From string `json:"from"`
	At   string `json:"at,omitempty"`
	Body string `json:"body"`
}

// Instruction is the duty's fixed instruction: the same for every session,
// so the provider can cache it.
const Instruction = `You triage a message that has just reached an AI agent session, on its behalf: you decide whether the message wakes the session.

The input is JSON: "message", the message; "conversation", the messages before it in its conversation, oldest first; "mission" and "focus", the session's end goal and what it is on now.

Answer with JSON only, no prose: {"wake": true}, or {"wake": false, "reply": "<reply>"}.
- Answer {"wake": false} only for a message that needs nothing from the session: thanks, an acknowledgment, a greeting, or an emoji.
- Anything else wakes: a question, a request, an instruction, new information, a correction, a review, anything the session might act on or would want to know. When unsure, wake.
- With {"wake": false} you may add a short, plain reply in the session's voice, such as "You're welcome!". Leave "reply" out when no reply is needed. A reply is one line of at most 280 characters, with no links and no @-mentions.`

// Input is the call's input: m, the conversation's messages before it
// (oldest first), and the session's mission and focus.
func Input(m Message, conversation []Message, mission, focus string) string {
	if conversation == nil {
		conversation = []Message{}
	}
	b, _ := json.Marshal(struct { // strings and slices of them always encode
		Message      Message   `json:"message"`
		Conversation []Message `json:"conversation"`
		Mission      string    `json:"mission"`
		Focus        string    `json:"focus"`
	}{m, conversation, mission, focus})
	return string(b)
}

// ErrAnswer is Parse's error for an answer that isn't a triage result.
var ErrAnswer = errors.New("triage: the answer is not a triage result")

// Parse reads the model's answer: a JSON object with a boolean "wake",
// possibly in a code fence. A wake result carries no reply.
func Parse(answer string) (Result, error) {
	i, j := strings.IndexByte(answer, '{'), strings.LastIndexByte(answer, '}')
	if i < 0 || j < i {
		return Result{}, ErrAnswer
	}
	var a struct {
		Wake  *bool  `json:"wake"`
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal([]byte(answer[i:j+1]), &a); err != nil || a.Wake == nil {
		return Result{}, ErrAnswer
	}
	if *a.Wake {
		return Result{Wake: true}, nil
	}
	return Result{Reply: strings.TrimSpace(a.Reply)}, nil
}

// url finds what reads as a link: a scheme's "://" or a "www." host.
var url = regexp.MustCompile(`(?i)://|\bwww\.`)

// ReplyOK reports whether Jam may post reply: not empty, at most MaxReply
// characters, and no URL, "@" or line break.
func ReplyOK(reply string) bool {
	return reply != "" && utf8.RuneCountInString(reply) <= MaxReply &&
		!strings.ContainsAny(reply, "@\n\r\u2028\u2029") && !url.MatchString(reply)
}
