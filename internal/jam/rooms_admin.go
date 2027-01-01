package jam

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/aethons-tools/cove/internal/ident"
)

// Rooms in the admin plane (intercom slice 2a-3): `jam room` and
// /admin/projects/{project}/rooms, replacing the roster-channel verbs. A
// room lives only in Jam: it binds nothing.

// RoomView is one room for the admin plane.
type RoomView struct {
	ID   ident.ID `json:"id"`
	Name string   `json:"name"`
}

// NewRoomView renders room ch.
func NewRoomView(ch Channel) RoomView {
	return RoomView{ID: ch.ID, Name: ch.Key}
}

// ListRooms returns project's live rooms, sorted by name.
func ListRooms(store Store, p Project) []RoomView {
	out := []RoomView{}
	for _, ch := range store.ListChannels(p.ID, SourceRoom) {
		out = append(out, NewRoomView(ch))
	}
	return out
}

// AddRoom creates project's room name (created=false: it already has one).
func AddRoom(store Store, project, name string) (RoomView, bool, error) {
	p, ok := store.GetProject(project)
	if !ok {
		return RoomView{}, false, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	if ch, ok := store.ChannelByKey(p.ID, SourceRoom, name); ok {
		return NewRoomView(ch), false, nil
	}
	if err := ValidateEntityName(name); err != nil {
		return RoomView{}, false, err
	}
	ch, err := store.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceRoom, Key: name, Label: name})
	if err != nil {
		return RoomView{}, false, err
	}
	return NewRoomView(ch), true, nil
}

// resolveRoom finds project's live room ref names (a name or a channel id).
func resolveRoom(store Store, project, ref string) (Channel, error) {
	p, ok := store.GetProject(project)
	if !ok {
		return Channel{}, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	if id, err := ident.Parse(ref); err == nil && id.Kind() == ident.Channel {
		if ch, ok := store.GetChannel(id); ok && ch.ProjectID == p.ID && ch.Kind == SourceRoom && ch.Status == StatusLive {
			return ch, nil
		}
	} else if ch, ok := store.ChannelByKey(p.ID, SourceRoom, ref); ok {
		return ch, nil
	}
	return Channel{}, fmt.Errorf("%w: room %q in %q", ErrChannelNotFound, ref, project)
}

// RenameRoom renames project's room ref (a name or an id). Nothing refers to
// a room by name but addressing globs (channel:<name>), which follow names.
func RenameRoom(store Store, project, ref, name string) error {
	ch, err := resolveRoom(store, project, ref)
	if err != nil {
		return err
	}
	if err := ValidateEntityName(name); err != nil {
		return err
	}
	return store.RenameChannel(ch.ID, name, name)
}

// RemoveRoom archives project's room ref (a name or an id).
func RemoveRoom(store Store, project, ref string) error {
	ch, err := resolveRoom(store, project, ref)
	if err != nil {
		return err
	}
	return store.ArchiveChannel(ch.ID)
}

func registerRooms(mux *http.ServeMux, store Store, log *slog.Logger) {
	fail := func(w http.ResponseWriter, err error) { http.Error(w, err.Error(), RegistryErrStatus(err)) }
	mux.HandleFunc("GET /admin/projects/{project}/rooms", func(w http.ResponseWriter, r *http.Request) {
		p, ok := store.GetProject(r.PathValue("project"))
		if !ok {
			fail(w, fmt.Errorf("%w: %q", ErrProjectNotFound, r.PathValue("project")))
			return
		}
		writeJSON(w, http.StatusOK, ListRooms(store, p))
	})
}
