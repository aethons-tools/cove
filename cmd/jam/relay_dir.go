package main

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/notify"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/relay"
)

// directory is the concrete relay.Directory over the channel registry
// (intercom slice 2b): a squawk is rendered onto its channel's surfaces —
// ticket and room bindings, a chat's members' inboxes — and a foreign event
// is routed by its surface (a room's channel) or by the receipt of the post
// it replies to (Discord). It is the Discord, push and notify engines'
// directory. The push service is egress only: a squawk's notified people's
// devices. So is notify: the same people's open Jam streams.
type directory struct {
	store     jam.Store
	ic        *jam.Intercom
	discord   ident.ID      // the Discord connection (Jam's bot); "" without one
	receipts  *fileReceipts // discord-msg-id → receipt (nil when discord unconfigured)
	log       *slog.Logger  // optional: debug attribution notes
	pushOn    bool          // runtime.push is set: Surfaces("push") lists devices
	pushFocus *push.Focus   // who has which conversation open (nil: nobody's suppressed)
	notifyOn  bool          // the user app is served: Surfaces("notify") lists recipients
}

func (d *directory) debug(msg string, args ...any) {
	if d.log != nil {
		d.log.Debug(msg, args...)
	}
}

// Projects lists the projects a relay engine polls, by id. Discord covers every
// project whose chat service is discord. Push and notify poll nothing (no
// ingress).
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
// (notifySurfaces).
func (d *directory) Surfaces(service string, m intercom.Squawk) []relay.Delivery {
	switch service {
	case push.Service:
		return d.pushSurfaces(m) // asks notify: not paused for parts
	case notify.Service:
		return d.notifySurfaces(m) // likewise
	case "discord":
		return d.surfaces(service, m)
	}
	return nil
}

// surfaces lists where m goes on service, minus the surface it came from.
//
//   - A ticket or room: each of its bindings on a connection of service.
//   - A dm or a group: each person in it (but the author) on their Discord
//     inbox when the project chats over Discord.
//
// Discord shows "<author>: " before every body.
func (d *directory) surfaces(service string, m intercom.Squawk) []relay.Delivery {
	if len(m.Parts) > 0 {
		return nil // relays are paused for parts (asks): the Inbox (/app/user) only
	}
	ch, ok := d.store.GetChannel(m.Channel)
	if !ok {
		return nil
	}
	prefix := d.ic.PartyOf(m.From).Label + ": "
	cameFrom := func(conn ident.ID, ref string) bool { return m.Origin == conn && m.OriginRef == ref }
	var out []relay.Delivery
	switch ch.Kind {
	case jam.SourceWork, jam.SourceRoom:
		if jam.IsLocalNotice(m.ID) {
			return nil // Jam's own note: never a public comment or a room post
		}
		for _, b := range ch.Bindings {
			conn, ok := d.store.GetConnection(b.ConnectionID)
			if !ok || conn.Kind != service || cameFrom(b.ConnectionID, b.Ref) {
				continue
			}
			out = append(out, relay.Delivery{Service: service, Address: b.Ref, BodyPrefix: prefix})
		}
	case jam.SourceDM, jam.SourceGroup:
		p, ok := d.projectOf(ch)
		if !ok {
			return nil
		}
		if jam.ChatKind(d.store, p) != "discord" {
			return nil
		}
		for _, mm := range d.store.ChannelMembers(ch.ID) {
			if isSession(mm.ParticipantID) || mm.ParticipantID == m.From || mm.ParticipantID.Kind() != ident.User {
				continue
			}
			mem, ok := jam.MemberOf(d.store, p.ID, mm.ParticipantID)
			if !ok {
				continue // no longer a member of the project: nothing to deliver to
			}
			if inbox, ok := mem.Inbox("discord"); ok && service == "discord" && !cameFrom(d.discord, inbox) {
				out = append(out, relay.Delivery{Service: "discord", Address: inbox, BodyPrefix: prefix})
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
// ingress).
func (d *directory) Route(service, project string, e relay.Event) (relay.Routed, bool) {
	if service == "discord" {
		return d.routeDiscord(e)
	}
	return relay.Routed{}, false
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
	conn, ok := d.store.ConnectionOfKind(kind)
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
