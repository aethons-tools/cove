package adminui_test

import (
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam/adminui"
)

// assistantBody is the haiku assistant's write body; edit changes it.
func assistantBody(edit func(*adminui.AssistantSpecFields)) adminui.AssistantSpecFields {
	b := adminui.AssistantSpecFields{Name: "haiku", ModelID: "claude-haiku-4-5-20251001", Principal: "anthropic", Provider: "anthropic",
		Triage: true, Focus: true, Note: "small model"}
	if edit != nil {
		edit(&b)
	}
	return b
}

func TestAssistantSpecsAPI(t *testing.T) {
	e := editOn(t, editSetup{opts: []adminui.Option{adminui.WithCredentialNames("anthropic", "vertex-sa")}})
	h := e.H
	var c adminui.Created
	if rec := apiDo(t, h, "POST", "/app/admin/api/assistant-specs", assistantBody(nil), &c); rec.Code != 201 || c.Path != "config/assistant-specs/haiku" {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if a, ok := e.Store().GetAssistantSpec("haiku"); !ok || a.Model.ID != "claude-haiku-4-5-20251001" || !a.Duties.Focus || a.Duties.Links {
		t.Fatalf("branch spec = %+v %v", a, ok)
	}
	rec := apiDo(t, h, "POST", "/app/admin/api/assistant-specs", assistantBody(nil), nil)
	wantErr(t, rec, 409, "conflict")
	// The one validator refuses, saying why; nothing is saved.
	rec = apiDo(t, h, "POST", "/app/admin/api/assistant-specs", assistantBody(func(b *adminui.AssistantSpecFields) {
		b.Name, b.Triage, b.Focus = "idle", false, false
	}), nil)
	wantErr(t, rec, 400, "bad_request")
	if !strings.Contains(rec.Body.String(), "at least one of triage, focus or links") {
		t.Errorf("no-duty refusal = %s", rec.Body)
	}
	if _, ok := e.Store().GetAssistantSpec("idle"); ok {
		t.Error("a refused spec was saved")
	}
	rec = apiDo(t, h, "POST", "/app/admin/api/assistant-specs/haiku", assistantBody(func(b *adminui.AssistantSpecFields) { b.TriageTimeout = "30s" }), nil)
	wantErr(t, rec, 400, "bad_request")
	rec = apiDo(t, h, "POST", "/app/admin/api/assistant-specs/haiku", assistantBody(func(b *adminui.AssistantSpecFields) { b.ProviderEnv = "sk-ant-SECRETXYZ==" }), nil)
	wantErr(t, rec, 400, "bad_request")
	if strings.Contains(rec.Body.String(), "SECRETXYZ") {
		t.Errorf("the pasted value was echoed: %s", rec.Body)
	}

	var d adminui.AssistantSpecDetail
	apiDo(t, h, "POST", "/app/admin/api/assistant-specs/haiku", assistantBody(func(b *adminui.AssistantSpecFields) {
		b.Provider, b.Principal, b.ProviderEnv, b.Links, b.LinksTimeout = "vertex", "vertex-sa", "CLOUD_ML_REGION=us-east5", true, "2s"
	}), &d)
	if strings.Join(d.Duties, ",") != "triage,focus,links" || strings.Join(d.ProviderEnvKeys, ",") != "CLOUD_ML_REGION" || d.Fields.LinksTimeout != "2s" ||
		d.Fields.Provider != "vertex" || strings.Join(d.Choices.Principals, ",") != "anthropic,vertex-sa" {
		t.Errorf("edited = %+v", d)
	}

	// A model-spec names it through its form's assistant field; the list and
	// the page show which, and the delete is refused while it does.
	if rec := apiDo(t, h, "POST", "/app/admin/api/model-specs", specBody(map[string]string{"assistant": "haiku"}), nil); rec.Code != 201 {
		t.Fatalf("model-spec create = %d %s", rec.Code, rec.Body)
	}
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/model-specs", specBody(map[string]string{"name": "other", "assistant": "nope"}), nil), 400, "bad_request")
	var sd adminui.SpecDetail
	apiDo(t, h, "GET", "/app/admin/api/model-specs/fast", nil, &sd)
	if sd.Fields.Assistant != "haiku" || strings.Join(sd.Choices.Assistants, ",") != "haiku" {
		t.Errorf("model-spec assistant = %q choices %v", sd.Fields.Assistant, sd.Choices.Assistants)
	}
	var specs adminui.SpecsResponse
	apiDo(t, h, "GET", "/app/admin/api/model-specs", nil, &specs)
	if len(specs.Specs) != 1 || specs.Specs[0].Assistant != "haiku" {
		t.Errorf("model-spec rows = %+v", specs.Specs)
	}
	var list adminui.AssistantSpecsResponse
	apiDo(t, h, "GET", "/app/admin/api/assistant-specs", nil, &list)
	if len(list.Specs) != 1 || strings.Join(list.Specs[0].UsedBy, ",") != "fast" || list.Specs[0].Provider != "vertex" || len(list.Specs[0].Duties) != 3 ||
		!list.New.Triage || list.New.Provider != "anthropic" {
		t.Errorf("list = %+v", list)
	}
	rec = apiDo(t, h, "DELETE", "/app/admin/api/assistant-specs/haiku", nil, nil)
	wantErr(t, rec, 409, "conflict")
	if !strings.Contains(rec.Body.String(), "fast") {
		t.Errorf("in-use refusal doesn't name the model-spec: %s", rec.Body)
	}
	// None turns it off; then the delete goes through.
	apiDo(t, h, "POST", "/app/admin/api/model-specs/fast", specBody(map[string]string{"assistant": ""}), nil)
	if rec := apiDo(t, h, "DELETE", "/app/admin/api/assistant-specs/haiku", nil, nil); rec.Code != 204 {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	wantErr(t, apiDo(t, h, "GET", "/app/admin/api/assistant-specs/haiku", nil, nil), 404, "not_found")
	wantErr(t, apiDo(t, h, "DELETE", "/app/admin/api/assistant-specs/haiku", nil, nil), 404, "not_found")
}

// Off a branch, assistant specs are read-only like every config object.
func TestAssistantSpecsLiveWriteRefused(t *testing.T) {
	h, live, _, _ := branchUI(t)
	rec := apiDo(t, h, "POST", "/app/admin/api/assistant-specs", assistantBody(nil), nil)
	wantErr(t, rec, 409, "conflict")
	if !strings.Contains(rec.Body.String(), "open a branch") {
		t.Fatalf("message %s", rec.Body)
	}
	if _, ok := live.GetAssistantSpec("haiku"); ok {
		t.Fatal("haiku written live")
	}
}
