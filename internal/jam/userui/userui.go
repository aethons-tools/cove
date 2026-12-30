// Package userui serves the user area under /app/user: the Jam app (web/app,
// embedded via uiassets) and the JSON API and byte/stream routes it reads
// over the person's channels (jam.UserChannels on the channel log), with a
// read-only History of the legacy log. It has its own gate (no loopback
// trust); identity is per-request via jam.ParticipantFrom.
package userui

import (
	"context"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// Deps are what the user area reads: the store, the intercom (who may see and
// post where), the channel log, and the frozen legacy log (its History; nil
// = none).
type Deps struct {
	Store    jam.Store
	Intercom *jam.Intercom
	Log      intercom.Store
	Legacy   jam.LogReader
	// Attachments serves uploads and blobs (nil: attachments off).
	Attachments *jam.Attachments
	// Boards serves whiteboards (nil: off).
	Boards *jam.Boards
	// Ops runs the session header's actions (nil: none offered); Totals
	// derives its cost and counts from session events (nil: none shown).
	Ops    SessionOps
	Totals *sessionevents.TotalsCache
	// PreviewURL maps a session's exposed port name to the URL a
	// collaborator opens (nil: previews off).
	PreviewURL func(actorID, name string) (string, error)
	// Frames mints frame URLs for a preview's View here (nil: framing off;
	// View here is hidden).
	Frames interface {
		FrameURL(p collab.Principal, display, actorID, name string, right collab.Right) (string, error)
	}
	// Events and Hub serve the Thinking tab (nil Events: not recorded).
	Events sessionevents.Store
	Hub    *sessionevents.Hub
	// Send posts the viewer's messages (POST api/messages): the same
	// *jam.ParticipantSendHandler as /app/user/send (nil: 503).
	Send Sender
	// Personal starts the viewer's personal sessions (New session; nil: not
	// offered).
	Personal PersonalStarter
	// KitActivity finds a manager's build of a kit, so a session whose raise
	// waits on it reads "is preparing its kit image" (managers.Hub.KitActivity;
	// nil: never shown).
	KitActivity jam.KitActivityFunc
	// AgentLimit reports where the agent-to-agent limit is tripped, for the
	// session view's Resume, and lifts it (nil: nowhere, and Resume is 503).
	AgentLimit AgentLimit
	// Images resolves a role's current kit (*jam.Supervisor), for the New
	// session dialog's kit-build progress (nil: none shown).
	Images ImageResolver
	// Status gives a project's board for the status view (nil: every
	// project's view is not found).
	Status StatusSource
	// Units is the units of work's store, which api/work reads (nil: every
	// unit is not found).
	Units jam.UnitStore
	// Books is the projects' books, which the books API reads, by project
	// id (nil: every project's books are not found).
	Books books.Store
	// Trees is the block model's store, which a project on it has its
	// requests read from (nil: every project is on marks).
	Trees books.TreeStore
	// BookRequests makes the requests' lifecycle moves, which the books
	// API's write routes call (nil: every write is 503).
	BookRequests *jam.BookRequests
	// Maps saves a project's map, which the map editor's PUT
	// api/projects/{project}/map calls (nil: every save is 503).
	Maps *jam.MapSaver
}

// AgentLimit is the agent-to-agent limit (conversations.adoc#rate-limit):
// whether session messages in a conversation wake no session now, and
// Resume, which lifts it there (*wakeon.Engine).
type AgentLimit interface {
	Tripped(ch ident.ID) bool
	Resume(ch ident.ID) error
}

// ImageResolver is the supervisor's resolution of the image a raise of a
// role would run now: jam.Supervisor.CurrentImage.
type ImageResolver interface {
	CurrentImage(project, role, manager string) (jam.CurrentImage, error)
}

// PersonalStarter starts a personal session owned by owner:
// jam.StartPersonalSession with the runtime's supervisor and allocator.
type PersonalStarter interface {
	StartPersonal(ctx context.Context, owner jam.Member, by string, b jam.PersonalSessionBody) (jam.PersonalSessionResult, error)
}

// Sender posts a participant's message: *jam.ParticipantSendHandler.
type Sender interface {
	Send(p jam.Participant, req jam.SendRequest) (intercom.Squawk, error)
}

// legacyPrefix marks a History channel id (the legacy projection's ids).
const legacyPrefix = "legacy:"

// legacyNames is how the legacy log named the participant in each of their
// projects: as their user name (the name the roster view gave them). Never a
// pre-registry alias: the legacy projection is not project-scoped, so a name
// a migration clash moved to someone else would show that person's history.
func legacyNames(p jam.Participant) map[string]string {
	names := map[string]string{}
	if p.Name == "" {
		return names
	}
	for _, proj := range p.Projects {
		names[proj] = p.Name
	}
	return names
}

// legacyChannels is the participant's History: their conversations in the
// legacy log, projected as before the channel log (per project, as their
// roster name), ids prefixed legacyPrefix, all read.
func legacyChannels(p jam.Participant, d Deps) []jam.ChannelView {
	if d.Legacy == nil {
		return nil
	}
	var all []jam.ChannelView
	seen := map[string]bool{}
	instances := d.Store.ListInstances()
	names := legacyNames(p)
	for _, proj := range p.Projects {
		name, ok := names[proj]
		if !ok {
			continue
		}
		roster := jam.Roster{}
		if pr, ok := d.Store.GetProject(proj); ok {
			for _, ch := range d.Store.ListChannels(pr.ID, jam.SourceRoom) {
				roster.Channels = append(roster.Channels, jam.RosterChannel{Name: ch.Key})
			}
		}
		target := intercom.Target{Kind: "human", Ref: name}
		var insts []jam.Instance
		for _, i := range instances {
			if jam.SameProject(d.Store, i.Project, proj) {
				i.Project = proj // the legacy projection labels by name
				insts = append(insts, i)
			}
		}
		for _, ch := range jam.ProjectChannels(target, d.Legacy, roster, insts, nil) {
			if seen[ch.ID] {
				continue
			}
			seen[ch.ID] = true
			ch.ID, ch.Unread, ch.Phase, ch.NeedsYou = legacyPrefix+ch.ID, 0, "", false
			all = append(all, ch)
		}
	}
	return all
}

// legacyKind is a History conversation's kind, in the conversation model's
// words.
var legacyKind = map[jam.ChannelKind]string{jam.ChannelNamed: "room", jam.ChannelDM: "dm", jam.ChannelStudio: "session"}

// viewKind is the conversation kind the app shows for ch.
func viewKind(ch jam.ChannelView) string {
	if ch.Source != "" {
		return string(ch.Source)
	}
	return legacyKind[ch.Kind]
}

// channelRow is ch's rail row; selectedID is the open conversation.
func channelRow(ch jam.ChannelView, selectedID string) ChannelRow {
	if ch.ID == selectedID {
		// The open conversation is being read: the app commits its
		// cursor only after it loads (POST api/conversations/{c}/read), so the stored
		// count would otherwise linger in the rail and app badge.
		ch.Unread = 0
	}
	project := ch.Project
	if jam.IsChat(ch.Source) {
		project = "" // a dm or group belongs to no project, whatever its channel's
	}
	return ChannelRow{
		ID:          ch.ID,
		Label:       ch.Label,
		Project:     project,
		Kind:        viewKind(ch),
		NeedsYou:    ch.NeedsYou,
		Phase:       ch.Phase,
		Unread:      ch.Unread,
		OpenAsks:    ch.OpenAsks,
		LastSeq:     ch.LastSeq,
		Selected:    ch.ID == selectedID,
		Mission:     ch.Mission,
		cardSession: ch.CardSession,
	}
}

// unreadTotal is the sum of Unread over sections (History rows are always
// read).
func unreadTotal(sections ...[]ChannelRow) int {
	n := 0
	for _, rows := range sections {
		for _, r := range rows {
			n += r.Unread
		}
	}
	return n
}
