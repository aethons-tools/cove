package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
)

// workJam is a fake Jam serving /squawks/work through userui.SessionWork for
// session j.dev of project acme (key-prefix ACME), whose units hold ACME-1;
// project ops holds OPS-1.
func workJam(t *testing.T) func(string) string {
	t.Helper()
	ctx := context.Background()
	st := jam.NewMemStore()
	for name, prefix := range map[string]string{"acme": "ACME", "ops": "OPS"} {
		if err := st.CreateProject(name); err != nil {
			t.Fatal(err)
		}
		if err := st.SetProjectWork(name, jam.ProjectWork{KeyPrefix: prefix}); err != nil {
			t.Fatal(err)
		}
	}
	acme, _ := st.GetProject("acme")
	ops, _ := st.GetProject("ops")
	units := jam.NewMemUnitStore(nil, nil)
	units.KeyPrefixes(jam.ProjectKeyPrefixes(st))
	units.CheckOwners(jam.ProjectUnitOwners(st))
	for _, p := range []jam.Project{acme, ops} {
		if _, err := units.Create(ctx, p.ID, jam.UnitFields{Title: "First of " + p.Name}, "user:ann"); err != nil {
			t.Fatal(err)
		}
	}
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(st, func(ident.ID) (ident.ID, bool) { return "", false }, lg, nil, nil)
	ic.SetUnits(units)
	inst := jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "dev", Name: "j.dev"}
	work := userui.SessionWork(userui.Deps{Store: st, Intercom: ic, Units: units}, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/work")
		if !ok {
			http.NotFound(w, r)
			return
		}
		work.ServeWork(w, r, inst, acme, rest)
	}))
	t.Cleanup(srv.Close)
	vars := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	return func(k string) string { return vars[k] }
}

// unitOf decodes a tool's answer as a unit.
func unitOf(t *testing.T, text string) userui.WorkUnit {
	t.Helper()
	var u userui.WorkUnit
	if err := json.Unmarshal([]byte(text), &u); err != nil {
		t.Fatalf("answer %q: %v", text, err)
	}
	return u
}

func TestWorkTools(t *testing.T) {
	sess := connectMCP(t, workJam(t))
	call := func(tool string, args map[string]any) string {
		t.Helper()
		text, isErr := toolText(t, sess, tool, args)
		if isErr {
			t.Fatalf("%s: %s", tool, text)
		}
		return text
	}
	created := unitOf(t, call("item_create", map[string]any{"title": "Second", "parent": "ACME-1", "labels": []string{"idea"}, "pages": []string{"p1"}, "lane": "attended"}))
	if created.Key != "ACME-2" || created.Title != "Second" || created.Seq != 1 || len(created.Pages) != 1 || created.Pages[0].ID != "p1" {
		t.Fatalf("item_create = %+v, want ACME-2 at seq 1", created)
	}
	edited := unitOf(t, call("item_edit", map[string]any{"key": "ACME-2", "fields": map[string]any{"title": "Second!", "add_labels": []string{"ui"}, "add_pages": []string{"p2"}, "remove_pages": []string{"p1"}}, "seq": 1, "id": "e1"}))
	if edited.Title != "Second!" || edited.Seq != 2 || len(edited.Pages) != 1 || edited.Pages[0].ID != "p2" {
		t.Errorf("item_edit = %+v, want Second! at seq 2", edited)
	}
	moved := unitOf(t, call("item_move", map[string]any{"key": "ACME-2", "status": "todo", "note": "ready", "id": "m1"}))
	if moved.Status != "todo" || moved.Log == "" {
		t.Errorf("item_move = %+v, want todo, with the note's log", moved)
	}
	// A retry with its id appends nothing more.
	if again := unitOf(t, call("item_move", map[string]any{"key": "ACME-2", "status": "todo", "note": "ready", "id": "m1"})); again.Seq != 3 {
		t.Errorf("item_move retried = %+v, want seq 3", again)
	}
	if read := unitOf(t, call("item_read", map[string]any{"key": "ACME-2"})); read.Status != "todo" || read.Seq != 3 {
		t.Errorf("item_read = %+v", read)
	}
	var list userui.WorkList
	if err := json.Unmarshal([]byte(call("item_list", map[string]any{"parent": "ACME-1", "label": "ui"})), &list); err != nil ||
		len(list.Items) != 1 || list.Items[0].Key != "ACME-2" || list.Items[0].Parent != "ACME-1" || list.Items[0].Lane != "attended" {
		t.Errorf("item_list = %+v (%v), want ACME-2", list, err)
	}
	if err := json.Unmarshal([]byte(call("item_list", map[string]any{"page": "p2"})), &list); err != nil ||
		len(list.Items) != 1 || list.Items[0].Key != "ACME-2" || len(list.Items[0].Pages) != 1 || list.Items[0].Pages[0] != "p2" {
		t.Errorf("item_list page p2 = %+v (%v), want ACME-2 with its pages", list, err)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		says string
	}{
		{"item_edit", map[string]any{"key": "ACME-2", "fields": map[string]any{"title": "Late"}, "seq": 1}, "item_edit refused (409)"},
		{"item_edit", map[string]any{"key": "ACME-2", "fields": map[string]any{"priority": 9}}, "item_edit refused (422): unit ACME-2: priority 9"},
		{"item_create", map[string]any{"title": "x", "owner": "user:nobody"}, "item_create refused (422)"},
		{"item_move", map[string]any{"key": "ACME-2", "status": "shipped"}, "item_move refused (422)"},
		{"item_read", map[string]any{"key": "OPS-1"}, "item_read refused (404)"},
		{"item_read", map[string]any{"key": "two words"}, "is not a unit's key"},
	} {
		if text, isErr := toolText(t, sess, c.tool, c.args); !isErr || !strings.Contains(text, c.says) {
			t.Errorf("%s %v = %q (error %v), want an error saying %q", c.tool, c.args, text, isErr, c.says)
		}
	}
}
