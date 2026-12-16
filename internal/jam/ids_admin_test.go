package jam

import (
	"net/http"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// TestAdminIDs: GET /admin/ids/{id} resolves a short id (in any case) or a
// full id to the full id and short id; a short id no thing has is 404.
// POST /admin/ids/short maps the asked-for ids that have short ids.
func TestAdminIDs(t *testing.T) {
	h, store := newTestAdmin(t)
	conn, err := store.CreateConnection(Connection{Kind: "discord", Name: "discord"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertAccount(Account{ConnectionID: conn.ID, ServiceUID: "123"})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"acc_aa0001", "ACC_AA0001", string(acc.ID)} {
		var v IDView
		getJSON(t, h, "/admin/ids/"+in, &v)
		if v != (IDView{ID: acc.ID, ShortID: "acc_aa0001"}) {
			t.Errorf("GET /admin/ids/%s = %+v", in, v)
		}
	}
	var named IDView
	getJSON(t, h, "/admin/ids/"+string(conn.ID), &named)
	if named != (IDView{ID: conn.ID}) {
		t.Errorf("a connection = %+v, want its full id only", named)
	}
	if rec := doReq(t, h, "GET", "/admin/ids/acc_aa0002", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown short id = %d, want 404", rec.Code)
	}

	rec := doJSON(t, h, "POST", "/admin/ids/short", ShortIDsBody{IDs: []ident.ID{acc.ID, conn.ID, ident.New(ident.Account)}})
	var got ShortIDsResult
	decodeJSON(t, rec, &got)
	if len(got.ShortIDs) != 1 || got.ShortIDs[acc.ID] != "acc_aa0001" {
		t.Errorf("POST /admin/ids/short = %d %+v", rec.Code, got)
	}
}
