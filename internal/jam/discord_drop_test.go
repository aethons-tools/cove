package jam

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// An older backup's Discord data is dropped on import, each thing logged:
// the discord connection and its account (kept removed), a member's and a roster human's
// delivery addresses, a channel's bindings and a project's chat service.
// The rest stays.
func TestDropSnapshotDiscord(t *testing.T) {
	pid, uid := ident.New(ident.Project), ident.New(ident.User)
	disc, lin := ident.New(ident.Connection), ident.New(ident.Connection)
	room := ident.New(ident.Channel)
	snap := ConfigSnapshot{
		Projects: []Project{{ID: pid, Name: "acme", ChatService: ignoredKey{true},
			Roster: Roster{Humans: []Human{{Name: "bob", Delivery: ignoredKey{true}}}}}},
		Connections: []Connection{{ID: disc, Kind: "discord", Name: "discord", Status: StatusLive}, {ID: lin, Kind: "linear", Name: "linear", Status: StatusLive}},
		Accounts: []Account{{ID: ident.New(ident.Account), ConnectionID: disc, ServiceUID: "111", UserID: uid, Status: StatusLive},
			{ID: ident.New(ident.Account), ConnectionID: lin, Handle: "@alice", UserID: uid, Status: StatusLive}},
		Memberships: []Membership{{ProjectID: pid, UserID: uid, Delivery: ignoredKey{true}}},
		Channels:    []Channel{{ID: room, ProjectID: pid, Kind: SourceRoom, Key: "ops", Bindings: ignoredKey{true}}},
	}
	var logged bytes.Buffer
	DropSnapshotDiscord(&snap, slog.New(slog.NewTextHandler(&logged, nil)))

	if len(snap.Connections) != 2 || len(snap.Accounts) != 2 {
		t.Fatalf("connections %+v, accounts %+v; want both kept", snap.Connections, snap.Accounts)
	}
	if snap.Connections[0].Status != StatusRemoved || snap.Accounts[0].Status != StatusRemoved {
		t.Errorf("discord connection %+v, account %+v; want them removed", snap.Connections[0], snap.Accounts[0])
	}
	if snap.Connections[1].Status != StatusLive || snap.Accounts[1].Status != StatusLive {
		t.Errorf("linear connection %+v, account %+v; want them live", snap.Connections[1], snap.Accounts[1])
	}
	if snap.Projects[0].ChatService.Present || snap.Projects[0].Roster.Humans[0].Delivery.Present ||
		snap.Memberships[0].Delivery.Present || snap.Channels[0].Bindings.Present {
		t.Fatalf("snapshot still holds Discord data: %+v", snap)
	}
	if len(snap.Memberships) != 1 || len(snap.Channels) != 1 || snap.Channels[0].Key != "ops" {
		t.Fatalf("memberships %+v, channels %+v; want them kept", snap.Memberships, snap.Channels)
	}
	for _, want := range []string{
		`msg="config import: removed a discord connection and its accounts" connection=` + string(disc) + ` name=discord status=live accounts=1`,
		`msg="config import: dropped a member's delivery addresses" project=` + string(pid) + ` user=` + string(uid),
		`msg="config import: dropped a channel's bindings" channel=` + string(room) + ` kind=room key=ops`,
		`msg="config import: dropped a project's chat service" project=` + string(pid) + ` name=acme`,
		`msg="config import: dropped a roster human's delivery addresses" project=acme human=bob`,
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logged.String())
		}
	}
	logged.Reset()
	DropSnapshotDiscord(&snap, slog.New(slog.NewTextHandler(&logged, nil)))
	if logged.Len() != 0 {
		t.Fatalf("a second drop logged:\n%s", logged.String())
	}
}
