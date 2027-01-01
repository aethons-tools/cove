package jam

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
	"github.com/aethons-tools/cove/internal/kittree/kittreetest"
)

// populated returns a MemStore with one entry in every config aggregate AND in
// the excluded state (an instance + an unread cursor), so a test can assert the
// export includes config and excludes state.
func populated(t *testing.T) *MemStore {
	t.Helper()
	s := NewMemStore()
	if err := s.PutRole(DefaultProject, Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddActor(Actor{ID: "spider-18", TokenHash: HashToken("tok"), Grants: []Grant{{Project: DefaultProject, Role: "guest"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PushKit("base", "image: x"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDestination(Destination{Name: "anthropic", Endpoints: []Endpoint{{Name: "anthropic", Route: "/v1", Upstream: "https://api"}}}); err != nil {
		t.Fatal(err)
	}
	if err := AddPerson(s, DefaultProject, Human{Name: "alice", Handle: "@alice"}); err != nil {
		t.Fatal(err)
	}
	// excluded state:
	if err := s.PutInstance(Instance{ActorID: "spider-18"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitChannelRead("usr_01j9q3aaaaaaaaaaaaaaaaaaaa", "chn_01j9q3aaaaaaaaaaaaaaaaaaaa", 7); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExportConfigIncludesConfigExcludesState(t *testing.T) {
	s := populated(t)
	snap := s.ExportConfig()

	if snap.Version != ConfigSnapshotVersion {
		t.Fatalf("Version = %d, want %d", snap.Version, ConfigSnapshotVersion)
	}
	if len(snap.Actors) != 1 || snap.Actors[0].ID != "spider-18" {
		t.Fatalf("actors = %+v", snap.Actors)
	}
	if snap.Actors[0].TokenHash != HashToken("tok") {
		t.Fatalf("token hash not exported: %q", snap.Actors[0].TokenHash)
	}
	def, _ := s.GetProject(DefaultProject)
	if _, ok := snap.Roles[string(def.ID)]["guest"]; !ok {
		t.Fatalf("roles = %+v", snap.Roles)
	}
	if len(snap.Kits) != 1 || len(snap.Kits[0].Trees) != 1 || len(snap.KitTrees) != 1 || len(snap.KitBlobs) != 1 {
		t.Fatalf("kits = %+v", snap.Kits)
	}
	if len(snap.Destinations) != 1 || len(snap.Projects) != 1 {
		t.Fatalf("dests=%+v projects=%+v", snap.Destinations, snap.Projects)
	}
	// ExportConfig has no field for instances or unread cursors — their absence
	// from the type is the exclusion guarantee; this test documents it.
}

func TestExportConfigIsDeepCopied(t *testing.T) {
	s := populated(t)
	snap := s.ExportConfig()
	// Mutating the snapshot must not reach the store.
	def, _ := s.GetProject(DefaultProject)
	snap.Roles[string(def.ID)]["guest"] = Role{Name: "hacked"}
	snap.Kits[0].Trees[1] = "tampered"
	for _, b := range snap.KitBlobs {
		b[0] = 'X'
	}
	if r, _ := s.GetRole(DefaultProject, "guest"); r.Name != "guest" {
		t.Fatalf("store role mutated via snapshot: %+v", r)
	}
	if cfg, _ := testKitYML(s, "base", 1); cfg != "image: x" {
		t.Fatalf("store kit mutated via snapshot: %q", cfg)
	}
}

func TestImportConfigRoundTripFidelity(t *testing.T) {
	src := populated(t)
	snap := src.ExportConfig()

	dst := NewMemStore()
	if err := dst.ImportConfig(snap); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}

	// Re-export and compare: config round-trips exactly.
	got := dst.ExportConfig()
	got.ExportedAt = snap.ExportedAt // timestamps differ; not part of fidelity
	if a, b := mustJSON(t, got), mustJSON(t, snap); !bytes.Equal(a, b) {
		t.Fatalf("round-trip mismatch:\n got=%s\nwant=%s", a, b)
	}

	// The restored token hash still resolves the actor.
	if a, ok := dst.Lookup(HashToken("tok")); !ok || a.ID != "spider-18" {
		t.Fatalf("Lookup after import = %+v, ok=%v", a, ok)
	}
}

func TestImportConfigRefusesWhenNotEmpty(t *testing.T) {
	snap := populated(t).ExportConfig()

	cases := map[string]func(*MemStore){
		"actors":       func(s *MemStore) { _ = s.AddActor(Actor{ID: "x", TokenHash: "hx"}) },
		"roles":        func(s *MemStore) { _ = s.PutRole(DefaultProject, Role{Name: "r"}) },
		"kits":         func(s *MemStore) { _, _ = s.PushKit("k", "cfg") },
		"destinations": func(s *MemStore) { _ = s.AddDestination(Destination{Name: "d"}) },
		"projects":     func(s *MemStore) { _ = AddPerson(s, DefaultProject, Human{Name: "h"}) },
		"jam_context":  func(s *MemStore) { _ = s.SetJamContext(sessionctx.Layer{Core: "J"}) },
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			dst := NewMemStore()
			seed(dst)
			err := dst.ImportConfig(snap)
			if !errors.Is(err, ErrConfigNotEmpty) {
				t.Fatalf("err = %v, want ErrConfigNotEmpty", err)
			}
			if !strings.Contains(err.Error(), name) {
				t.Fatalf("error should name %q: %v", name, err)
			}
		})
	}
}

func TestImportConfigRejectsBadVersion(t *testing.T) {
	dst := NewMemStore()
	if err := dst.ImportConfig(ConfigSnapshot{Version: 999}); !errors.Is(err, ErrUnsupportedConfigVersion) {
		t.Fatalf("err = %v, want ErrUnsupportedConfigVersion", err)
	}
}

func TestConfigSnapshotCarriesContext(t *testing.T) {
	src := NewMemStore()
	if err := src.PutRole("default", Role{Name: "dev", Scope: Scope{TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if err := SetRoleContext(src, "default", "dev", sessionctx.Layer{Core: "ROLE"}); err != nil {
		t.Fatal(err)
	}
	if err := src.SetProjectContext("default", sessionctx.Layer{Core: "PROJECT"}, []sessionctx.Resource{{Name: "r", Kind: "url", Ref: "https://x"}}); err != nil {
		t.Fatal(err)
	}
	if err := src.SetJamContext(sessionctx.Layer{Core: "JAM"}); err != nil {
		t.Fatal(err)
	}
	snap := src.ExportConfig()
	dst := NewMemStore()
	if err := dst.ImportConfig(snap); err != nil {
		t.Fatal(err)
	}
	r, _ := dst.GetRole("default", "dev")
	p, _ := dst.GetProject("default")
	if r.Context.Core != "ROLE" || p.Context.Core != "PROJECT" || len(p.Resources) != 1 || dst.GetJamContext().Core != "JAM" {
		t.Fatalf("round trip lost context: role=%q project=%q res=%d jam=%q", r.Context.Core, p.Context.Core, len(p.Resources), dst.GetJamContext().Core)
	}
	if err := NewMemStore().ImportConfig(ConfigSnapshot{Version: ConfigSnapshotVersion, JamContext: &sessionctx.Layer{Core: "J"}}); err != nil {
		t.Fatalf("a jam-context-only snapshot imports: %v", err)
	}
}

// A snapshot taken before COV-704 lists accept-sessions-from by name: import
// resolves them to ids, dropping a name no live project holds, an id no
// project has, the project itself and a repeat, so the admin UI never shows a name that grants nothing.
func TestImportConfigResolvesAcceptSessionsFrom(t *testing.T) {
	exec, gone := newProject("executive"), newProject("gone")
	gone.Status = StatusRemoved
	snap := ConfigSnapshot{Version: ConfigSnapshotVersion, Projects: []Project{
		exec, gone,
		{Name: "app", AcceptSessionsFrom: []string{" executive ", "ghost", "app", "*", string(exec.ID), string(gone.ID), "gone", "prj_00000000000000000000000000"}},
	}}
	st := NewMemStore()
	if err := st.ImportConfig(snap); err != nil {
		t.Fatal(err)
	}
	got := mustProject(t, st, "app").AcceptSessionsFrom
	if want := []string{string(exec.ID), "*", string(gone.ID)}; !slices.Equal(got, want) {
		t.Fatalf("stored = %q, want %q", got, want)
	}
	if snap.Projects[2].AcceptSessionsFrom[0] != " executive " {
		t.Fatal("import changed its input")
	}
}

// Import applies the same authoring rules as the admin API, so a hand-edited
// backup can't store context sessions would receive truncated or broken.
func TestImportConfigValidatesAuthoredContext(t *testing.T) {
	good := func() ConfigSnapshot {
		return ConfigSnapshot{Version: ConfigSnapshotVersion, Projects: []Project{{Name: DefaultProject}}}
	}
	for name, mut := range map[string]func(*ConfigSnapshot){
		"jam over budget": func(s *ConfigSnapshot) {
			s.JamContext = &sessionctx.Layer{Core: strings.Repeat("x", sessionctx.BudgetJam+1)}
		},
		"role bad leaf": func(s *ConfigSnapshot) {
			s.Roles = map[string]map[string]Role{DefaultProject: {"r": {Name: "r", Context: sessionctx.Layer{Leaves: []sessionctx.Leaf{{Name: "../x.md", ReadWhen: "w"}}}}}}
		},
		"project bad resource": func(s *ConfigSnapshot) {
			s.Projects[0].Resources = []sessionctx.Resource{{Name: "r", Kind: "wiki", Ref: "x"}}
		},
		"project reserved leaf": func(s *ConfigSnapshot) {
			s.Projects[0].Context = sessionctx.Layer{Core: "C", Leaves: []sessionctx.Leaf{{Name: sessionctx.ResourcesLeaf, ReadWhen: "w"}}}
			s.Projects[0].Resources = []sessionctx.Resource{{Name: "r", Kind: "url", Ref: "x"}}
		},
		"project core plus pointer over budget": func(s *ConfigSnapshot) {
			s.Projects[0].Context = sessionctx.Layer{Core: strings.Repeat("x", sessionctx.BudgetProject-5)}
			s.Projects[0].Resources = []sessionctx.Resource{{Name: "r", Kind: "url", Ref: "x"}}
		},
		"long destination note": func(s *ConfigSnapshot) {
			s.Destinations = []Destination{{Name: "d", Endpoints: []Endpoint{{Name: "d", Route: "/d/", Upstream: "https://d"}}, Note: strings.Repeat("n", MaxDestinationNote+1)}}
		},
		"destination custom without spec": func(s *ConfigSnapshot) {
			s.Destinations = []Destination{{Name: "d", Endpoints: []Endpoint{{Name: "d", Route: "/d/", Upstream: "https://d", Apply: ApplyCustom}}}}
		},
	} {
		s := good()
		mut(&s)
		if err := NewMemStore().ImportConfig(s); err == nil || !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: err = %v, want ErrInvalidConfig", name, err)
		}
	}
	if err := NewMemStore().ImportConfig(good()); err != nil {
		t.Fatalf("a valid snapshot must import: %v", err)
	}
}

// Backups carry destinations in both shapes: preset strings (pre-spec) and
// custom header specs; both survive export → JSON → import.
func TestConfigSnapshotDestinationHeaderSpecsRoundTrip(t *testing.T) {
	src := NewMemStore()
	for _, d := range []Destination{
		{Name: "git", Endpoints: []Endpoint{{Name: "git", Route: "/git/", Upstream: "https://github.com", IdentityIn: ApplyBasicPassword, Apply: ApplyBasicPassword}}},
		{Name: "gl", Endpoints: []Endpoint{{Name: "gl", Route: "/gl/", Upstream: "https://gl", IdentityIn: ApplyCustom, IdentityInSpec: &InboundSpec{Header: "Private-Token"}, Apply: ApplyCustom, ApplySpec: &OutboundSpec{Header: "Private-Token", Template: "{cred}"}}}},
	} {
		if err := src.AddDestination(d); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(src.ExportConfig())
	if err != nil {
		t.Fatal(err)
	}
	var snap ConfigSnapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	dst := NewMemStore()
	if err := dst.ImportConfig(snap); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dst.ListDestinations(), src.ListDestinations()) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", dst.ListDestinations(), src.ListDestinations())
	}
}

// A v4 snapshot naming a project by an id it doesn't carry is refused rather
// than leaving roles or grants pointing nowhere.
func TestImportRefusesUnknownProjectIDs(t *testing.T) {
	ghost := string(ident.New(ident.Project))
	for name, snap := range map[string]ConfigSnapshot{
		"role":  {Version: ConfigSnapshotVersion, Roles: map[string]map[string]Role{ghost: {"r": {Name: "r"}}}},
		"grant": {Version: ConfigSnapshotVersion, Actors: []Actor{{ID: "a", TokenHash: "h", Grants: []Grant{{Project: ghost, Role: "r"}}}}},
	} {
		if err := NewMemStore().ImportConfig(snap); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: %v, want ErrInvalidConfig", name, err)
		}
	}
}

// Kit provenance (per-version Meta and the tracked Source) survives export and
// import, and neither direction aliases the store's maps and pointers.
func TestConfigSnapshotKitProvenanceRoundTrip(t *testing.T) {
	src := NewMemStore()
	at := time.Unix(100, 0).UTC()
	vsrc := &KitSource{Repo: "https://github.com/acme/kits", Dir: "web", Ref: "main", Commit: "c1"}
	tr, blobs := kittreetest.Tree(t, "kit.yml", "kind: studio\n")
	if _, err := src.PushKitVersion("web", tr.Hash(), KitObjects{Trees: []kittree.Tree{tr}, Blobs: blobs}, KitVersionMeta{PushedAt: at, Source: vsrc}, nil); err != nil {
		t.Fatal(err)
	}
	if err := src.SetKitSource("web", &KitSource{Repo: vsrc.Repo, Dir: "web", Ref: "main", Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	snap := src.ExportConfig()
	snap.Kits[0].Meta[1].Source.Commit = "tampered"
	snap.Kits[0].Source.Commit = "tampered"
	if k, _ := src.GetKit("web"); k.Meta[1].Source.Commit != "c1" || k.Source.Commit != "c1" {
		t.Fatalf("export aliases the store: %+v", k)
	}
	snap = src.ExportConfig()
	dst := NewMemStore()
	if err := dst.ImportConfig(snap); err != nil {
		t.Fatal(err)
	}
	snap.Kits[0].Meta[1].Source.Commit = "tampered"
	snap.Kits[0].Source.Commit = "tampered"
	want, _ := src.GetKit("web")
	if got, _ := dst.GetKit("web"); !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip (or import aliasing):\n got %+v\nwant %+v", got, want)
	}
}

// The tracked config source is per-Jam state, like the marks: not exported.
func TestConfigSourceNotInExport(t *testing.T) {
	st := NewMemStore()
	if err := st.SetConfigSource(&ConfigSource{Repo: "https://github.com/acme/jam", Ref: "main", Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(st.ExportConfig())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "acme/jam") {
		t.Fatalf("export carries the tracked source: %s", b)
	}
}

func TestImportRefusesKitWithoutTree(t *testing.T) {
	snap := ConfigSnapshot{Version: ConfigSnapshotVersion, Kits: []Kit{{Name: "a", Current: 1, Trees: map[int]string{1: strings.Repeat("0", 64)}}}}
	if err := NewMemStore().ImportConfig(snap); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("err = %v, want ErrInvalidConfig", err)
	}
}

func TestImportVersion4KitTextKept(t *testing.T) {
	snap := ConfigSnapshot{Version: 4, Kits: []Kit{{Name: "a", Current: 1, Versions: map[int]string{1: "kind: studio\n"}}}}
	st := NewMemStore()
	if err := st.ImportConfig(snap); err != nil {
		t.Fatal(err)
	}
	k, ok := st.GetKit("a")
	if !ok || k.Versions[1] != "kind: studio\n" || len(k.Trees) != 0 {
		t.Fatalf("kit = %+v %v", k, ok)
	}
}

// A role whose map key isn't its Name is refused before anything is written:
// the cache would key it by one name and Postgres store the other.
func TestImportRefusesMismatchedRoleKey(t *testing.T) {
	snap := populated(t).ExportConfig()
	for _, rs := range snap.Roles {
		rs["visitor"] = rs["guest"]
		delete(rs, "guest")
	}
	dst := NewMemStore()
	err := dst.ImportConfig(snap)
	if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "visitor") {
		t.Fatalf("err = %v, want ErrInvalidConfig naming the role", err)
	}
	if names := nonEmptyConfigAggregates(dst.memState); len(names) > 0 {
		t.Fatalf("refused import wrote %v", names)
	}
}
