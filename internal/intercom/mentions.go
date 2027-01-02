package intercom

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
)

// MentionsPartType is the squawk part listing the participants a message
// mentions (conversations.adoc#wake): {"ids": […]}. Jam resolves it at post
// time, from send's mentions and the body's @<label>s, so a later rename
// can't change who a message named.
const MentionsPartType = "application/vnd.jam.mentions+json"

type mentionsData struct {
	IDs []ident.ID `json:"ids"`
}

// MentionsPart is the mentions part naming ids.
func MentionsPart(ids []ident.ID) Part {
	data, _ := json.Marshal(mentionsData{IDs: ids}) // a list of strings always encodes
	return Part{Type: MentionsPartType, Data: data}
}

// Mentions are the participants m mentions (nil: none).
func Mentions(m Squawk) []ident.ID {
	for _, p := range m.Parts {
		if p.Type == MentionsPartType && p.Ref == "" {
			var d mentionsData
			if json.Unmarshal(p.Data, &d) == nil {
				return d.IDs
			}
		}
	}
	return nil
}

func validateMentions(p Part) error {
	var d mentionsData
	if err := json.Unmarshal(p.Data, &d); err != nil {
		return fmt.Errorf("%w: mentions part: %v", ErrInvalid, err)
	}
	return nil
}

// ByPartType is the part a message the session assistant wrote carries
// (session-assistant.md): {"by": "assistant"}.
const ByPartType = "application/vnd.jam.by+json"

// ByAssistant is the by part's (and a focus line's) value for the session
// assistant.
const ByAssistant = "assistant"

type byData struct {
	By string `json:"by"`
}

// ByPart is the by part naming by as the message's writer.
func ByPart(by string) Part {
	data, _ := json.Marshal(byData{By: by}) // a plain struct: never fails
	return Part{Type: ByPartType, Data: data}
}

// By is the value of m's by part: ByAssistant when the sending session's
// assistant wrote it; "" for none or an unknown value.
func By(m Squawk) string {
	for _, p := range m.Parts {
		if p.Type != ByPartType || p.Ref != "" {
			continue
		}
		var d byData
		if json.Unmarshal(p.Data, &d) == nil && d.By == ByAssistant {
			return d.By
		}
	}
	return ""
}

func validateBy(p Part) error {
	var d byData
	if err := json.Unmarshal(p.Data, &d); err != nil || d.By != ByAssistant {
		return fmt.Errorf("%w: by part", ErrInvalid)
	}
	return nil
}

// LinksPartType is the part recording the links the session assistant added
// to a message (session-assistant-links.md): {"links": [{"start", "end",
// "wrap_start", "wrap_end", "kind", "key", "url"}]}, offsets into the
// agent's original text.
const LinksPartType = "application/vnd.jam.links+json"

// Link is one link the session assistant added: the byte range [Start, End)
// of Key in the agent's original text, the range [WrapStart, WrapEnd) the
// link wraps (Key, or the whole code span holding it), its kind, and the URL
// Jam wrapped it in. A link recorded before the wrap was (WrapEnd 0) wraps
// Key and the backticks and spaces around it.
type Link struct {
	Start     int    `json:"start"`
	End       int    `json:"end"`
	WrapStart int    `json:"wrap_start"`
	WrapEnd   int    `json:"wrap_end,omitempty"`
	Kind      string `json:"kind"`
	Key       string `json:"key"`
	URL       string `json:"url"`
}

type linksData struct {
	Links []Link `json:"links"`
}

// LinksPart is the links part recording links.
func LinksPart(links []Link) Part {
	data, _ := json.Marshal(linksData{Links: links}) // a plain struct: never fails
	return Part{Type: LinksPartType, Data: data}
}

// Links are the links m's links part records (nil: none).
func Links(m Squawk) []Link {
	for _, p := range m.Parts {
		if p.Type == LinksPartType && p.Ref == "" {
			var d linksData
			if json.Unmarshal(p.Data, &d) == nil {
				return d.Links
			}
		}
	}
	return nil
}

func validateLinks(p Part) error {
	var d linksData
	if err := json.Unmarshal(p.Data, &d); err != nil {
		return fmt.Errorf("%w: links part: %v", ErrInvalid, err)
	}
	return nil
}

// Unlinked is m's body without the links its links part records: the text
// as its author wrote it. Each link is undone at its recorded offsets; a
// part that doesn't match the body leaves the body as it is.
func Unlinked(m Squawk) string {
	links := slices.Clone(Links(m))
	if len(links) == 0 {
		return m.Body
	}
	slices.SortFunc(links, func(a, b Link) int { return a.Start - b.Start })
	body := m.Body
	var b strings.Builder
	at, shift := 0, 0 // body written up to at; shift: a body offset less its original one
	for _, l := range links {
		open, in, ok := linkAt(body, l, shift)
		if !ok || open < at {
			return m.Body
		}
		closer := "](" + l.URL + ")"
		b.WriteString(body[at:open])
		b.WriteString(body[open+1 : in])
		at = in + len(closer)
		shift += 1 + len(closer)
	}
	b.WriteString(body[at:])
	return b.String()
}

// linkAt finds l in body, where an original offset o sits at o+shift before
// l's opening bracket: the bracket's offset and the end of the text it
// wraps, which "](URL)" follows.
func linkAt(body string, l Link, shift int) (open, in int, ok bool) {
	key := l.Start + shift + 1 // the bracket precedes the key
	if l.Start < 0 || l.End-l.Start != len(l.Key) || key+len(l.Key) > len(body) || body[key:key+len(l.Key)] != l.Key {
		return 0, 0, false
	}
	if l.WrapEnd > 0 {
		if l.WrapStart > l.Start || l.WrapEnd < l.End {
			return 0, 0, false
		}
		open, in = l.WrapStart+shift, l.WrapEnd+shift+1
	} else {
		for open = key - 1; open >= 0 && (body[open] == '`' || body[open] == ' '); open-- {
		}
		for in = key + len(l.Key); in < len(body) && (body[in] == '`' || body[in] == ' '); in++ {
		}
	}
	if open < 0 || in > len(body) || body[open] != '[' || !strings.HasPrefix(body[in:], "]("+l.URL+")") {
		return 0, 0, false
	}
	return open, in, true
}
