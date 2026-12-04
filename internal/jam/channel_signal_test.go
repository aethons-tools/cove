package jam

import "testing"

func TestChannelSignal(t *testing.T) {
	st := NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	acme, _ := st.GetProject("acme")
	work, err := st.CreateChannel(Channel{ProjectID: acme.ID, Kind: SourceWork, Key: "con_1/ACME-9", Label: "ACME-9"})
	if err != nil {
		t.Fatal(err)
	}
	room, err := st.CreateChannel(Channel{ProjectID: acme.ID, Kind: SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	describe := ChannelSignal(st)
	if k, u := describe(work.ID); k != "work" || u != "ACME-9" {
		t.Errorf("work log = %q %q", k, u)
	}
	if k, u := describe(room.ID); k != "room" || u != "" {
		t.Errorf("room = %q %q", k, u)
	}
	if k, u := describe("chn_none"); k != "" || u != "" {
		t.Errorf("unknown = %q %q", k, u)
	}
}
