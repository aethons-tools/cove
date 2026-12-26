package userui

import (
	"html/template"
	"time"

	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/intercom"
)

// This file holds every type the /app/user/api JSON carries. tygo reads only
// this file (tygo.yaml) to generate web/app/src/api/types.ts: keep JSON types
// here, give every field a json tag, and run `go generate ./internal/jam/userui/`
// after a change. Lists are never nil in a response (types.ts says T[]).
// A field tagged short:"<Field>" is the short id of Field, an id beside it
// (metafore/books/architecture/usage/jam/ids.md): the handler fills it as it
// writes the response (handler.writeJSON), and the app links with it.

// APIError is every /app/user/api error body.
type APIError struct {
	Error string `json:"error"` // for people
	Code  string `json:"code"`  // for code: forbidden, not_found, bad_request, internal
}

// Bootstrap is what the app needs before its first render: injected into
// index.html by webapp, and served at GET /app/user/api/bootstrap (the dev
// server's index has none).
type Bootstrap struct {
	Brand     string   `json:"brand"`
	User      BootUser `json:"user"`
	Roles     string   `json:"roles"` // "member" or "member · admin"
	Admin     bool     `json:"admin"`
	SignOut   bool     `json:"signOut"`   // offer Sign out (/app/auth/logout)
	Manual    bool     `json:"manual"`    // the ? button: /app/manual/ serves the manual
	Tabs      []NavTab `json:"tabs"`      // the title bar's links
	AttachMax int64    `json:"attachMax"` // per-file cap; 0 = attachments off
	PushKey   string   `json:"pushKey"`   // VAPID public key; "" = Web Push off
	PushFocus bool     `json:"pushFocus"` // report the open conversation (POST /app/user/push/focus)
	Boards    bool     `json:"boards"`    // whiteboards on (the app bundles its editor)
	// NewSession offers New session (personal sessions can be started here).
	NewSession bool `json:"newSession"`
	// Projects are the projects the member is in, in the order the Status
	// tab picks from: the first in scope, else the first
	// (metafore/books/architecture/usage/jam/app-scope.md).
	Projects []string `json:"projects"`
}

// BootUser is the signed-in member.
type BootUser struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Initial string `json:"initial"`
}

// NavTab is one title-bar link (appui.Tab, flattened).
type NavTab struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Href       string `json:"href"`
	Badge      int    `json:"badge"`
	BadgeRed   bool   `json:"badgeRed"`
	BadgeTitle string `json:"badgeTitle"`
}

// RailResponse is GET /app/user/api/rail: its sections
// (metafore/books/architecture/usage/jam/rail-api.md#sections).
type RailResponse struct {
	// Me is the live conversations the viewer is a member of, in their saved
	// order, then newest message first.
	Me []ChannelRow `json:"me"`
	// Work is every unit of work in the viewer's projects with a current
	// worker, by key.
	Work []WorkRow `json:"work"`
	// Agents is every active session whose view the viewer may open, in
	// their saved order, then by start time.
	Agents []AgentItem `json:"agents"`
	// History is the legacy log's conversations, read-only.
	History []ChannelRow `json:"history"`
	// UnreadTotal is the sum of Unread over Me and History (the app badge).
	UnreadTotal int `json:"unreadTotal"`
}

// WorkRow is one unit of work in the rail's Work section.
type WorkRow struct {
	Key      string     `json:"key"`                             // the issue key
	Title    string     `json:"title"`                           // the issue title; "" = not known (a manual raise)
	Log      string     `json:"log"`                             // the work log's channel id
	ShortLog string     `json:"short_log,omitempty" short:"Log"` // the short id of log (absent = none)
	Project  string     `json:"project"`                         // the work log's project's name
	Worker   WorkWorker `json:"worker"`
	// State is the unit's state as last reported: in-progress, in-review,
	// needs-input, blocked or done; "" = none reported.
	State string `json:"state"`
	// Unread is the log's unread entries when the viewer follows it; absent
	// otherwise.
	Unread *int `json:"unread,omitempty"`
}

// WorkUnit is GET /app/user/api/work/{key}: a unit of work's record
// (metafore/books/architecture/usage/jam/work-units.md).
type WorkUnit struct {
	ID       string `json:"id"`                              // the unit's wrk_ id; "" = not in the units store yet
	Key      string `json:"key"`                             // the issue key; a native unit's id
	Title    string `json:"title"`                           // the issue title; "" = not known
	URL      string `json:"url"`                             // the issue's page on the tracker; "" = not known
	Log      string `json:"log"`                             // the work log's channel id
	ShortLog string `json:"short_log,omitempty" short:"Log"` // the short id of log (absent = none)
	// State is the unit's state as last reported: in-progress, in-review,
	// needs-input, blocked or done; "" = none reported.
	State string `json:"state"`
	// Status is the unit's projected status: backlog, ready, in-progress,
	// in-review, needs-input, blocked, done, canceled or unmapped; "" = not
	// in the units store yet.
	Status string `json:"status"`
	// Gone is why its issue can't be read in scope: deleted, out-of-scope or
	// unreadable; "" = it can.
	Gone string `json:"gone"`
	// Workers is every session that has been its worker, in the order they
	// started.
	Workers []UnitWorker `json:"workers"`
	// PullRequests is the pull requests reported for it, in the order first
	// reported.
	PullRequests []UnitPR `json:"pullRequests"`
	// Spec is the unit's spec, its change to the project's books
	// (metafore/books/architecture/usage/jam/specs.md); absent = none.
	Spec *WorkSpec `json:"spec,omitempty"`
}

// WorkSpec is a unit's spec, as its page shows it.
type WorkSpec struct {
	ID    string `json:"id"`    // the spec's request id
	Title string `json:"title"` // its title; "" = none
	// State is the spec's state: draft, proposed, approved, building,
	// applied or removed.
	State   string `json:"state"`
	Version int    `json:"version"`
	URL     string `json:"url"` // the spec in the Books view
	// Changes is the spec's change list on the block model (never null);
	// empty on marks or when it has none.
	Changes []tree.Change `json:"changes"`
}

// UnitWorker is one session's turn as a unit's worker.
type UnitWorker struct {
	Session      string     `json:"session"`                                 // session id
	ShortSession string     `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	Label        string     `json:"label"`                                   // its name, else its id
	Started      *time.Time `json:"started,omitempty"`                       // absent = not known
	Stopped      *time.Time `json:"stopped,omitempty"`                       // absent = current, or not known
	Current      bool       `json:"current"`                                 // it is the unit's worker now
	// View is the session's view in the app, when the viewer may open it;
	// "" = not theirs to open.
	View string `json:"view"`
}

// UnitPR is a pull request reported for a unit.
type UnitPR struct {
	URL        string    `json:"url"`
	Number     int       `json:"number"` // 0 = none in its URL
	Title      string    `json:"title"`  // "" = not known
	State      string    `json:"state"`  // open | merged | closed
	ReportedAt time.Time `json:"reportedAt"`
	// CI is its head commit's CI; absent before the PR watcher has read
	// the PR.
	CI *UnitCI `json:"ci,omitempty"`
}

// UnitCI is a pull request's CI result
// (metafore/books/architecture/usage/jam/pr-watcher.md#the-ci-result).
type UnitCI struct {
	Result    string    `json:"result"` // pending | waiting | passing | failing | none
	SHA       string    `json:"sha"`    // the head commit it is for
	Failed    []string  `json:"failed"` // the checks, statuses or jobs that failed
	Link      string    `json:"link"`   // the checks page, or the pipeline; "" = none
	ChangedAt time.Time `json:"changedAt"`
}

// WorkEvents is GET /app/user/api/work/{key}/events?after=&limit=: the
// unit's events after seq after, oldest first
// (metafore/books/architecture/usage/jam/work-unit-stream.md).
type WorkEvents struct {
	Events []WorkEvent `json:"events"`
}

// WorkEvent is one event in a unit's stream. Data is its kind's fields; an
// issue.observed event's body is left out.
type WorkEvent struct {
	Seq    int64          `json:"seq"`
	Kind   string         `json:"kind"`
	Source string         `json:"source"` // jam, or the connection whose adapter observed it
	Actor  string         `json:"actor"`  // "" = not known
	At     time.Time      `json:"at"`
	Data   map[string]any `json:"data"`
}

// WorkWorker is a unit's current worker.
type WorkWorker struct {
	ID      string    `json:"id"`                            // session id
	ShortID string    `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Label   string    `json:"label"`                         // its name, else its id
	State   CardState `json:"state"`                         // its status card's state
}

// AgentItem is one session in the rail's Agents section.
type AgentItem struct {
	Session      string `json:"session"`
	ShortSession string `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	Project      string `json:"project"`                                 // the session's project's name
	// SSH reports whether the viewer may SSH into the session's studio.
	SSH  bool        `json:"ssh"`
	Card SessionCard `json:"card"`
}

// RailOrderRequest is PUT /app/user/api/rail/order: the viewer's order of
// a section, "me" (conversation ids) or "agents" (session ids).
type RailOrderRequest struct {
	Section string   `json:"section"`
	IDs     []string `json:"ids"`
}

// ScopeResponse is GET /app/user/api/scope: the viewer's app scope and the
// picker's projects (metafore/books/architecture/usage/jam/app-scope.md#the-api).
type ScopeResponse struct {
	Common bool `json:"common"` // whether Common is in scope
	// Hidden is the projects the viewer cleared, by name; every other
	// project is in scope.
	Hidden []string `json:"hidden"`
	// Projects is every project the viewer can see, sorted by name.
	Projects []string `json:"projects"`
}

// ScopeRequest is PUT /app/user/api/scope: the viewer's new scope. Common is
// required; Hidden keeps only the projects the viewer can see, once each.
type ScopeRequest struct {
	Common *bool    `json:"common" tstype:"boolean,required"`
	Hidden []string `json:"hidden"`
}

// LookupResponse is GET /app/user/api/lookup?q=: the finished conversations
// and ended sessions the viewer may read that match q, each newest first and
// at most 50 (metafore/books/architecture/usage/jam/rail-api.md#looking-up).
type LookupResponse struct {
	Conversations []LookupConversation `json:"conversations"`
	Sessions      []LookupSession      `json:"sessions"`
}

// LookupConversation is a finished conversation: its rail row, when it
// finished, and why (jam.Finished: ended, archived, or done).
type LookupConversation struct {
	Row      ChannelRow `json:"row"`
	Title    string     `json:"title,omitempty"` // a work log's issue title
	Finished time.Time  `json:"finished"`
	Why      string     `json:"why"`
	// Match is the newest message that matched; nil when the name did.
	Match *LookupMatch `json:"match" tstype:"LookupMatch | null,required"`
}

// LookupSession is an ended session whose view the viewer may open. Kind is
// the session header's: standing, personal, ticket, or session.
type LookupSession struct {
	Session      string    `json:"session"`
	ShortSession string    `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	Label        string    `json:"label"`
	Kind         string    `json:"kind"`
	Mission      string    `json:"mission"`
	Ended        time.Time `json:"ended"`
	// Match is the newest message of its activity that matched; nil when
	// its name or mission did.
	Match *LookupMatch `json:"match" tstype:"LookupMatch | null,required"`
}

// LookupMatch is a matching message: who sent it, and its text (clipped
// around the match).
type LookupMatch struct {
	From string `json:"from"`
	Text string `json:"text"`
}

// ChannelRow is one conversation in the rail's Me or History section, from
// the viewer's perspective.
type ChannelRow struct {
	ID       string `json:"id"`
	ShortID  string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Label    string `json:"label"`
	Project  string `json:"project"`
	Kind     string `json:"kind"` // the conversation kind: dm | group | room | work | session (an archived session channel an older Jam made)
	NeedsYou bool   `json:"needsYou"`
	Phase    string `json:"phase"`
	Unread   int    `json:"unread"`
	OpenAsks int    `json:"openAsks"`
	LastSeq  int64  `json:"lastSeq"`
	Selected bool   `json:"selected"`
	Mission  string `json:"mission"` // the backing session's mission (its end goal); "" = none
	// Session is the actor id of the session this channel is the
	// conversation of, when the viewer may see it ("" = none), as
	// api/conversations reports it.
	Session      string `json:"session"`
	ShortSession string `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	// SSH reports whether the viewer may SSH into Session's studio.
	SSH bool `json:"ssh"`
	// Card is the status card of the session the row stands for (a dm's
	// agent); nil for rooms, work logs, groups, dms with people, and a
	// channel with no active session.
	Card *SessionCard `json:"card,omitempty"`
	// SessionView is the conversation that is the card's session view (its
	// session's conversation for the viewer), when the viewer may open it
	// ("" = none).
	SessionView      string `json:"sessionView"`
	ShortSessionView string `json:"short_sessionView,omitempty" short:"SessionView"` // the short id of sessionView (absent = none)
	// cardSession is the actor whose card stands for the row (jam.ChannelView.CardSession).
	cardSession string
}

// CardState is a status card's state: its sparkline level and pill colour.
type CardState string

const (
	CardThinking CardState = "thinking" // the turn is in a model call
	CardWorking  CardState = "working"  // the turn is in a tool call
	CardWaiting  CardState = "waiting"  // the turn ended with local waits (background tasks, kept processes, alarms)
	CardIdle     CardState = "idle"     // the turn ended; it waits only on messages (or a person)
	CardSleeping CardState = "sleeping" // the studio is paused
)

// SessionCard is a session's status card (docs/superpowers/specs/
// 2026-10-30-session-status-card-design.md): the rail row of a session
// channel, and the extension's Session Status pane.
type SessionCard struct {
	Session      string      `json:"session"`                                 // actor id
	ShortSession string      `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	Name         string      `json:"name"`
	Project      string      `json:"project"` // the session's project's name, as AgentItem's
	State        CardState   `json:"state"`
	Pill         string      `json:"pill"`               // the pill's text: "working", "needs you", "paused"…
	Tool         string      `json:"tool"`               // the tool in progress while working; "" otherwise
	Mission      string      `json:"mission"`            // the end goal or standing order; "" = none
	Focus        string      `json:"focus"`              // what the session is on right now; "" = none
	FocusBy      string      `json:"focus_by,omitempty"` // who set the focus: "assistant" (the session assistant) or "" (the session)
	Counts       CardCounts  `json:"counts"`
	Context      CardContext `json:"context"`
	// Inits is how many system/init events Jam has seen for the session since
	// it started; the app marks its sparkline where this goes up.
	Inits int `json:"inits"`
	// Color is the session's color (#rrggbb; "" = none), filling its icon.
	Color string `json:"color,omitempty"`
}

// CardCounts are a card's count icons, each hidden at 0.
type CardCounts struct {
	Asks      int `json:"asks"`
	Alarms    int `json:"alarms"`
	Previews  int `json:"previews"`
	Processes int `json:"processes"` // kept processes
	Subagents int `json:"subagents"` // running now (sessionevents.Presence.Subagents)
}

// CardContext is how full the main thread's context window is, in tokens;
// Window 0 = not reported yet (no bar).
type CardContext struct {
	Used   int64 `json:"used"`
	Window int64 `json:"window"`
}

// MessageRow is one squawk in the conversation pane, from the viewer's side.
type MessageRow struct {
	From string        `json:"from"`
	Body template.HTML `json:"body"` // rendered per the squawk's content type (squawkrender): the app inserts it as HTML
	Raw  string        `json:"raw"`  // the body as sent, for the Markdown copy (text, never markup)
	// Plain marks a text/plain squawk, shown literally with its whitespace.
	Plain bool      `json:"plain"`
	At    string    `json:"at"`   // server-local "15:04"
	Time  time.Time `json:"time"` // when it was sent (the app's day dividers and local times)
	Mine  bool      `json:"mine"`
	Seq   int64     `json:"seq"`
	// Color is the sending session's color, its bubble's border ("" = a
	// person, or a session with none).
	Color string `json:"color,omitempty"`
	// By is who wrote the message for its sender: "assistant" (the sending
	// session's assistant, from its by part) or "" (the sender itself).
	By string `json:"by,omitempty"`
	// Ask is the card of an ask's own squawk; System marks an ask's later
	// event (a one-line note, not a bubble); ReAsk a reply about an ask.
	Ask     *AskCard `json:"ask,omitempty"` // the ask's card (Card == "ask")
	System  bool     `json:"system"`
	SysText string   `json:"sysText"` // a System row's line
	ReAsk   *AskRef  `json:"reAsk,omitempty"`
	// Files are the message's attachments.
	Files []FileChip `json:"files,omitempty"`
	// Board is a board's card (the squawk that started it).
	Board *BoardCard `json:"board,omitempty"` // the board's card (Card == "board")
	// Card names the card this row is ("ask" or "board"; "" = none), so the
	// app can place what it doesn't render yet.
	Card string `json:"card"`
}

// FileChip is one attachment of a message: an inline image or a download.
type FileChip struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Name    string `json:"name"`
	Size    string `json:"size"`
	Image   bool   `json:"image"`
}

// AskRef points a reply at the ask it discusses.
type AskRef struct {
	ID       string `json:"id"`
	Question string `json:"question"` // as one line of plain text, markdown markers stripped
}

// Conversation is the right-pane view of one open channel.
type Conversation struct {
	ChannelID      string `json:"channelId"`
	ShortChannelID string `json:"short_channelId,omitempty" short:"ChannelID"` // the short id of channelId (absent = none)
	Label          string `json:"label"`
	Kind           string `json:"kind"` // as ChannelRow.Kind
	Project        string `json:"project"`
	Phase          string `json:"phase"`
	NeedsYou       bool   `json:"needsYou"`
	SendTo         string `json:"sendTo"` // the composer's POST api/messages "to" ("" = read-only: History, or finished)
	// Finished says why the conversation finished (jam.Finished: ended,
	// archived, or done; "" while it is live): it reads, but takes no posts.
	Finished string       `json:"finished"`
	Messages []MessageRow `json:"messages"`
	LastSeq  int64        `json:"lastSeq"`
	// Earlier: the API page has older messages before its first (GET
	// api/conversations/{c}?before=<first seq>).
	Earlier bool `json:"earlier"`
	// SessionIDs are the sessions taking part; Sessions is their presence
	// strip (filled by the handler, which holds the Presence source).
	SessionIDs []string     `json:"sessionIds"`
	Sessions   []SessionRow `json:"sessions"`
	OpenAsks   []AskCard    `json:"openAsks"` // the channel's open asks (the panel above the stream)
	// Membership controls: Join (a room or work log they can see but aren't
	// in), Leave (one they're in), and who they may call in (a room's).
	CanJoin  bool               `json:"canJoin"`
	CanLeave bool               `json:"canLeave"`
	CallIn   []NewMessageOption `json:"callIn"`
	// Members is a room's member list, its sessions marked as agents; none
	// for other kinds.
	Members []MemberRow `json:"members,omitempty"`
	// NewBoard offers New whiteboard (the viewer may start one here).
	NewBoard bool `json:"newBoard"`
	// Session is the actor id of the session this channel is the
	// conversation of, when the viewer may see it ("" = none): the app's session header and
	// pane read api/sessions/{session}.
	Session      string `json:"session"`
	ShortSession string `json:"short_session,omitempty" short:"Session"` // the short id of session (absent = none)
	// Color is that session's color, the composer's accent ("" = none).
	Color string `json:"color,omitempty"`
}

// MemberRow is one member of a room. Kind is person or agent.
type MemberRow struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Label   string `json:"label"`
	Kind    string `json:"kind"`
}

// NewMessageOption is one recipient offered in the New Message picker (or
// a Call in list). Kind is person, agent, work (a unit of work), or room.
type NewMessageOption struct {
	To string `json:"to"` // POST api/messages' "to": user:<id>, session:<id>, or a channel id (a unit of work's: its log)
	// Worker is a unit of work's other "to", worker:<key>: the dm with the
	// session working on it now, when there is one the viewer may reach
	// ("" = none).
	Worker  string `json:"worker,omitempty"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Project string `json:"project"`
}

// SessionRow is one session's line in the presence strip: "<Label> is <Text>
// <Tool>". Class is busy (animated dots), wait (needs a human), or dim.
type SessionRow struct {
	Label string `json:"label"`
	Text  string `json:"text"`
	Tool  string `json:"tool"`
	Class string `json:"class"`
}

// PresenceResponse is GET api/conversations/{c}/presence.
type PresenceResponse struct {
	Sessions []SessionRow `json:"sessions"`
}

// ReadRequest is POST api/conversations/{c}/read: the newest seq seen.
type ReadRequest struct {
	Seq int64 `json:"seq"`
}

// CallInRequest is POST api/conversations/{c}/call-in: whom (user:<id> or
// session:<actor>, one of Conversation.callIn's "to").
type CallInRequest struct {
	Who string `json:"who"`
}

// SendMessageRequest is POST api/messages: to a channel id, user:<id>, or
// session:<actor> (a NewMessageOption's "to").
type SendMessageRequest struct {
	To          string   `json:"to"`
	Body        string   `json:"body"`
	ContentType string   `json:"contentType,omitempty"` // "" = markdown; "text/plain" shown literally
	ReplyTo     string   `json:"replyTo,omitempty"`     // an ask in the same channel (Discuss)
	Attachments []string `json:"attachments,omitempty"` // refs from POST /app/user/uploads
}

// MessageSent is POST api/messages's answer: where the message went (a new
// message's new conversation) and its seq.
type MessageSent struct {
	Channel      string `json:"channel"`
	ShortChannel string `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
	Seq          int64  `json:"seq"`
}

// RecipientsResponse is GET api/recipients: whom the viewer may start a
// conversation with (the New message picker).
type RecipientsResponse struct {
	Options []NewMessageOption `json:"options"`
}

// AskCard is one ask as the viewer sees it.
type AskCard struct {
	ID       string `json:"id"`
	Question string `json:"question"` // as asked (markdown source), for plain uses such as the comment box's label
	// QuestionHTML is the question rendered as markdown (squawkrender, like a
	// message body): the app inserts it as HTML on the card.
	QuestionHTML template.HTML `json:"questionHtml"`
	// QuestionLine is the question as one line of plain text, markdown
	// markers stripped (the Open asks panel).
	QuestionLine string               `json:"questionLine"`
	Options      []intercom.AskOption `json:"options"`
	Version      int                  `json:"version"`
	State        string               `json:"state"` // open | answered | withdrawn
	AnsweredBy   string               `json:"answeredBy"`
	Choice       string               `json:"choice"` // the chosen option's label ("other" for Other)
	Comment      string               `json:"comment"`
	Reason       string               `json:"reason"`
	Edited       bool                 `json:"edited"`
	CanAnswer    bool                 `json:"canAnswer"`
	For          string               `json:"for"` // who it is for, when Of names others than the viewer
}

// AnswerRequest is POST api/asks/{id}/answer: the version answered (a
// stale one is refused), an option id or "other", and a comment (needed
// for "other").
type AnswerRequest struct {
	Version int    `json:"version"`
	Choice  string `json:"choice"`
	Comment string `json:"comment,omitempty"`
}

// SessionHead is a session's header (GET api/sessions/{id}).
type SessionHead struct {
	ID           string     `json:"id"`
	ShortID      string     `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Label        string     `json:"label"`
	Channel      string     `json:"channel"`                                 // the session's conversation for the viewer: its unit's log, else their dm with it ("" = none; /app/user/c/<channel>)
	ShortChannel string     `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
	Kind         string     `json:"kind"`                                    // standing | personal | ticket | session
	Color        string     `json:"color,omitempty"`                         // the session's color (#rrggbb; "" = none)
	Ticket       string     `json:"ticket"`
	Role         string     `json:"role"`
	Project      string     `json:"project"`
	Owner        string     `json:"owner"`
	State        SessionRow `json:"state"`
	Since        string     `json:"since"` // time in the current state
	OpenAsks     int        `json:"openAsks"`
	Cost         string     `json:"cost"` // "" = no turn yet
	TurnCost     string     `json:"turnCost"`
	Tokens       string     `json:"tokens"`
	// Context is the context window's use, short; ContextTip exact; "" = no model call yet.
	Context    string      `json:"context"`
	ContextTip string      `json:"contextTip"`
	Uptime     string      `json:"uptime"`
	Mission    string      `json:"mission"` // the agent's mission (its end goal); "" = none
	Card       SessionCard `json:"card"`
	SSH        string      `json:"ssh"` // the copyable command; "" = not allowed
	CanRelease bool        `json:"canRelease"`
	CanRestart bool        `json:"canRestart"` // restart its studio, keeping the session (operators, every kind)
	CanEnd     bool        `json:"canEnd"`     // end it for good (operators; a personal session ends by Release)
	CanUpgrade bool        `json:"canUpgrade"` // upgrade it to the current image (operators, every kind)
	Ops        bool        `json:"ops"`        // the session actions are wired
	// CanInterrupt, CanCompact, CanClear: shown whenever Ops is set; disabled when false.
	CanInterrupt bool   `json:"canInterrupt"`
	CanCompact   bool   `json:"canCompact"`
	CanClear     bool   `json:"canClear"`
	RestartLabel string `json:"restartLabel"` // always "Restart" (kept for older clients)
	UpgradeState string `json:"upgradeState"`
	ImageStale   bool   `json:"imageStale"` // its image is stale: Upgrade is highlighted (operators)
}

// SessionPane is one tab of a session's pane (GET api/sessions/{id}/pane/{tab}).
type SessionPane struct {
	ID       string        `json:"id"`
	ShortID  string        `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Tab      string        `json:"tab"`
	Previews []PreviewLink `json:"previews"`
	// PreviewsOff: this jam serves no previews (or the viewer may not open them).
	PreviewsOff bool        `json:"previewsOff"`
	Boards      []PaneBoard `json:"boards"`
	Files       []FileChip  `json:"files"`
	Asks        []PaneAsk   `json:"asks"`
	Links       []PaneLink  `json:"links"`
	Status      []StatusRow `json:"status"`
	// ThinkingStreams are the session's recorded event streams; EventsOff:
	// this jam records no session events.
	ThinkingStreams []ThinkingStream `json:"streams"`
	EventsOff       bool             `json:"eventsOff"`
}

// PreviewLink is one exposed port, opened in a new tab; Frame: View here
// (framed in the pane) is offered too.
type PreviewLink struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Port  int    `json:"port"`
	Frame bool   `json:"frame"`
}

// PaneBoard is a whiteboard started in the session's conversation.
type PaneBoard struct {
	ID           string `json:"id"`
	ShortID      string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Title        string `json:"title"`
	Channel      string `json:"channel"`
	ShortChannel string `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
}

// PaneAsk is an ask posted in the session's conversation, with its state.
type PaneAsk struct {
	ID       string `json:"id"`
	Question string `json:"question"` // as one line of plain text, markdown markers stripped
	State    string `json:"state"`    // open | answered | withdrawn
}

// PaneLink is a URL from the session's conversation's messages.
type PaneLink struct {
	URL   string `json:"url"`
	Label string `json:"label"`
}

// StatusRow is one line of the Status tab.
type StatusRow struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ThinkingEvent is one session event as the Thinking tab shows it: an `ev`
// of the feed, and a row of a page. Every string is agent
// text, shown as text, never as markup.
type ThinkingEvent struct {
	Stream    string `json:"stream"`
	Seq       uint64 `json:"seq"`
	Turn      uint32 `json:"turn"`
	At        int64  `json:"at"`   // unix ms; 0 = unknown
	Kind      string `json:"kind"` // thinking | text | prompt | tool_call | tool_result | result | progress | gap | other
	Tool      string `json:"tool"`
	ToolUseID string `json:"toolUseId"`
	// Text is the one line (a gap's summary); Detail the expanded body ("" for
	// kind other), DetailTruncated the bytes cut from it.
	Text            string  `json:"text"`
	Detail          string  `json:"detail"`
	DetailTruncated int     `json:"detailTruncated"`
	IsError         bool    `json:"isError"`
	TruncatedBytes  uint64  `json:"truncatedBytes"` // dropped by the recorder
	CostUSD         float64 `json:"costUsd"`        // result: the claude session's cumulative cost
	DurationMS      int64   `json:"durationMs"`     // result
	ClaudeSession   string  `json:"claudeSession"`  // result: the claude session CostUSD accumulates over
}

// ThinkingStream is one recorded event stream of a session (the Thinking
// tab's stream selector), newest first.
type ThinkingStream struct {
	ID      string    `json:"id"`
	FirstAt time.Time `json:"firstAt"`
	Events  int       `json:"events"`
}

// ThinkingPage is GET api/sessions/{id}/thinking: a stream's events below
// ?before= (and above ?after=, a turn's fold), in seq order; Before > 0:
// older ones exist below it.
type ThinkingPage struct {
	Events []ThinkingEvent `json:"events"`
	Before uint64          `json:"before"`
}

// SessionActivity is GET api/sessions/{id}/activity: a page of the messages
// the session authored or was delivered, in every conversation, oldest
// first, paged like read (?anchor=start|end|id&id=&dir=forward|backward&limit=).
type SessionActivity struct {
	Messages []ActivityRow `json:"messages"`
	// PageFirst and PageLast are the page's first and last message ids, the
	// anchors of the next page either way ("" on an empty page); Earlier and
	// Later report whether messages exist before and after the page.
	PageFirst string `json:"pageFirst"`
	PageLast  string `json:"pageLast"`
	Earlier   bool   `json:"earlier"`
	Later     bool   `json:"later"`
	// Turns are the session's turns whose thinking folds into this page, by
	// start: from its first message to the next page's first (the oldest
	// page from the beginning, the newest on to now).
	Turns []TurnFold `json:"turns"`
	// Limited are the page's conversations where the agent-to-agent limit is
	// tripped (Resume: POST api/conversations/{id}/resume).
	Limited []ConversationRef `json:"limited"`
	// SendTo is the composer's POST api/messages "to": a dm with the session
	// ("" once it has ended). Ended: the session is gone (no header or pane).
	SendTo string `json:"sendTo"`
	Ended  bool   `json:"ended"`
	Label  string `json:"label"`
	Color  string `json:"color,omitempty"`
	// DMChannel is the viewer's dm with the session, the conversation SendTo
	// posts into ("" while there is none yet); VS Code reports it as the
	// open conversation while the session's tab is active.
	DMChannel      string `json:"dmChannel"`
	ShortDMChannel string `json:"short_dmChannel,omitempty" short:"DMChannel"` // the short id of dmChannel (absent = none)
}

// ActivityRow is one message of a session's activity: the message as a
// conversation shows it, the conversation it's in, and whether the session
// wrote it (Out) or was delivered it.
type ActivityRow struct {
	MessageRow   `tstype:",extends"`
	ID           string          `json:"id"`
	Conversation ConversationRef `json:"conversation"`
	Out          bool            `json:"out"`
}

// ConversationRef names a conversation: its id, kind (dm, group, room,
// work, or session), and label.
type ConversationRef struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Kind    string `json:"kind"`
	Label   string `json:"label"`
}

// TurnFold is one turn of the session's thinking, folded between its
// activity's messages: open it with GET api/sessions/{id}/thinking?stream=
// &after=&before= (the seqs around the turn's events). Start and End are
// Unix ms.
type TurnFold struct {
	Stream string `json:"stream"`
	Turn   uint32 `json:"turn"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	After  uint64 `json:"after"`
	Before uint64 `json:"before"`
	Events int    `json:"events"`
}

// ThinkingRaw is GET api/sessions/{id}/thinking/raw: one event's pretty JSON,
// capped; Truncated is the bytes cut.
type ThinkingRaw struct {
	Raw       string `json:"raw"`
	Truncated int    `json:"truncated"`
}

// FrameRequest is POST api/sessions/{id}/frame: the exposed preview to frame,
// by name.
type FrameRequest struct {
	Name string `json:"name"`
}

// FrameURL is a minted frame URL (one-time: never cached) and the view's
// plain URL, for Open in new tab ("" = none).
type FrameURL struct {
	URL  string `json:"url"`
	Open string `json:"open"`
}

// BoardCard is a board's card in its conversation (MessageRow.Board).
type BoardCard struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Title   string `json:"title"`
}

// BoardInfo is GET api/boards/{id}: the board the app's board route opens,
// its conversation, and whether the viewer may only look.
type BoardInfo struct {
	ID           string `json:"id"`
	ShortID      string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Title        string `json:"title"`
	Channel      string `json:"channel"`
	ShortChannel string `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
	ReadOnly     bool   `json:"readOnly"`
}

// NewBoardRequest is POST api/boards: a whiteboard in a conversation the
// viewer may post to.
type NewBoardRequest struct {
	Channel string `json:"channel"`
	Title   string `json:"title"`
}

// NewBoardResponse is the new board and its conversation.
type NewBoardResponse struct {
	Board        string `json:"board"`
	ShortBoard   string `json:"short_board,omitempty" short:"Board"` // the short id of board (absent = none)
	Channel      string `json:"channel"`
	ShortChannel string `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
}

// SessionRolesResponse is GET api/session-roles: the roles the viewer may
// start a personal session of (the New session picker).
type SessionRolesResponse struct {
	Roles []SessionRole `json:"roles"`
}

// SessionRole is one role offered in the New session picker.
type SessionRole struct {
	Project string `json:"project"`
	Role    string `json:"role"`
	// Full says why none can start now ("" = one can): the role's pool, or
	// the viewer's share of it, is taken.
	Full string `json:"full"`
}

// StartSessionRequest is POST api/sessions: start a personal session of
// Project's Role, owned by the viewer; Message, when set, is posted as the
// viewer's first message in their dm with it.
type StartSessionRequest struct {
	Project string `json:"project"`
	Role    string `json:"role"`
	Message string `json:"message,omitempty"`
}

// SessionStarted is POST api/sessions's answer: the new session and the
// starter's dm with it.
type SessionStarted struct {
	ID           string `json:"id"`
	ShortID      string `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Name         string `json:"name"`
	Channel      string `json:"channel"`
	ShortChannel string `json:"short_channel,omitempty" short:"Channel"` // the short id of channel (absent = none)
}

// StartProgress is GET api/sessions/start-progress: the kit image build a
// Start of the role waits on (a manager's prepare-kit activity for the kit
// it would raise), polled while POST api/sessions is in flight. All empty
// ({}) when no manager reports one.
type StartProgress struct {
	Step   string    `json:"step,omitempty"`   // "building"
	Detail string    `json:"detail,omitempty"` // "step 7/12"
	Since  time.Time `json:"since,omitzero"`   // when the build started
	Age    string    `json:"age,omitempty"`    // how long it has run: "45s", "2m"
}

// AppTokenRow is one of the viewer's app tokens (Connected apps).
type AppTokenRow struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id,omitempty" short:"ID"` // the short id of id (absent = none)
	Label    string    `json:"label"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed"`
	Expires  time.Time `json:"expires"`
	Operator bool      `json:"operator"` // carries operator standing
}

// AppTokensResponse is GET /app/user/api/app-tokens: newest first.
type AppTokensResponse struct {
	Tokens []AppTokenRow `json:"tokens"`
}

// StatusView is GET /app/user/api/projects/{project}/status: a project's
// tickets by status, placed on its map
// (metafore/books/architecture/usage/jam/status-view.md).
type StatusView struct {
	Project string `json:"project"`
	// Map is the project's map from Jam's books store; absent when it has
	// none.
	Map *StatusMap `json:"map,omitempty"`
	// MapMissing says the project has no map: every ticket is on the
	// _unplaced lot.
	MapMissing bool           `json:"mapMissing"`
	Tickets    []StatusTicket `json:"tickets"`
	// Outside lists each blocker drawn on a district of its own (an outside
	// team's), once.
	Outside []StatusBlocker `json:"outside"`
	// Agents is the sessions of the agent chats, in the rail's order: the
	// rail's Agents in the project, less the ticket sessions.
	Agents  []string  `json:"agents"`
	Fetched time.Time `json:"fetched"`
}

// StatusMap is map.json: the project's map of districts.
type StatusMap struct {
	Title     string           `json:"title"`
	Districts []StatusDistrict `json:"districts"`
	Links     [][]string       `json:"links"` // pairs of district ids
}

// StatusDistrict is one block of the map.
type StatusDistrict struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	At      []float64 `json:"at"`   // grid position of the back corner
	Size    []float64 `json:"size"` // width and depth, in grid units
	Height  float64   `json:"height"`
	Outside bool      `json:"outside"` // a system the project talks to
	Teams   []string  `json:"teams"`
	Pages   []string  `json:"pages"` // page-label globs
}

// StatusTicket is one ticket on the status view.
type StatusTicket struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      string `json:"state"` // the tracker's state name
	// Status is done, review, progress, ready, waiting, blocked or plan.
	Status string `json:"status"`
	// District is the district id it stands on, or "_unplaced".
	District string       `json:"district"`
	Pages    []StatusPage `json:"pages"`
	// SpecURL is the ticket's own open spec in the Books view, or "".
	SpecURL string `json:"specUrl"`
	// Changes is the change list of the ticket's own open spec on the block
	// model (never null).
	Changes  []tree.Change   `json:"changes"`
	Labels   []string        `json:"labels"`
	WaitsOn  []string        `json:"waitsOn"` // readable reasons; empty unless blocked or waiting
	Blockers []StatusBlocker `json:"blockers"`
}

// StatusPage is a book page a ticket names with a page: label.
type StatusPage struct {
	Label string `json:"label"` // arch/<path> or <module>/<path>
	Title string `json:"title"`
	// URL is the page's route in the Books view; "" when no page in the
	// project's books has the label.
	URL string `json:"url"`
}

// StatusBlocker is one ticket a ticket waits on.
type StatusBlocker struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      string `json:"state"` // "unknown" when the token can't read it
	Team       string `json:"team"`  // "" when unreadable
	Satisfied  bool   `json:"satisfied"`
	// District is the outside district it is drawn on; "" = not drawn on its own.
	District string `json:"district"`
}

// BooksView is GET /app/user/api/projects/{project}/books: a project's books
// and its open requests (metafore/books/architecture/usage/jam/books.md#the-books-api).
type BooksView struct {
	Model   string `json:"model"` // "marks"; a project on the block model answers TreeBooksView
	Project string `json:"project"`
	// Commit is the commit the books were last imported from; "" = never.
	Commit   string             `json:"commit"`
	Books    []BookEntry        `json:"books"`
	Requests []BookRequestEntry `json:"requests"`
}

// TreeBooksView is GET …/books on a project on the block model: its books
// (with their nav, by page id), its as-is pages, and its open requests
// (books-lifecycle.md, "The books API").
type TreeBooksView struct {
	Model    string             `json:"model"` // "tree"
	Project  string             `json:"project"`
	Books    []TreeBook         `json:"books"`
	Pages    []TreePageEntry    `json:"pages"`
	Requests []TreeRequestEntry `json:"requests"`
}

// TreeBook is a book of a project on the block model.
type TreeBook struct {
	Folder        string         `json:"folder"`
	Name          string         `json:"name"`
	Title         string         `json:"title"`
	Label         string         `json:"label"`
	Nav           []TreeNavEntry `json:"nav"`
	InternalAreas []string       `json:"internalAreas"`
	Public        bool           `json:"public"`
}

// TreeNavEntry is an entry of a book's nav: a page by id, or a link outside
// the books (URL), with its own title and children.
type TreeNavEntry struct {
	Page     string         `json:"page,omitempty"`
	URL      string         `json:"url,omitempty"`
	Title    string         `json:"title,omitempty"`
	Children []TreeNavEntry `json:"children,omitempty"`
}

// TreePageEntry is a page as TreeBooksView lists it.
type TreePageEntry struct {
	ID    string `json:"id"`
	Book  string `json:"book"`  // its book's folder
	Path  string `json:"path"`  // in the book, with .md
	Label string `json:"label"` // its book's label and its catalog id
	Title string `json:"title"`
}

// TreeRequestEntry is an open request on the block model: its id, title,
// lifecycle state, Check state, and change list.
type TreeRequestEntry struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Lifecycle string        `json:"lifecycle"`
	State     *BookCheck    `json:"state,omitempty"`
	Changes   []tree.Change `json:"changes"`
	// Added is the pages its add-page edits add, with the ids, paths and
	// labels the server gave them, and the title of the added doc (never null).
	Added []TreePageEntry `json:"added"`
}

// TreeBookPage is GET …/books/pages/{pageID}?v=next|goal|<request id>: a page on the block model.
type TreeBookPage struct {
	Page     tree.Page          `json:"page"`              // the as-is page; for a page only the version has, the version's
	Overlay  *tree.Page         `json:"overlay,omitempty"` // v=goal or v=<id>: the marked page (tree.MarkPages)
	Requests []TreeRequestEntry `json:"requests"`          // open requests that change this page
	// Goal and Base are set with v=<request id>: Goal is the request's goal
	// page unmarked, Base the page with only the requests in its after
	// applied (absent for a page the request adds). Page stays the as-is
	// page (the version's for a page only the version has).
	Goal *tree.Page `json:"goal,omitempty"`
	Base *tree.Page `json:"base,omitempty"`
}

// PublicBookExport is the shape of the <folder>.json asset Jam publishes for
// a public book, and of the app's manual/book.json: a mirror of
// jam.PublicBookExport, which lives in package jam, so the app's types have it.
// Nothing in userui serves it.
type PublicBookExport struct {
	Book  TreeBook          `json:"book"`
	Pages []tree.Page       `json:"pages"`
	Files map[string]string `json:"files"`
}

// TreeBookRequest is GET …/books/requests/{id} on a project on the block
// model, and the answer of every write.
type TreeBookRequest struct {
	ID        string        `json:"id"`
	Unit      string        `json:"unit"` // the request's work item, for the panel's Work item link
	Title     string        `json:"title"`
	Changelog string        `json:"changelog"`
	After     []string      `json:"after"`
	Lifecycle string        `json:"lifecycle"`
	Version   int           `json:"version"`
	Base      int           `json:"base"`
	State     *BookCheck    `json:"state,omitempty"`
	Findings  []BookFinding `json:"findings"`
	Moves     []string      `json:"moves"`
	Changes   []tree.Change `json:"changes"`
	Edits     []tree.Edit   `json:"edits"` // an add-file's Data is left out
}

// BookEntry is one book: its folder under metafore/books/ (the routes' {book}),
// its name, title, and label, its nav, and its pages.
type BookEntry struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Label  string `json:"label"` // such as "arch/"; "" when it has none
	// Nav is its nav files, in book.yml's nav order, each with its text as
	// imported (the open requests' anchors in it). A file book.yml names and
	// the book doesn't hold isn't listed.
	Nav   []BookNav       `json:"nav"`
	Pages []BookPageEntry `json:"pages"` // every page, by path
}

// BookNav is one nav.md of a book.
type BookNav struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// BookPageEntry is a page as a book lists it.
type BookPageEntry struct {
	Path  string `json:"path"`  // in the book, with .md
	Label string `json:"label"` // its book's label and its catalog id
	Title string `json:"title"` // its first heading; "" when it has none
}

// BookRequestEntry is an open request: its id, its title, and its Check
// state (absent when Jam hasn't checked it, or when its request.yml
// doesn't parse).
type BookRequestEntry struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	State *BookCheck `json:"state,omitempty"`
	// Pages is the pages (and nav files) it has an anchor in, by their
	// paths under metafore/books/; in BooksView only.
	Pages []string `json:"pages,omitempty"`
}

// BookCheck is a request's Check state, as Jam's Check gives it
// (books-requests.md, "A request's Check state").
type BookCheck struct {
	Ready     bool        `json:"ready"`
	Conflicts []string    `json:"conflicts"`
	Stale     []BookStale `json:"stale"`
	BlockedBy []string    `json:"blockedBy"`
	NotAfter  []string    `json:"notAfter"`
	DeadLinks []string    `json:"deadLinks"` // the links, as written, that name no page
	Errors    int         `json:"errors"`
}

// BookStale is a page a request removes that has changed or is gone since
// the request was written, or, with field, a front-matter field of page
// that the request changes, whose value has changed or is gone.
type BookStale struct {
	Page  string `json:"page"`
	Node  string `json:"node,omitempty"` // a node id; the block model only
	Field string `json:"field,omitempty"`
}

// BookPage is GET …/books/{book}/pages/{path}: a page of a book.
type BookPage struct {
	Book  string `json:"book"` // its book's folder
	Path  string `json:"path"` // in the book, with .md
	Label string `json:"label"`
	Title string `json:"title"`
	// Text is the page as imported, with the open requests' anchors in it;
	// AsIs is that text with every anchor stripped (Next).
	Text      string         `json:"text"`
	AsIs      string         `json:"asIs"`
	Revisions []BookRevision `json:"revisions"` // oldest first
	// Requests is the open requests with an anchor in the page, by id.
	Requests []BookRequestEntry `json:"requests"`
}

// BookRevision is one version of a page's as-is text.
type BookRevision struct {
	N      int       `json:"n"`
	Commit string    `json:"commit"`
	At     time.Time `json:"at"`
}

// BookRequest is GET …/books/requests/{id}: a request, with its lifecycle
// state, its version, its Check state (absent when Jam hasn't checked it),
// and the Check findings about it.
type BookRequest struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Config    string            `json:"config"`    // its request.yml
	Files     []BookRequestFile `json:"files"`     // its new files, by path
	Lifecycle string            `json:"lifecycle"` // draft, proposed, approved, building, applied, or removed
	Version   int               `json:"version"`
	State     *BookCheck        `json:"state,omitempty"`
	Findings  []BookFinding     `json:"findings"`
	// Moves is the moves the viewer may make on it now: edit, propose,
	// approve, apply, and remove, as its state and their rights allow
	// (books-lifecycle.md, "Who may do what").
	Moves []string `json:"moves"`
}

// BookFinding is one Check finding: its level (error, decision, or info),
// its code, such as stale, and the file and line it is at (0: none).
type BookFinding struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Page    string `json:"page,omitempty"` // a page id; the block model only
	Node    string `json:"node,omitempty"` // a node id; the block model only
	Message string `json:"message"`
}

// BookRequestCreate is POST …/books/requests: a new request in draft on
// the parent unit Unit (its tracker key or its id), whose key becomes the
// request's id.
type BookRequestCreate struct {
	Unit      string `json:"unit"`
	Title     string `json:"title"`
	Changelog string `json:"changelog"`
}

// BookRequestEdit is POST …/books/requests/{id}/edit: ops, applied in
// order, all or none, written against the request's Version
// (books-lifecycle.md, "Editing a request").
type BookRequestEdit struct {
	Version int          `json:"version"`
	Ops     []BookEditOp `json:"ops"`
	// Edits and Pages are the block model's: direct edits by node id, and the
	// editor's whole goal pages, which Jam diffs against the request's base.
	Edits []tree.Edit `json:"edits,omitempty"`
	Pages []tree.Page `json:"pages,omitempty"`
}

// BookRequestApprove is POST …/books/requests/{id}/approve: Version is the
// request's version the approver read, and is required (400 without it);
// Jam refuses (409) a request that has moved on since.
type BookRequestApprove struct {
	Version int `json:"version"`
}

// BookEditOp is one of an edit's ops: Op names it (page, change, insert,
// delete, front, drop, add-page, remove-page, add-file, or fields), and the
// other fields are its arguments, as books-lifecycle.md's ops table has
// them.
type BookEditOp struct {
	Op     string `json:"op"`
	Page   string `json:"page,omitempty"`
	Path   string `json:"path,omitempty"`  // add-page's, remove-page's, and add-file's
	Field  string `json:"field,omitempty"` // front's
	Node   string `json:"node,omitempty"`  // drop's: the node whose edits go; the block model only
	Find   string `json:"find,omitempty"`
	Before bool   `json:"before,omitempty"` // an insert before find, not after
	// In has change, insert, and delete find their text in the text that
	// request, one in this one's after, adds, and write their marks there.
	In        string    `json:"in,omitempty"`
	Text      *string   `json:"text,omitempty"`
	Data      string    `json:"data,omitempty"` // add-file's bytes, in base64
	Title     *string   `json:"title,omitempty"`
	Changelog *string   `json:"changelog,omitempty"`
	After     *[]string `json:"after,omitempty"`
}

// BookRequestRefusal is a refused write: an APIError (Code conflict for a
// 409, refused for a 422 naming the op), with, for a 409 on the version,
// the request's Version now, or, for a refusal because of Check, its
// findings.
type BookRequestRefusal struct {
	Error    string        `json:"error"`
	Code     string        `json:"code"`
	Version  int           `json:"version,omitempty"`
	Findings []BookFinding `json:"findings,omitempty"`
}

// BookRequestFile is a request's new file, by its path under
// metafore/books/: a page's text, or, for an image or an attachment, no
// text.
type BookRequestFile struct {
	Path string `json:"path"`
	Text string `json:"text,omitempty"`
}
