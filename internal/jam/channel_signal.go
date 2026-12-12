package jam

import "github.com/aethons-tools/cove/internal/ident"

// ChannelSignal describes a channel for its `intercom` signals
// (signal-format.md#the-blocks): its kind and, for a work log, its unit (the
// issue key). An unknown channel is neither.
func ChannelSignal(cs ChannelStore) func(ident.ID) (kind, unit string) {
	return func(id ident.ID) (string, string) {
		c, ok := cs.GetChannel(id)
		if !ok {
			return "", ""
		}
		if c.Kind == SourceWork {
			return string(c.Kind), c.Label
		}
		return string(c.Kind), ""
	}
}
