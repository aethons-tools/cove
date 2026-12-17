package adminui_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
)

func suggestions(t *testing.T, h http.Handler, query string) []string {
	t.Helper()
	rec := get(t, h, "/app/admin/suggest?"+query)
	if rec.Code != http.StatusOK {
		t.Fatalf("suggest %s = %d", query, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("suggest Content-Type = %q", ct)
	}
	var out []string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("suggest %s: %v", query, err)
	}
	return out
}

func suggestFixture(t *testing.T) http.Handler {
	t.Helper()
	store := seedProjects(t) // acme (dev, ops; alice; eng), beta, default (solo)
	if err := store.AddDestination(jam.Destination{Name: "git", Endpoints: []jam.Endpoint{{Name: "git", Route: "/git/", Upstream: "https://github.com"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := jam.PushStudioKit(store, "web", "kind: studio\n"); err != nil {
		t.Fatal(err)
	}
	return adminui.Handler(store, testLogger(), nil, nil, anyCred, nil,
		adminui.WithCredentialNames("gh-pat", "anth-key"))
}

func TestSuggestKinds(t *testing.T) {
	h := suggestFixture(t)
	for query, want := range map[string][]string{
		"kind=projects":                  {"acme", "beta", "default"},
		"kind=roles&project=acme":        {"dev", "ops"},
		"kind=roles&project=":            {"solo"}, // blank = default
		"kind=kits":                      {"web"},
		"kind=destinations":              {"git"},
		"kind=credentials":               {"anth-key", "gh-pat"},
		"kind=targets&project=acme":      {"channel:*", "channel:eng", "user:*", "user:alice"},
		"kind=tier-targets&project=acme": {"user:alice"},
		"kind=services":                  {"discord"},
	} {
		if got := suggestions(t, h, query); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
	// legacy-participants: the legacy log's kind:ref forms — every roster
	// human and room, and the live sessions' actors.
	got := suggestions(t, h, "kind=legacy-participants")
	for _, want := range []string{"user:alice", "channel:eng", "actor:studio-acme", "actor:studio-solo"} {
		if !slices.Contains(got, want) {
			t.Errorf("legacy-participants missing %q: %v", want, got)
		}
	}
	// participants, the channel log's, offer none of them.
	got = suggestions(t, h, "kind=participants")
	for _, legacy := range []string{"user:alice", "channel:eng", "actor:studio-acme"} {
		if slices.Contains(got, legacy) {
			t.Errorf("participants offer the legacy %q: %v", legacy, got)
		}
	}
}

func TestSuggestUnknownKindAndEmpty(t *testing.T) {
	h := suggestFixture(t)
	if rec := get(t, h, "/app/admin/suggest?kind=bogus"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown kind = %d, want 400", rec.Code)
	}
	if got := suggestions(t, h, "kind=roles&project=nope"); got == nil || len(got) != 0 {
		t.Errorf("unknown project roles = %v, want []", got)
	}
	// no credential names configured → an empty list, not an error
	plain := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil)
	if got := suggestions(t, plain, "kind=credentials"); len(got) != 0 {
		t.Errorf("credentials without names = %v", got)
	}
}

// The Participant type-ahead offers names and short ids, never a full id: a
// person's name, sessions' labels, live and ended, and short ids, accounts'
// handles, and accounts' and channels' short ids.
func TestSuggestParticipantsNamesAndShortIDs(t *testing.T) {
	ctx := t.Context()
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(store, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	acme, _ := store.GetProject("acme")
	eng, err := store.CreateChannel(jam.Channel{ProjectID: acme.ID, Kind: jam.SourceRoom, Key: "eng", Label: "eng"})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := store.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertAccount(jam.Account{ConnectionID: conn.ID, ServiceUID: "u-1", Handle: "bob-lin", Status: jam.StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	for id, label := range map[string]string{"ses-live": "j.coder", "ses-old": "j.reviewer"} {
		if err := store.PutInstance(jam.Instance{ActorID: id, Name: label, Project: "acme", Phase: jam.PhaseLive}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndInstance("ses-old"); err != nil {
		t.Fatal(err)
	}
	want := []string{"alice", "j.coder", "j.reviewer", "bob-lin"}
	for _, id := range []string{"ses-live", "ses-old", string(acc.ID), string(eng.ID)} {
		s, err := store.ShortID(ctx, ident.ID(id))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, s)
	}
	got := suggestions(t, adminui.Handler(store, testLogger(), nil, nil, anyCred, nil), "kind=participants")
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("participants missing %q: %v", w, got)
		}
	}
	for _, full := range []string{string(eng.ID), string(acc.ID), "ses-live", "actor:ses-live"} {
		if slices.Contains(got, full) {
			t.Errorf("participants offer the full id %q: %v", full, got)
		}
	}
}
