// Package links is the session assistant's links duty without the model:
// the link map a session's project gives (its tracker or its units, its repos, its book
// site, its sessions), the instruction and input the model gets, the
// reading of its answer (references, each a byte range, a kind and a key),
// and Jam's part: checking each reference against the text, building its
// URL from the map, checking the target exists with the map's credential,
// and wrapping the text in a markdown link. The posted words never change.
// See the architecture book's session-assistant-links.md.
package links

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/intercom"
)

// The kinds of reference the link map knows.
const (
	KindTicket  = "ticket"
	KindPR      = "pr"
	KindCode    = "code"
	KindPage    = "page"
	KindSession = "session"
)

// Ref is one reference the model found: the UTF-8 byte offsets [Start, End)
// of its key in the text, its kind and its key, as written.
type Ref struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Kind  string `json:"kind"`
	Key   string `json:"key"`
}

// Link is one link Jam added (the links part's entry).
type Link = intercom.Link

// Tracker is the project's tracker in the link map: its kind (tracker.Kind*),
// the credential its connection reads with, and, for GitHub and GitLab, the
// repo or project it is on (and GitLab's instance URL).
type Tracker struct {
	Kind    string
	Cred    string
	Repo    string // github: owner/name; gitlab: the project's full path
	BaseURL string // gitlab: the instance, e.g. https://gitlab.com
}

// Repo is one of the project's GitHub repositories and the credential of
// the connection that reads it.
type Repo struct {
	Name string // owner/name
	Cred string
}

// Map is a session's link map: links go only to these targets.
type Map struct {
	Tracker  *Tracker // nil: no tracker
	Repos    []Repo   // the first is the default
	DocsSite string   // the book site's base URL; "": no pages
	// Session is the session view path of the project's session labelled
	// label (ok=false: none); nil: no sessions.
	Session func(label string) (path string, ok bool)
	// OwnPR is the URL of the session's own open pull request ("": none).
	OwnPR string
	// Unit is the Jam app page of the project's unit with key (ok=false:
	// none), checked against Jam's own records: a cut-over project's
	// tickets. nil: the project's tickets are its tracker's.
	Unit func(key string) (path string, ok bool)
}

// Kinds are the kinds m can link, each with how it is written, for the
// model's input.
func (m Map) Kinds() map[string]string {
	k := map[string]string{}
	var tickets []string
	if t := m.Tracker; t != nil {
		switch t.Kind {
		case "linear":
			tickets = append(tickets, "a Linear issue key, TEAM-123")
		case "gitlab":
			tickets = append(tickets, "a GitLab issue, group/project#12")
		case "github":
			tickets = append(tickets, "a bare #12 or "+t.Repo+"#12")
		}
	}
	if m.Unit != nil {
		tickets = append(tickets, "a work item's key, ABC-123, or an issue key from before the project's cutover, owner/repo#12 or group/project#12")
	}
	if len(tickets) > 0 {
		k[KindTicket] = strings.Join(tickets, "; ")
	}
	if len(m.Repos) > 0 {
		names := make([]string, len(m.Repos))
		for i, r := range m.Repos {
			names[i] = r.Name
		}
		k[KindPR] = "a pull request, owner/name#813 for a repo in [" + strings.Join(names, ", ") + "], or a bare #813"
		k[KindCode] = "a file path in " + m.Repos[0].Name + ": path, path:line, path:start-end, any with @<commit or branch>"
	}
	if m.DocsSite != "" {
		k[KindPage] = "a book page's path, such as usage/jam/wake-on.md"
	}
	if m.Session != nil {
		k[KindSession] = "a session's label, such as j.editor"
	}
	return k
}

// Instruction is the duty's fixed instruction: the same for every session,
// so the provider can cache it.
const Instruction = `You find references in a message so that they can be linked. You never rewrite the message.

The input is JSON: "text", the message (markdown), and "kinds", the kinds of reference to look for, each with how it is written.

Answer with JSON only, no prose: {"references": [{"start": <int>, "end": <int>, "kind": "<kind>", "key": "<key>"}]}.
- start and end are UTF-8 byte offsets into text: text[start:end] is exactly the key, as written.
- kind is one of the input's kinds; key is the reference as it appears in the text.
- Skip fenced code blocks and existing links. A reference that is an inline code span's whole content counts.
- Only list what clearly is a reference of one of the kinds. When unsure, leave it out. No references: {"references": []}.`

// Input is the call's input for text under m.
func Input(m Map, text string) string {
	b, _ := json.Marshal(struct { // strings and a map of strings always encode
		Kinds map[string]string `json:"kinds"`
		Text  string            `json:"text"`
	}{m.Kinds(), text})
	return string(b)
}

// ErrAnswer is Parse's error for an answer that isn't the references.
var ErrAnswer = errors.New("links: the answer is not a list of references")

// Parse reads the model's answer: a JSON object of references, possibly in
// a code fence.
func Parse(answer string) ([]Ref, error) {
	i, j := strings.IndexByte(answer, '{'), strings.LastIndexByte(answer, '}')
	if i < 0 || j < i {
		return nil, ErrAnswer
	}
	var a struct {
		References *[]Ref `json:"references"`
	}
	if err := json.Unmarshal([]byte(answer[i:j+1]), &a); err != nil || a.References == nil {
		return nil, ErrAnswer
	}
	// A reference of a kind the map doesn't know stays plain text.
	return slices.DeleteFunc(*a.References, func(r Ref) bool {
		return r.Key == "" || !slices.Contains([]string{KindTicket, KindPR, KindCode, KindPage, KindSession}, r.Kind)
	}), nil
}
