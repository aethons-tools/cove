package jam

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

func TestParseUserFileStrict(t *testing.T) {
	f, err := ParseUserFile("users/bob.yml", "bob", []byte("kind: user\nversion: 1\nlogins: [bob@acme]\n"))
	if err != nil || f.Name != "bob" || len(f.Logins) != 1 {
		t.Fatalf("f=%+v err=%v", f, err)
	}
	for in, want := range map[string]string{
		"kind: user\nversion: 1\noidc: [x]\n":      `users/bob.yml: unknown field "oidc"`,
		"kind: role\nversion: 1\n":                 "users/bob.yml: kind must be user",
		"kind: user\nversion: 2\n":                 "users/bob.yml: version must be 1",
		"kind: user\nversion: 1\nname: alice\n":    `users/bob.yml: name "alice" does not match the file name "bob"`,
		"kind: user\nversion: 1\nlogins: {a: b}\n": "users/bob.yml: line 3: a value has the wrong type",
		"": "users/bob.yml: empty file",
	} {
		if _, err := ParseUserFile("users/bob.yml", "bob", []byte(in)); err == nil || err.Error() != want {
			t.Errorf("%q: err=%v, want %q", in, err, want)
		}
	}
}

func TestTypeErrorNeverEchoesValue(t *testing.T) {
	_, err := ParseConnectionFile("connections/acme.yml", "acme", []byte("kind: connection\nversion: 1\nservice: [sk-secret-value]\n"))
	if err == nil || strings.Contains(err.Error(), "sk-secret-value") {
		t.Fatalf("err = %v", err)
	}
}

func TestModelSpecFileHarnessVersion(t *testing.T) {
	f, err := ParseModelSpecFile("model-specs/default.yml", "default", []byte(
		"kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.3\nprincipal: {credential: anthropic}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ms := f.spec(); ms.Name != "default" || ms.Version != "2.1.3" || ms.Principal.Credential != "anthropic" {
		t.Fatalf("spec = %+v", ms)
	}
	if got := string(newConfigObject(f).Files["model-specs/default.yml"]); !strings.Contains(got, "harness-version: 2.1.3\n") {
		t.Fatalf("render:\n%s", got)
	}
}

func TestRoleFileRoundTrip(t *testing.T) {
	in := "kind: role\nversion: 1\nscope:\n  destinations: [anthropic]\n  ttl: 90m\n  egress: [GitHub.com]\n" +
		"kit: web-dev\nallocation:\n  max-personal: 2\n  idle-after: 4h\n  standing: [{name: lead, prompt: run it}]\n" +
		"turn-end: {idle-timeout: 30m, on-idle: wake}\ncollaborate: {ssh: members}\n" +
		"context:\n  core: be brief\n  leaves: [{name: a.md, read-when: always, body: x}]\n"
	f, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.role()
	if err != nil {
		t.Fatal(err)
	}
	if r.Scope.TTL != 90*time.Minute || r.Scope.Egress == nil || r.Scope.Egress.Domains[0] != "github.com" ||
		r.Allocation.IdleAfter != 4*time.Hour || r.Allocation.Standing[0].Name != "lead" || r.Context.Core != "be brief" {
		t.Fatalf("role = %+v", r)
	}
	back := roleFileOf("app", "ic", r, func(ident.ID) (string, bool) { return "", false })
	if a, b := newConfigObject(f).Canon, newConfigObject(back).Canon; string(a) != string(b) {
		t.Fatalf("canon differs:\n%s\n---\n%s", a, b)
	}
	if !strings.Contains(string(newConfigObject(back).Canon), "ttl: 1h30m\n") {
		t.Fatalf("duration not canonical:\n%s", newConfigObject(back).Canon)
	}
	if _, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte("kind: role\nversion: 1\nallocation: {max-personal: -1}\n")); err == nil ||
		err.Error() != "projects/app/roles/ic.yml: allocation.max-personal must be >= 0" {
		t.Fatalf("negative: %v", err)
	}
}

func TestRoleFilePlacement(t *testing.T) {
	const head = "kind: role\nversion: 1\n"
	parse := func(body string) (RoleFile, Role, error) {
		t.Helper()
		f, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte(head+body))
		if err != nil {
			return f, Role{}, err
		}
		r, err := f.role()
		return f, r, err
	}
	render := func(f RoleFile) string { return string(f.configFiles()["projects/app/roles/ic.yml"]) }

	// The list keeps its order; the strategy is kept as written.
	f, r, err := parse("placement: {strategy: spread, managers: [mac-b, mac-a]}\n")
	if err != nil {
		t.Fatal(err)
	}
	if r.Placement.Strategy != PlacementSpread || !slices.Equal(r.Placement.Managers, []string{"mac-b", "mac-a"}) {
		t.Fatalf("placement = %+v", r.Placement)
	}
	if got := render(f); !strings.Contains(got, "placement:\n  strategy: spread\n  managers:\n    - mac-b\n    - mac-a\n") {
		t.Fatalf("render:\n%s", got)
	}

	// Names are trimmed, as the admin UI's placement edit trims them.
	_, r, err = parse("placement: {managers: [\" mac-b \", \"\\tmac-a\"]}\n")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Placement.Managers, []string{"mac-b", "mac-a"}) {
		t.Fatalf("placement = %+v", r.Placement)
	}

	// strategy defaults to ordered, which the canonical file leaves out.
	f, r, err = parse("placement: {strategy: ordered, managers: [mac-a]}\n")
	if err != nil {
		t.Fatal(err)
	}
	if r.Placement.Strategy != "" || r.Placement.StrategyName() != PlacementOrdered {
		t.Fatalf("placement = %+v", r.Placement)
	}
	if got := render(f); strings.Contains(got, "strategy") || !strings.Contains(got, "placement:\n  managers:\n    - mac-a\n") {
		t.Fatalf("render:\n%s", got)
	}

	// Unset (or only the default strategy) leaves placement out entirely.
	for _, body := range []string{"", "placement: {}\n", "placement: {strategy: ordered, managers: []}\n"} {
		f, r, err = parse(body)
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}
		if r.Placement.Strategy != "" || r.Placement.Managers != nil || strings.Contains(render(f), "placement") {
			t.Fatalf("%q: placement = %+v, render:\n%s", body, r.Placement, render(f))
		}
	}

	// An unknown strategy, an empty name and a name listed twice are refused.
	for body, want := range map[string]string{
		"placement: {strategy: random}\n":              `projects/app/roles/ic.yml: placement strategy "random": want ordered, spread or roomiest`,
		"placement: {managers: [mac-a, \"\"]}\n":       "projects/app/roles/ic.yml: placement managers: a manager needs a name",
		"placement: {managers: [mac-a, mac-a]}\n":      "projects/app/roles/ic.yml: placement managers: mac-a is listed twice",
		"placement: {managers: [mac-a, \" \"]}\n":      "projects/app/roles/ic.yml: placement managers: a manager needs a name",
		"placement: {managers: [mac-a, \" mac-a\"]}\n": "projects/app/roles/ic.yml: placement managers: mac-a is listed twice",
	} {
		if _, _, err := parse(body); err == nil || err.Error() != want {
			t.Errorf("%q: err = %v, want %s", body, err, want)
		}
	}
}

func TestRoleFileAddressingByName(t *testing.T) {
	r := Role{Name: "ic", Scope: Scope{Addressing: []string{"user:usr_01hx0000000000000000000000", "channel:*"}}}
	f := roleFileOf("app", "ic", r, func(id ident.ID) (string, bool) { return "bob", id == "usr_01hx0000000000000000000000" })
	if f.Scope.Addressing[0] != "user:bob" || f.Scope.Addressing[1] != "channel:*" {
		t.Fatalf("addressing = %v", f.Scope.Addressing)
	}
}

func TestContextMarkdown(t *testing.T) {
	l, err := ParseContextMarkdown("context.md", []byte("---\r\nleaves:\r\n  - {name: a.md, read-when: always, body: hi}\r\n---\r\nBe kind.\r\n\r\n"))
	if err != nil || l.Core != "Be kind." || len(l.Leaves) != 1 || l.Leaves[0].ReadWhen != "always" {
		t.Fatalf("l=%+v err=%v", l, err)
	}
	if got := string(RenderContextMarkdown(sessionctx.Layer{Core: "Be kind."})); got != "Be kind.\n" {
		t.Fatalf("plain render %q", got)
	}
	again, _ := ParseContextMarkdown("context.md", RenderContextMarkdown(l))
	if again.Core != l.Core || len(again.Leaves) != 1 {
		t.Fatalf("round trip %+v", again)
	}
	// A core that opens with a markdown rule gets empty front matter, so it
	// is not read back as front matter.
	for _, core := range []string{"---\nBelow the rule.", "---", "---\nleaves: x\n---\nhi", "----\nx"} {
		out := RenderContextMarkdown(sessionctx.Layer{Core: core})
		back, err := ParseContextMarkdown("context.md", out)
		if err != nil || back.Core != core || len(back.Leaves) != 0 {
			t.Fatalf("core %q rendered %q: back %+v err %v", core, out, back, err)
		}
	}
	for in, want := range map[string]string{
		"---\nleaves: []\nBe kind.\n":   "context.md: front matter is not closed with ---",
		"---\ncore: x\n---\nBe kind.\n": `context.md: unknown field "core"`,
	} {
		if _, err := ParseContextMarkdown("context.md", []byte(in)); err == nil || err.Error() != want {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestProjectFileNormalize(t *testing.T) {
	f, err := ParseProjectFile("projects/app/project.yml", "app", []byte("kind: project\nversion: 1\n"+
		"escalation: [{targets: [user:bob], timeout: 60m}]\n"+
		"members: [{user: zed}, {user: bob}]\n"+
		"rooms: [{key: ops, label: ops}, {key: alpha}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Members[0].User != "bob" || f.Rooms[0].Key != "alpha" || f.Rooms[1].Label != "" || f.Escalation[0].Timeout != "1h" {
		t.Fatalf("not normalized: %+v", f)
	}
}

// The keys only Discord used still parse, so the plan can refuse each by
// name; a null value counts.
func TestProjectFileDiscordKeys(t *testing.T) {
	f, err := ParseProjectFile("projects/app/project.yml", "app", []byte("kind: project\nversion: 1\nchat-service: acme\n"+
		"members: [{user: bob, delivery: [{service: discord, address: \"123\"}]}]\n"+
		"rooms: [{key: ops, bindings: [{connection: acme, ref: ACME-1}]}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !f.ChatService.Present || !f.Members[0].Delivery.Present || !f.Rooms[0].Bindings.Present {
		t.Fatalf("keys not seen: %+v", f)
	}
	f, err = ParseProjectFile("projects/app/project.yml", "app", []byte("kind: project\nversion: 1\nchat-service:\n"+
		"members: [{user: zed}, {user: bob, delivery: null}]\nrooms:\n  - key: zz\n    bindings:\n  - key: aa\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Sorted: bob before zed, aa before zz.
	if !f.ChatService.Present || !f.Members[0].Delivery.Present || f.Members[1].Delivery.Present ||
		f.Rooms[0].Bindings.Present || !f.Rooms[1].Bindings.Present {
		t.Fatalf("null keys not seen: %+v", f)
	}
}

func TestProjectFileAcceptSessionsFrom(t *testing.T) {
	parse := func(list string) (ProjectFile, error) {
		return ParseProjectFile("projects/app/project.yml", "app", []byte("kind: project\nversion: 1\naccept-sessions-from: "+list+"\n"))
	}
	f, err := parse(`[" executive", "*"]`)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.AcceptSessionsFrom, []string{"executive", "*"}) {
		t.Fatalf("accept-sessions-from = %q", f.AcceptSessionsFrom)
	}
	if f, err := parse("[]"); err != nil || f.AcceptSessionsFrom != nil {
		t.Fatalf("empty list = %q, %v; want nil", f.AcceptSessionsFrom, err)
	}
	for _, bad := range []string{`[""]`, "[a/b]", "[x, x]"} {
		if _, err := parse(bad); err == nil {
			t.Errorf("accept-sessions-from: %s parsed", bad)
		}
	}
}

func TestFormatConfigDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "", 30 * time.Second: "30s", 90 * time.Second: "1m30s",
		5 * time.Minute: "5m", time.Hour: "1h", 90 * time.Minute: "1h30m", time.Hour + 5*time.Second: "1h0m5s"} {
		if got := formatConfigDuration(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

func TestConfigKeyPaths(t *testing.T) {
	for k, want := range map[ConfigKey]string{
		{ConfigKindDestination, "gh"}: "destinations/gh.yml", {ConfigKindModelSpec, "m"}: "model-specs/m.yml",
		{ConfigKindUser, "bob"}: "users/bob.yml", {ConfigKindConnection, "acme"}: "connections/acme.yml",
		{ConfigKindKit, "web"}: "kits/web/kit.yml", {ConfigKindProject, "app"}: "projects/app/project.yml",
		{ConfigKindRole, "app/ic"}: "projects/app/roles/ic.yml", {ConfigKindJamContext, "jam"}: "context.md",
	} {
		if k.Path() != want {
			t.Errorf("%v: %s", k, k.Path())
		}
	}
}
func TestRoleFileKey(t *testing.T) {
	f, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte("kind: role\nversion: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if k := newConfigObject(f).Key; k != (ConfigKey{ConfigKindRole, "app/ic"}) {
		t.Fatalf("key = %v", k)
	}
}

func TestDestinationFileRender(t *testing.T) {
	f, err := ParseDestinationFile("destinations/gh.yml", "gh", []byte("kind: destination\nversion: 1\nroute: /gh\nupstream: https://github.com\n"))
	if err != nil || f.Destination.Name != "gh" {
		t.Fatalf("f=%+v err=%v", f, err)
	}
	o := newConfigObject(f)
	got := string(o.Files["destinations/gh.yml"])
	if !strings.HasPrefix(got, "kind: destination\nversion: 1\n") || strings.Contains(got, "\nname:") {
		t.Fatalf("render:\n%s", got)
	}
	if o.Digest() == "" || o.Key.Path() != "destinations/gh.yml" {
		t.Fatalf("o=%+v", o)
	}
}

func TestParseKitSourceFile(t *testing.T) {
	f, src, err := ParseKitSourceFile("kits/app.source.yml", "app", []byte("kind: kit-source\nversion: 1\ngit: https://github.com/acme/kits//app@main\n"))
	if err != nil || f.Name != "app" || src != (gitsource.Source{Repo: "https://github.com/acme/kits", Dir: "app", Ref: "main"}) {
		t.Fatalf("%+v %+v %v", f, src, err)
	}
	if got := string(renderKitSourceFile(KitSource{Repo: src.Repo, Dir: src.Dir, Ref: src.Ref, Commit: "c1"})); got != "kind: kit-source\nversion: 1\ngit: https://github.com/acme/kits//app@main\n" {
		t.Fatalf("render %q", got)
	}
}

// A pasted clone URL holding a token is refused with gitsource.Parse's fixed
// text: the file's value never reaches the error.
func TestParseKitSourceFileNeverEchoesSource(t *testing.T) {
	const token = "ghp_s3cretTOKEN"
	for _, git := range []string{
		"https://x-access-token:" + token + "@github.com/acme/kits@main",
		"https://github.com/acme/kits@main@" + token,
		token,
	} {
		_, _, err := ParseKitSourceFile("kits/app.source.yml", "app", []byte("kind: kit-source\nversion: 1\ngit: "+git+"\n"))
		if err == nil || strings.Contains(err.Error(), token) || !strings.HasPrefix(err.Error(), "kits/app.source.yml: git: source: ") {
			t.Errorf("%q: %v", git, err)
		}
	}
}

// scope.observe: all round-trips; any other value is refused, and a role
// without it observes nothing.
func TestRoleFileObserve(t *testing.T) {
	in := "kind: role\nversion: 1\nscope:\n  observe: all\n"
	f, err := ParseRoleFile("projects/app/roles/opt.yml", "opt", []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.role()
	if err != nil {
		t.Fatal(err)
	}
	if r.Scope.Observe != ObserveAll || !r.Scope.Observes() {
		t.Fatalf("observe = %q", r.Scope.Observe)
	}
	canon := string(newConfigObject(f).Canon)
	if !strings.Contains(canon, "observe: all") {
		t.Fatalf("canon:\n%s", canon)
	}
	back := roleFileOf("app", "opt", r, func(ident.ID) (string, bool) { return "", false })
	if a := string(newConfigObject(back).Canon); a != canon {
		t.Fatalf("canon differs:\n%s\n---\n%s", canon, a)
	}
	if (Scope{}).Observes() {
		t.Fatal("the zero scope observes")
	}
	want := `projects/app/roles/opt.yml: scope.observe: must be all, not "mine"`
	if _, err := ParseRoleFile("projects/app/roles/opt.yml", "opt", []byte("kind: role\nversion: 1\nscope: {observe: mine}\n")); err == nil || err.Error() != want {
		t.Fatalf("observe mine: %v, want %q", err, want)
	}
}

// scope.rooms round-trips with wake named (the default) left out of the
// canonical file; a bad wake, an empty name, and a room listed twice are
// refused.
func TestRoleFileRooms(t *testing.T) {
	in := "kind: role\nversion: 1\nscope:\n  rooms: [{name: ops, wake: all}, {name: eng, wake: named}, {name: help}]\n"
	f, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.role()
	if err != nil {
		t.Fatal(err)
	}
	want := []RoomMembership{{Name: "ops", Wake: WakeAll}, {Name: "eng", Wake: WakeNamed}, {Name: "help", Wake: WakeNamed}}
	if !slices.Equal(r.Scope.Rooms, want) {
		t.Fatalf("rooms = %+v, want %+v", r.Scope.Rooms, want)
	}
	canon := string(newConfigObject(f).Canon)
	if strings.Contains(canon, "named") || !strings.Contains(canon, "wake: all") {
		t.Fatalf("canon:\n%s", canon)
	}
	back := roleFileOf("app", "ic", r, func(ident.ID) (string, bool) { return "", false })
	if a := string(newConfigObject(back).Canon); a != canon {
		t.Fatalf("canon differs:\n%s\n---\n%s", canon, a)
	}
	for in, want := range map[string]string{
		"scope: {rooms: [{name: ops, wake: loud}]}\n":  `projects/app/roles/ic.yml: scope.rooms: ops: wake must be named or all, not "loud"`,
		"scope: {rooms: [{wake: all}]}\n":              "projects/app/roles/ic.yml: scope.rooms: a room needs a name",
		"scope: {rooms: [{name: ops}, {name: ops}]}\n": "projects/app/roles/ic.yml: scope.rooms: ops is listed twice",
	} {
		if _, err := ParseRoleFile("projects/app/roles/ic.yml", "ic", []byte("kind: role\nversion: 1\n"+in)); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

// cache: round-trips through the role (durations canonical, a 60m ttl reads
// as 1h); a role without it renders no cache key; a malformed value is
// refused at parse.
func TestRoleFileCache(t *testing.T) {
	in := "kind: role\nversion: 1\ncache: {ttl: 60m, keep-warm: 4h, threshold: 30000}\n"
	f, err := ParseRoleFile("projects/app/roles/ed.yml", "ed", []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.role()
	if err != nil {
		t.Fatal(err)
	}
	if want := (CachePolicy{TTL: time.Hour, KeepWarm: 4 * time.Hour, Threshold: 30000}); r.Cache != want {
		t.Fatalf("cache = %+v, want %+v", r.Cache, want)
	}
	canon := string(newConfigObject(f).Canon)
	if !strings.Contains(canon, "cache:\n  ttl: 1h\n  keep-warm: 4h\n  threshold: 30000\n") {
		t.Fatalf("canon:\n%s", canon)
	}
	back := roleFileOf("app", "ed", r, func(ident.ID) (string, bool) { return "", false })
	if a := string(newConfigObject(back).Canon); a != canon {
		t.Fatalf("canon differs:\n%s\n---\n%s", canon, a)
	}
	none, err := ParseRoleFile("projects/app/roles/ed.yml", "ed", []byte("kind: role\nversion: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := none.role(); r.Cache != (CachePolicy{}) || strings.Contains(string(newConfigObject(none).Canon), "cache") {
		t.Fatalf("a role without cache: %+v\n%s", r.Cache, newConfigObject(none).Canon)
	}
	for in, want := range map[string]string{
		"cache: {ttl: 1h, size: 3}\n": `projects/app/roles/ed.yml: unknown field "size"`,
		"cache: {keep-warm: soon}\n":  "projects/app/roles/ed.yml: cache.keep-warm is not a duration (e.g. 90s, 30m, 4h)",
		"cache: {ttl: -5m}\n":         "projects/app/roles/ed.yml: cache.ttl is not a duration (e.g. 90s, 30m, 4h)",
		"cache: {threshold: 1.5}\n":   "projects/app/roles/ed.yml: cache.threshold must be a whole number of tokens",
		"cache: {threshold: lots}\n":  "projects/app/roles/ed.yml: cache.threshold must be a whole number of tokens",
	} {
		if _, err := ParseRoleFile("projects/app/roles/ed.yml", "ed", []byte("kind: role\nversion: 1\n"+in)); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}
