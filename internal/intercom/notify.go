package intercom

import (
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// Notifier wraps a Store and publishes an `intercom` signal on the bus after
// each successful Append (signal-hub.md#what-publishes-a-signal), so live views (the
// /app/user SSE stream), the wake-on engine and the notify relay act on
// change instead of polling. The signal names the squawk, its channel and
// the sessions among its audience, never its content: consumers re-read what
// they are authorized to see. Publishing never blocks or fails the append.
type Notifier struct {
	Store
	bus      signal.Bus
	describe func(channel ident.ID) (kind, unit string)
}

// NewNotifier wraps s, publishing on bus. describe names a channel's kind
// and, for a work log, its unit (nil: neither).
func NewNotifier(s Store, bus signal.Bus, describe func(channel ident.ID) (kind, unit string)) *Notifier {
	return &Notifier{Store: s, bus: bus, describe: describe}
}

// Append appends through the wrapped store, then publishes the append.
func (n *Notifier) Append(m Squawk, audience []ident.ID) (Squawk, error) {
	got, err := n.Store.Append(m, audience)
	if err != nil {
		return got, err
	}
	n.bus.Publish(appendSignal(got, audience, n.describe))
	return got, nil
}

// appendSignal is the `intercom` signal for the append of m to audience
// (signal-format.md#the-blocks); describe as for NewNotifier.
func appendSignal(m Squawk, audience []ident.ID, describe func(ident.ID) (kind, unit string)) signal.Signal {
	b := &signal.Intercom{Channel: string(m.Channel), Message: m.ID}
	if describe != nil {
		b.Kind, b.Unit = describe(m.Channel)
	}
	seen := map[ident.ID]bool{}
	for _, id := range audience {
		if id.Kind() == ident.Session && !seen[id] {
			seen[id] = true
			b.Sessions = append(b.Sessions, string(id))
		}
	}
	return signal.Signal{V: signal.Version, ID: "intercom:" + m.ID, At: m.At, Source: signal.SourceIntercom, Intercom: b}
}
