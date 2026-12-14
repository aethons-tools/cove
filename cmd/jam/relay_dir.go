package main

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/notify"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/relay"
	"github.com/aethons-tools/cove/internal/tracker"
)

// directory is the concrete relay.Directory over the channel registry
// (intercom slice 2b): a squawk is rendered onto its channel's surfaces —
// ticket and room bindings, a chat's members' inboxes — and a foreign event
// is routed by its surface (a ticket's binding, a room's channel) or by the
// receipt of the post it replies to (Discord). It is the Discord, push and
// notify engines' directory; each project's tracker relay routes by its own
// view of it (trackerRelay). The push service is egress only: a squawk's
// notified people's devices. So is notify: the same people's open Jam
// streams.
type directory struct {
	store     jam.Store
	ic        *jam.Intercom
	tracker   jam.TrackerFor  // a project's tracker connection (its ticket bindings')
	trackers  func() []string // the projects with a tracker relay, by id (nil: none)
	discord   ident.ID        // the Discord connection (Jam's bot); "" without one
	receipts  *fileReceipts   // discord-msg-id → receipt (nil when discord unconfigured)
	log       *slog.Logger    // optional: debug attribution notes
	pushOn    bool            // runtime.push is set: Surfaces("push") lists devices
	pushFocus *push.Focus     // who has which conversation open (nil: nobody's suppressed)
	notifyOn  bool            // the user app is served: Surfaces("notify") lists recipients
	units     jam.UnitStore   // a comment's unit, whose work log it goes to (nil: by the issue's binding only)
}

// trackerRelay is one project's tracker relay as its engine routes by: the
// directory, scoped to the project's channels and its tracker connection's
// bindings, so it carries comments both ways on that project's tickets only.
type trackerRelay struct {
	*directory
	project      string   // the project's id
	conn         ident.ID // its tracker connection
	kind         string   // the connection's kind (relay service); "" = linear
	selfIdentity string   // Jam's tracker identity (Linear user id, GitHub login): the self-post filter
}

func (t *trackerRelay) service() string { return cmp.Or(t.kind, tracker.KindLinear) }

// owns reports whether ch is a channel of the relay's project.
func (t *trackerRelay) owns(ch jam.Channel) bool { return inProject(t.store, t.project, ch) }

// inProject reports whether ch is a channel of project: by id, or by the
// name serve resolved it by while the project didn't exist yet.
func inProject(store jam.Store, project string, ch jam.Channel) bool {
	if string(ch.ProjectID) == project {
		return true
	}
	id, ok := jam.ProjectIDOf(store, project)
	return ok && id == ch.ProjectID
}

// Projects is the relay's project: its tracker's feed is polled once, under
// it.
func (t *trackerRelay) Projects(string) []string { return []string{t.project} }

// Surfaces lists where m goes on the project's tracker (directory.surfaces).
func (t *trackerRelay) Surfaces(service string, m intercom.Squawk) []relay.Delivery {
	if service != t.service() {
		return nil
	}
	return t.surfaces(service, m, t)
}

// Route maps a comment on the project's tracker (routeTracker).
func (t *trackerRelay) Route(service, _ string, e relay.Event) (relay.Routed, bool) {
	if service != t.service() {
		return relay.Routed{}, false
	}
	return t.routeTracker(service, e)
}

// trackerOf is project's (by id) tracker connection; false when it has none
// (or the directory knows no trackers).
func (d *directory) trackerOf(project ident.ID) (ident.ID, bool) {
	if d.tracker == nil {
		return "", false
	}
	return d.tracker(project)
}

func (d *directory) debug(msg string, args ...any) {
	if d.log != nil {
		d.log.Debug(msg, args...)
	}
}

// Projects lists the projects a relay engine polls, by id. Discord covers every
// project whose chat service is discord, plus each project with a tracker
// relay; a tracker's feed is polled by its project's relay (trackerRelay).
// Push and notify poll nothing (no ingress).
func (d *directory) Projects(service string) []string {
	if service != "discord" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, name := range d.store.ListProjects() {
		if p, ok := d.store.GetProject(name); ok && jam.ChatKind(d.store, p) == "discord" && !seen[string(p.ID)] {
			seen[string(p.ID)] = true
			out = append(out, string(p.ID)) // by id: cursors outlive a rename
		}
	}
	if d.trackers != nil {
		for _, p := range d.trackers() {
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// projectOf finds a channel's project record.
func (d *directory) projectOf(ch jam.Channel) (jam.Project, bool) {
	e, ok := d.store.Resolve(ch.ProjectID)
	if !ok {
		return jam.Project{}, false
	}
	return d.store.GetProject(e.Name)
}

// isSession reports whether a participant is a session (a ses_ id, or a
// grandfathered one: the only ids that aren't registry ids).
func isSession(id ident.ID) bool {
	_, err := ident.Parse(string(id))
	return err != nil || id.Kind() == ident.Session
}

// Surfaces lists where m goes on service, minus the surface it came from:
// on Discord (directory.surfaces), push (pushSurfaces) and notify
// (notifySurfaces). A tracker's surfaces are its relay's (trackerRelay).
func (d *directory) Surfaces(service string, m intercom.Squawk) []relay.Delivery {
	switch service {
	case push.Service:
		return d.pushSurfaces(m) // asks notify: not paused for parts
	case notify.Service:
		return d.notifySurfaces(m) // likewise
	case "discord":
		return d.surfaces(service, m, nil)
	}
	return nil
}

// surfaces lists where m goes on service, minus the surface it came from.
// On a tracker (t, the project's relay) only a channel of t's project goes
// anywhere.
//
//   - A ticket or room: each of its bindings on a connection of service (on
//     a tracker, on t's connection).
//   - A dm or a group: each person in it (but the author) on their Discord
//     inbox when the project chats over Discord; anyone without one is
//     @-mentioned on the tracker ticket of a session in it (the pre-channel "user:x
//     from a ticket session" delivery).
//
// Discord shows "<author>: " before every body; the tracker before a person's
// (Jam posts as itself), never before a session's.
func (d *directory) surfaces(service string, m intercom.Squawk, t *trackerRelay) []relay.Delivery {
	if len(m.Parts) > 0 {
		return nil // relays are paused for parts (asks): the Inbox (/app/user) only
	}
	ch, ok := d.store.GetChannel(m.Channel)
	if !ok || t != nil && !t.owns(ch) {
		return nil
	}
	from := d.ic.PartyOf(m.From)
	prefix := func(svc string) string {
		if svc == "discord" || !isSession(m.From) {
			return from.Label + ": "
		}
		return ""
	}
	cameFrom := func(conn ident.ID, ref string) bool { return m.Origin == conn && m.OriginRef == ref }
	var out []relay.Delivery
	switch ch.Kind {
	case jam.SourceWork, jam.SourceRoom:
		if jam.IsLocalNotice(m.ID) {
			return nil // Jam's own note: never a public comment or a room post
		}
		for _, b := range ch.Bindings {
			conn, ok := d.store.GetConnection(b.ConnectionID)
			if !ok || conn.Kind != service || t != nil && b.ConnectionID != t.conn || cameFrom(b.ConnectionID, b.Ref) {
				continue
			}
			out = append(out, relay.Delivery{Service: service, Address: b.Ref, BodyPrefix: prefix(service)})
		}
	case jam.SourceDM, jam.SourceGroup:
		p, ok := d.projectOf(ch)
		if !ok {
			return nil
		}
		discordChat := jam.ChatKind(d.store, p) == "discord"
		var ticket string
		var mentions []string
		for _, mm := range d.store.ChannelMembers(ch.ID) {
			if isSession(mm.ParticipantID) {
				if inst, ok := d.store.GetInstance(string(mm.ParticipantID)); ok && inst.Phase != jam.PhaseGone && inst.Unit != "" && ticket == "" {
					ticket = inst.Unit
				}
				continue
			}
			if mm.ParticipantID == m.From || mm.ParticipantID.Kind() != ident.User {
				continue
			}
			mem, ok := jam.MemberOf(d.store, p.ID, mm.ParticipantID)
			if !ok {
				continue // no longer a member of the project: nothing to deliver to
			}
			if inbox, ok := mem.Inbox("discord"); ok && discordChat {
				if service == "discord" && !cameFrom(d.discord, inbox) {
					out = append(out, relay.Delivery{Service: "discord", Address: inbox, BodyPrefix: prefix("discord")})
				}
				continue
			}
			if h := mem.HandleOn(service); t != nil && h != "" {
				mentions = append(mentions, "@"+strings.TrimPrefix(h, "@"))
			}
		}
		// The tracker fallback carries a session's message to a person (the
		// pre-channel "user:x from a ticket session"); a person's chat
		// message is never made a public comment.
		// The session's unit must be a ticket on the tracker (canonical on
		// github; another repo's would never land). An escalation notice
		// takes no fallback: its copy in the unit's log is the issue's comment.
		if t != nil && isSession(m.From) && len(mentions) > 0 && !jam.IsEscalationNotice(m.ID) {
			if key, onTicket := jam.TicketUnit(d.store, t.conn, ticket); onTicket && !cameFrom(t.conn, key) {
				out = append(out, relay.Delivery{Service: service, Address: key, BodyPrefix: strings.Join(mentions, " ") + " " + prefix(service)})
			}
		}
	}
	return out
}

// pushSurfaces lists one delivery per (recipient, device) of m — its
// recipients by the notify rule (push.Recipients over the live audience,
// minus people focused on its channel), each of their subscriptions
// addressed by push.AddressFor so the engine tracks every device apart. For
// push, BodyPrefix carries the recipient's user id (push never renders a
// body prefix): the surface's Deliver reads it to find the device.
func (d *directory) pushSurfaces(m intercom.Squawk) []relay.Delivery {
	if !d.pushOn {
		return nil
	}
	var focused func(user, channel ident.ID) bool
	if d.pushFocus != nil {
		focused = d.pushFocus.Focused
	}
	var out []relay.Delivery
	for _, rc := range push.Recipients(pushReader{store: d.store, ic: d.ic}, m, focused) {
		for _, sub := range d.store.PushSubscriptions(rc.User) {
			out = append(out, relay.Delivery{Service: push.Service, Address: push.AddressFor(sub.Endpoint), BodyPrefix: string(rc.User)})
		}
	}
	return out
}

// Route maps a Discord event into the channel log (push and notify have no
// ingress; a tracker's events are its relay's, trackerRelay).
func (d *directory) Route(service, project string, e relay.Event) (relay.Routed, bool) {
	if service == "discord" {
		return d.routeDiscord(e)
	}
	return relay.Routed{}, false
}

// routeTracker drops Jam's own comments (its posts, echoed back on the feed),
// then maps the issue to its channel in the project (channelFor). A
// comment on an issue no channel of the project holds is unroutable.
// On GitHub and GitLab it drops Jam's own by login or username, and any bot
// account's comment; an unknown viewer (a GitHub App token's ErrNoViewer)
// drops nobody by name. On Linear it drops an author id equal to the
// viewer's, even an empty one: never a display name, which another person
// may share (COV-359).
func (t *trackerRelay) routeTracker(service string, e relay.Event) (relay.Routed, bool) {
	if service == tracker.KindGitHub || service == tracker.KindGitLab {
		if e.AuthorBot || (t.selfIdentity != "" && e.Author == t.selfIdentity) {
			return relay.Routed{}, false
		}
	} else if e.AuthorID == t.selfIdentity {
		return relay.Routed{}, false
	}
	ch, ok := t.channelFor(e.Surface)
	if !ok || !t.owns(ch) {
		return relay.Routed{}, false
	}
	from, ok := t.author(service, ch, e.Surface, e.AuthorID, e.Author)
	if !ok {
		return relay.Routed{}, false
	}
	r := relay.Routed{Channel: ch.ID, From: from, Origin: t.conn, OriginRef: e.Surface}
	if e.ReplyToForeign != "" {
		r.ReplyTo = "in:" + service + ":" + e.ReplyToForeign
	}
	return r, true
}

// channelFor is the channel a comment on issue ref goes to: the work log of
// the unit ref names (its key, or a key it held before), found through the
// unit (work-unit-stream.md#identity), so a comment on an issue's new key
// reaches the log a session works in; else, when no unit has a live log,
// the channel holding the issue's binding on the relay's connection (a
// ticket's, or a room bound to it).
func (t *trackerRelay) channelFor(ref string) (jam.Channel, bool) {
	if t.units != nil {
		if u, ok := t.units.UnitByRef(string(t.conn), ref); ok && u.Log != "" {
			if ch, ok := t.store.GetChannel(u.Log); ok && ch.Status == jam.StatusLive {
				return ch, true
			}
		}
	}
	return t.store.ChannelByBinding(t.conn, ref)
}

// routeDiscord maps a Discord message: a reply goes to the conversation of
// the post it answers (its receipt's channel, while it is live); a non-reply
// goes to the room bound to the Discord channel, if any. Anything else — a
// reply to a post from before the channel log (its receipt names no
// channel), a non-reply in a shared inbox, Jam's own posts, a bot — is
// unroutable.
func (d *directory) routeDiscord(e relay.Event) (relay.Routed, bool) {
	if e.AuthorBot {
		return relay.Routed{}, false
	}
	var ch jam.Channel
	r := relay.Routed{Origin: d.discord, OriginRef: e.Surface}
	if e.ReplyToForeign != "" {
		rc, ok := d.receipts.Lookup(e.ReplyToForeign)
		if !ok {
			return relay.Routed{}, false
		}
		r.ReplyTo = rc.Message
		if r.ReplyTo == "" {
			r.ReplyTo = "in:discord:" + e.ReplyToForeign
		}
		if rc.Channel == "" {
			d.debug("relay: discord reply to a post from before the channel log; dropped", "session", rc.Actor)
			return relay.Routed{}, false
		}
		if ch, ok = d.store.GetChannel(ident.ID(rc.Channel)); !ok || ch.Status != jam.StatusLive {
			return relay.Routed{}, false // its conversation is gone (archived, or its project removed)
		}
	} else {
		var ok bool
		if ch, ok = d.store.ChannelByBinding(d.discord, e.Surface); !ok {
			return relay.Routed{}, false
		}
	}
	from, ok := d.author("discord", ch, e.Surface, e.AuthorID, e.Author)
	if !ok {
		return relay.Routed{}, false
	}
	r.Channel, r.From = ch.ID, from
	return r, true
}

// author names who a foreign event is from: on Discord, the member the
// attribution rules give it to (jam.DiscordAuthorOf: their bound Discord id,
// or an unbound member's own inbox); otherwise the account the author's
// service id is recorded as (never their display name, which anyone can
// set) — or the user an operator linked it to, when they're a member of the
// channel's project. ok=false: no service id to record.
func (d *directory) author(kind string, ch jam.Channel, surface, uid, label string) (ident.ID, bool) {
	p, ok := d.projectOf(ch)
	if !ok {
		return "", false
	}
	if kind == "discord" {
		if m, by, ok := jam.DiscordAuthorOf(d.store, p.ID, surface, uid); ok {
			d.debug("relay: discord reply attributed", "project", p.Name, "user", string(m.User.ID), "by", by)
			return m.User.ID, true
		}
	}
	if uid == "" {
		return "", false
	}
	conn, ok := d.authorConnection(kind, p.ID)
	if !ok {
		var err error
		if conn, err = d.store.CreateConnection(jam.Connection{Kind: kind, Name: kind}); err != nil {
			if conn, ok = d.store.ConnectionOfKind(kind); !ok {
				d.debug("relay: record author: no connection", "kind", kind, "error", err.Error())
				return "", false
			}
		}
	}
	a, ok := d.store.AccountByUID(conn.ID, uid)
	if !ok || a.Label != label {
		var err error
		if a, err = d.store.UpsertAccount(jam.Account{ConnectionID: conn.ID, ServiceUID: uid, Label: label}); err != nil {
			d.debug("relay: record author failed", "kind", kind, "error", err.Error())
			return "", false
		}
	}
	if a.UserID != "" {
		if u, ok := d.store.GetUser(a.UserID); ok && u.Status == jam.StatusLive && d.store.IsMember(p.ID, u.ID) {
			return u.ID, true
		}
	}
	return a.ID, true
}

// authorConnection is the connection kind's authors are recorded on in
// project: its tracker connection when that is of kind (a Jam may hold
// several connections of its kind), else the store's one of that kind.
func (d *directory) authorConnection(kind string, project ident.ID) (jam.Connection, bool) {
	if id, ok := d.trackerOf(project); ok {
		if c, ok := d.store.GetConnection(id); ok && c.Kind == kind {
			return c, true
		}
	}
	return d.store.ConnectionOfKind(kind)
}

// Post appends a routed foreign event to its channel, trusted (its surface
// already placed it), with the channel's audience.
func (d *directory) Post(r relay.Routed, m intercom.Squawk) error {
	ch, ok := d.store.GetChannel(r.Channel)
	if !ok {
		return fmt.Errorf("%w: %w", relay.ErrPermanent, jam.ErrChannelNotFound)
	}
	_, err := d.ic.PostTrusted(ch, m)
	for _, permanent := range []error{jam.ErrRemoved, intercom.ErrDuplicateID, intercom.ErrInvalid} {
		if errors.Is(err, permanent) {
			return fmt.Errorf("%w: %w", relay.ErrPermanent, err)
		}
	}
	return err
}
