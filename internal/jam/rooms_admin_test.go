package jam

import (
	"errors"
	"net/http"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

func roomsFixture(t *testing.T) (*MemStore, Project) {
	t.Helper()
	s := NewMemStore()
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	return s, p
}

func TestAddRoom(t *testing.T) {
	s, p := roomsFixture(t)
	v, created, err := AddRoom(s, "acme", "eng")
	if err != nil || !created {
		t.Fatalf("AddRoom = %+v, %v, %v", v, created, err)
	}
	if v.ID.Kind() != ident.Channel || v.Name != "eng" {
		t.Fatalf("view = %+v", v)
	}
	if ch, _ := s.GetChannel(v.ID); ch.Kind != SourceRoom || len(ch.Bindings) != 0 {
		t.Fatalf("room = %+v, want an unbound room", ch)
	}
	again, created, err := AddRoom(s, "acme", "eng")
	if err != nil || created || again.ID != v.ID {
		t.Fatalf("again = %+v, %v, %v", again, created, err)
	}
	if _, _, err := AddRoom(s, "acme", "ops"); err != nil {
		t.Fatal(err)
	}
	if got := ListRooms(s, p); len(got) != 2 || got[0].Name != "eng" || got[1].Name != "ops" {
		t.Fatalf("ListRooms = %+v", got)
	}
	if _, _, err := AddRoom(s, "acme", "a b"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("bad name: %v", err)
	}
	if _, _, err := AddRoom(s, "nope", "x"); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
}

func TestRenameAndRemoveRoom(t *testing.T) {
	s, p := roomsFixture(t)
	v, _, err := AddRoom(s, "acme", "eng")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := AddRoom(s, "acme", "ops"); err != nil {
		t.Fatal(err)
	}
	if err := RenameRoom(s, "acme", "eng", "ops"); !errors.Is(err, ErrChannelExists) {
		t.Fatalf("rename onto a live room: %v", err)
	}
	if err := RenameRoom(s, "acme", "eng", "bad name"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("rename to a bad name: %v", err)
	}
	if err := RenameRoom(s, "acme", string(v.ID), "help"); err != nil {
		t.Fatalf("rename by id: %v", err)
	}
	if got := ListRooms(s, p); got[0].Name != "help" {
		t.Fatalf("rooms = %+v", got)
	}
	if err := RemoveRoom(s, "acme", "help"); err != nil {
		t.Fatalf("RemoveRoom: %v", err)
	}
	if got := ListRooms(s, p); len(got) != 1 {
		t.Fatalf("rooms after remove = %+v", got)
	}
	if err := RemoveRoom(s, "acme", "help"); !errors.Is(err, ErrChannelNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	// Another project's room (or a chat) is not this project's room.
	if err := s.CreateProject("beta"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRoom(s, "beta", "ops"); !errors.Is(err, ErrChannelNotFound) {
		t.Fatalf("another project's room: %v", err)
	}
}

// GET /admin/projects/{p}/rooms stays; the room's writes are store-level
// (TestAddRoom, TestRenameAndRemoveRoom) and gone as routes. A room shows
// only its name and id: it binds nothing.
func TestAdminRoomRoutes(t *testing.T) {
	h, store := newTestAdmin(t)
	mustCreateProject(t, store, "acme")
	v, _, err := AddRoom(store, "acme", "eng")
	if err != nil {
		t.Fatal(err)
	}
	var rooms []map[string]any
	getJSON(t, h, "/admin/projects/acme/rooms", &rooms)
	if len(rooms) != 1 || rooms[0]["name"] != "eng" || rooms[0]["id"] != string(v.ID) || len(rooms[0]) != 2 {
		t.Fatalf("rooms = %+v", rooms)
	}
	if rec := doReq(t, h, "GET", "/admin/projects/nope/rooms", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET unknown project = %d", rec.Code)
	}
}
