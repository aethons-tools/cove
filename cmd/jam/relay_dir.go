package main

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/relay"
)

// directory is the concrete relay.Directory over the channel registry
// (intercom slice 2b), the push engine's directory. Push is egress only: a
// squawk goes to its notified people's devices, and nothing is routed in.
// The PR watchers use its author.
type directory struct {
	store     jam.Store
	ic        *jam.Intercom
	log       *slog.Logger // optional: debug attribution notes
	pushOn    bool         // runtime.push is set: Surfaces("push") lists devices
	pushFocus *push.Focus  // who has which conversation open (nil: nobody's suppressed)
}

func (d *directory) debug(msg string, args ...any) {
	if d.log != nil {
		d.log.Debug(msg, args...)
	}
}

// Projects lists the projects a relay engine polls: none, as push has no
// ingress.
func (d *directory) Projects(string) []string { return nil }

// projectOf finds a channel's project record.
func (d *directory) projectOf(ch jam.Channel) (jam.Project, bool) {
	e, ok := d.store.Resolve(ch.ProjectID)
	if !ok {
		return jam.Project{}, false
	}
	return d.store.GetProject(e.Name)
}

// Surfaces lists where m goes on service: push's devices (pushSurfaces).
func (d *directory) Surfaces(service string, m intercom.Squawk) []relay.Delivery {
	if service == push.Service {
		return d.pushSurfaces(m) // asks notify: not paused for parts
	}
	return nil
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

// Route maps a foreign event into the channel log: never, as push has no
// ingress.
func (d *directory) Route(string, string, relay.Event) (relay.Routed, bool) {
	return relay.Routed{}, false
}

// author names who a foreign event is from: the account the author's
// service id is recorded as (never their display name, which anyone can
// set) — or the user an operator linked it to, when they're a member of the
// channel's project. ok=false: no service id to record.
func (d *directory) author(kind string, ch jam.Channel, uid, label string) (ident.ID, bool) {
	p, ok := d.projectOf(ch)
	if !ok {
		return "", false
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
