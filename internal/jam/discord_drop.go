package jam

import (
	"log/slog"
	"slices"
)

// What an older Jam stored for Discord is dropped at the first start of a
// Jam without it (the architecture book's upgrading page, "Upgrading past
// Discord"): from Postgres by migration 0057 (pgstore_discord.go), from an
// older backup on import (DropSnapshotDiscord). Each room keeps its name,
// members and history.

// discordService is the service of the connections an older Jam kept for
// Discord.
const discordService = "discord"

// dropNote is one thing Jam dropped, to log.
type dropNote struct {
	msg  string
	args []any
}

func logDrops(log *slog.Logger, ds []dropNote) {
	if log == nil {
		return
	}
	for _, d := range ds {
		log.Info(d.msg, d.args...)
	}
}

// DropSnapshotDiscord drops from s what an older Jam stored for Discord —
// discord connections and the accounts on them, members' and roster humans'
// delivery addresses, channel bindings and each project's chat service —
// logging each thing it drops. An import drops them either way
// (importPlan); call it first to log them.
func DropSnapshotDiscord(s *ConfigSnapshot, log *slog.Logger) {
	logDrops(log, dropSnapshotDiscord(s))
}

func dropSnapshotDiscord(s *ConfigSnapshot) []dropNote {
	var out []dropNote
	var conns []string
	s.Connections = slices.DeleteFunc(s.Connections, func(c Connection) bool {
		if c.Kind != discordService {
			return false
		}
		conns = append(conns, string(c.ID))
		n := 0
		for _, a := range s.Accounts {
			if a.ConnectionID == c.ID {
				n++
			}
		}
		out = append(out, dropNote{"config import: dropped a discord connection and its accounts",
			[]any{"connection", string(c.ID), "name", c.Name, "status", string(c.Status), "accounts", n}})
		return true
	})
	s.Accounts = slices.DeleteFunc(s.Accounts, func(a Account) bool { return slices.Contains(conns, string(a.ConnectionID)) })
	for i := range s.Memberships {
		if ms := &s.Memberships[i]; ms.Delivery.Present {
			ms.Delivery = ignoredKey{}
			out = append(out, dropNote{"config import: dropped a member's delivery addresses",
				[]any{"project", string(ms.ProjectID), "user", string(ms.UserID)}})
		}
	}
	for i := range s.Channels {
		if c := &s.Channels[i]; c.Bindings.Present {
			c.Bindings = ignoredKey{}
			out = append(out, dropNote{"config import: dropped a channel's bindings",
				[]any{"channel", string(c.ID), "kind", string(c.Kind), "key", c.Key}})
		}
	}
	for i := range s.Projects {
		p := &s.Projects[i]
		if p.ChatService.Present {
			p.ChatService = ignoredKey{}
			out = append(out, dropNote{"config import: dropped a project's chat service",
				[]any{"project", string(p.ID), "name", p.Name}})
		}
		for j := range p.Roster.Humans {
			if h := &p.Roster.Humans[j]; h.Delivery.Present {
				h.Delivery = ignoredKey{}
				out = append(out, dropNote{"config import: dropped a roster human's delivery addresses",
					[]any{"project", p.Name, "human", h.Name}})
			}
		}
	}
	return out
}
