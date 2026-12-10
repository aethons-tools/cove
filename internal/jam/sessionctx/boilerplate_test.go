package sessionctx

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestBoilerplatePerKind(t *testing.T) {
	cases := []struct {
		f       SessionFacts
		want    []string
		mustNot []string
	}{
		{SessionFacts{Kind: KindStanding, Name: "alice-bot", Project: "acme", Role: "reviewer"},
			[]string{`the standing session "alice-bot" for role reviewer in project acme`, "`send` without `to` answers where you were last messaged", "until an operator removes you"},
			[]string{"owner"}},
		{SessionFacts{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "pair"},
			[]string{"a personal session for alice", "`send` without `to` answers where you were last messaged (at first, your DM with alice)", "until alice releases"},
			nil},
		{SessionFacts{Kind: "", Project: "acme", Role: "worker", Unit: "AET-9"},
			[]string{"an ephemeral worker session for role worker in project acme", "`send` without `to` answers where you were last messaged", "only once your work has landed", "`call_in`"},
			[]string{"owner", "posts to your ticket", "as your last action once it is finished"}},
	}
	for _, c := range cases {
		l := Boilerplate(c.f)
		for _, w := range c.want {
			if !strings.Contains(l.Core, w) {
				t.Errorf("%s: missing %q in\n%s", c.f.Kind, w, l.Core)
			}
		}
		for _, w := range c.mustNot {
			if strings.Contains(l.Core, w) {
				t.Errorf("%s: must not contain %q", c.f.Kind, w)
			}
		}
		if len(l.Core) > BudgetBoilerplate {
			t.Errorf("%s: boilerplate %d bytes > budget %d", c.f.Kind, len(l.Core), BudgetBoilerplate)
		}
		for _, common := range []string{"- Turns:", "Background processes", "allow-listed", "/home/agent/workspace", "boilerplate/hardening-limits.md"} {
			if !strings.Contains(l.Core, common) {
				t.Errorf("%s: missing common %q", c.f.Kind, common)
			}
		}
		if len(l.Leaves) != 2 || l.Leaves[0].Name != "changing-the-kit.md" || !strings.Contains(l.Leaves[0].Body, "committed to the config repo") ||
			l.Leaves[1].Name != "hardening-limits.md" {
			t.Errorf("%s: want the changing-the-kit and hardening-limits leaves, got %+v", c.f.Kind, l.Leaves)
		}
	}
}

func TestCompiledBundleNeverTruncatesBoilerplate(t *testing.T) {
	for _, k := range []string{KindEphemeral, KindPersonal, KindStanding} {
		b := Compile(Inputs{Session: SessionFacts{Kind: k, Name: strings.Repeat("n", 64), Owner: strings.Repeat("o", 64), Project: strings.Repeat("p", 64), Role: strings.Repeat("r", 64)}})
		if len(b.Warnings) != 0 {
			t.Errorf("%s: %v", k, b.Warnings)
		}
	}
}

// Every session waits when its turn ends; a ticket session is also told how
// it finishes (report, end) and never about worker-result.json, which the Jam
// path no longer reads.
func TestBoilerplateTicketTurnContract(t *testing.T) {
	l := Boilerplate(SessionFacts{Kind: KindEphemeral, Project: "p", Role: "r", Unit: "AET-9"})
	for _, want := range []string{"Ending your turn is how you wait", "`report`", "`end`"} {
		if !strings.Contains(l.Core, want) {
			t.Errorf("ticket boilerplate missing %q:\n%s", want, l.Core)
		}
	}
	for _, k := range []string{KindEphemeral, KindPersonal, KindStanding} {
		if c := Boilerplate(SessionFacts{Kind: k, Owner: "o", Name: "n", Unit: "AET-9"}).Core; !strings.Contains(c, "Ending your turn is how you wait") || strings.Contains(c, "worker-result") {
			t.Errorf("%s: turn model wrong:\n%s", k, c)
		}
	}
}

// Without a unit there is no ticket: `send` without `to` answers where the
// session was last messaged.
func TestBoilerplateEphemeralWithoutUnitAnswersWhereMessaged(t *testing.T) {
	c := Boilerplate(SessionFacts{Kind: KindEphemeral, Project: "p", Role: "r"}).Core
	if strings.Contains(c, "posts to your ticket") || strings.Contains(c, "your own channel") || !strings.Contains(c, "answers where you were last messaged") {
		t.Fatalf("unit-less ephemeral must be told where send without to goes:\n%s", c)
	}
}

// The sandbox rules the image's fallback SANDBOX.md gives a session without a
// bundle are Jam built-in boilerplate (COV-246): every compiled Jam session carries
// them, self-contained — never pointing at the kit-overridable
// /agent-data/reference docs — because the image's SANDBOX.md tells a Jam
// session to ignore it.
func TestCompiledContextCarriesSandboxRules(t *testing.T) {
	for _, k := range []string{KindEphemeral, KindPersonal, KindStanding} {
		b := Compile(Inputs{Session: SessionFacts{Kind: k, Name: "n", Owner: "o", Project: "p", Role: "r"}})
		for _, want := range []string{
			"allow-listed", "http(s)_proxy=http://127.0.0.1:3128", "nftables", "not a transient fault",
			"/home/agent/workspace", "/agent-data", "CLAUDE_CONFIG_DIR", "reset when the cove is rebuilt",
			"human-gated", "never weaken the hardening",
			"boilerplate/changing-the-kit.md", "boilerplate/hardening-limits.md",
		} {
			if !strings.Contains(b.Core, want) {
				t.Errorf("%s: compiled core missing sandbox rule %q:\n%s", k, want, b.Core)
			}
		}
		if strings.Contains(b.Core, "/agent-data/reference/") || strings.Contains(b.Core, "SANDBOX.md") {
			t.Errorf("%s: sandbox rules must be self-contained, not point at image docs:\n%s", k, b.Core)
		}
		lim := b.Files["boilerplate/hardening-limits.md"]
		for _, want := range []string{"nftables", "sshd", "entrypoint", "credential helper", "CLAUDE_CONFIG_DIR", "managed-settings.json", "the role file's `scope.egress` in the config repo"} {
			if !strings.Contains(lim, want) {
				t.Errorf("%s: hardening-limits leaf missing %q:\n%s", k, want, lim)
			}
		}
		if !strings.Contains(b.Files["boilerplate/changing-the-kit.md"], "will not survive a rebuild") {
			t.Errorf("%s: changing-the-kit leaf lost the one-off install rule", k)
		}
	}
}

func TestBoilerplatePreviewsLine(t *testing.T) {
	on := Boilerplate(SessionFacts{Kind: KindStanding, Name: "n", Project: "p", Role: "r", Previews: true}).Core
	if !strings.Contains(on, "`expose(port, name)`") {
		t.Errorf("Previews on: line missing:\n%s", on)
	}
	if off := Boilerplate(SessionFacts{Kind: KindStanding, Name: "n", Project: "p", Role: "r"}).Core; strings.Contains(off, "expose(") {
		t.Errorf("Previews off: line present:\n%s", off)
	}
	for _, k := range []string{KindEphemeral, KindPersonal, KindStanding} {
		b := Compile(Inputs{Session: SessionFacts{Kind: k, Name: strings.Repeat("n", 64), Owner: strings.Repeat("o", 64), Project: strings.Repeat("p", 64), Role: strings.Repeat("r", 64), Previews: true}})
		if len(b.Warnings) != 0 {
			t.Errorf("%s: %v", k, b.Warnings)
		}
	}
}

// A session whose role has scope.observe is told about the observe tools,
// and its bundle says so (the cove offers them only then).
func TestBoilerplateObserveLine(t *testing.T) {
	f := SessionFacts{Kind: KindStanding, Name: "n", Project: "p", Role: "r", Observe: true}
	if on := Boilerplate(f).Core; !strings.Contains(on, "`observe_sessions`") || !strings.Contains(on, "read-only") {
		t.Errorf("Observe on: line missing:\n%s", on)
	}
	if b := Compile(Inputs{Session: f}); !b.Observe {
		t.Error("bundle.Observe false with the grant")
	}
	f.Observe = false
	if off := Boilerplate(f).Core; strings.Contains(off, "observe_") {
		t.Errorf("Observe off: line present:\n%s", off)
	}
	if b := Compile(Inputs{Session: f}); b.Observe {
		t.Error("bundle.Observe true without the grant")
	}
	for _, k := range []string{KindEphemeral, KindPersonal, KindStanding} {
		b := Compile(Inputs{Session: SessionFacts{Kind: k, Name: strings.Repeat("n", 64), Owner: strings.Repeat("o", 64), Project: strings.Repeat("p", 64), Role: strings.Repeat("r", 64), Previews: true, Observe: true}})
		if len(b.Warnings) != 0 {
			t.Errorf("%s: %v", k, b.Warnings)
		}
	}
}

// statusLine is the boilerplate's mission-and-focus line; legacyMissionLine
// is the mission-only line it replaced (the legacy hashes still pin it).
const (
	statusLine        = "- Status: when you get a task, set `mission` to its end goal; set `focus` to what you are on now whenever that changes. Both show on your status card."
	legacyMissionLine = "- Mission: when your focus changes (a new task, a ticket picked up), set a one-line `mission` saying what you are on — people see it beside your name."
)

func TestBoilerplateStatusLine(t *testing.T) {
	const line = statusLine
	for _, f := range []SessionFacts{
		{Kind: KindStanding, Name: "bot", Project: "acme", Role: "reviewer", Previews: true},
		{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "pair", Previews: true},
		{Kind: "", Project: "acme", Role: "worker", Unit: "AET-9", Previews: true},
		{Kind: "", Project: "acme", Role: "worker", Previews: true},
	} {
		l := Boilerplate(f)
		if !strings.Contains(l.Core, line) {
			t.Errorf("%s (unit %q): missing status line in\n%s", f.Kind, f.Unit, l.Core)
		}
		if len(l.Core) > BudgetBoilerplate {
			t.Errorf("%s: boilerplate %d bytes > budget %d", f.Kind, len(l.Core), BudgetBoilerplate)
		}
	}
}

// A session whose assistant keeps its focus is asked to set only its mission.
func TestBoilerplateStatusLineWithAssistantFocus(t *testing.T) {
	const line = "- Status: when you get a task, set `mission` to its end goal. It shows on your status card."
	for _, f := range []SessionFacts{
		{Kind: KindStanding, Name: "bot", Project: "acme", Role: "reviewer", AssistantFocus: true},
		{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "pair", AssistantFocus: true},
		{Kind: "", Project: "acme", Role: "worker", Unit: "AET-9", AssistantFocus: true, TurnProtocol: 3},
	} {
		core := Boilerplate(f).Core
		if !strings.Contains(core, line) {
			t.Errorf("%s: missing the mission-only status line in\n%s", f.Kind, core)
		}
		if strings.Contains(core, "`focus`") {
			t.Errorf("%s: the context asks the agent to set its focus:\n%s", f.Kind, core)
		}
	}
}

// A cove that speaks the turn-end rule (TurnProtocol 3) is told its text is
// thinking unless it sends it, how to say no message is needed, that a turn
// that sent nothing comes back, and that send names its conversation.
func TestBoilerplateTurnRule(t *testing.T) {
	for _, c := range []struct {
		f    SessionFacts
		want string
	}{
		{SessionFacts{Kind: KindStanding, Name: "bot", Project: "acme", Role: "r", TurnProtocol: 3}, "a turn's later sends default to its last `to`"},
		{SessionFacts{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "r", TurnProtocol: 3}, "`send` with `to: user:alice` reaches them"},
		{SessionFacts{Project: "acme", Role: "r", Unit: "AET-9", TurnProtocol: 3}, "Your ticket's log is `work:AET-9`; `report` posts there."},
	} {
		core := Boilerplate(c.f).Core
		for _, w := range []string{c.want, "Text is thinking unless you send it", "`turn_end` and a `to`", "each message shows its reply `to`", "`no_reply: true`", "returned to you once", "`keep_start`", "`claude` then exits"} {
			if !strings.Contains(core, w) {
				t.Errorf("%q: missing %q in\n%s", c.f.Kind, w, core)
			}
		}
		for _, w := range []string{"your final text is posted for you", "`send` without `to` answers where you were last messaged", "End your turn with your reply"} {
			if strings.Contains(core, w) {
				t.Errorf("%q: still says %q", c.f.Kind, w)
			}
		}
		if len(core) > BudgetBoilerplate {
			t.Errorf("%q: boilerplate %d bytes > budget %d", c.f.Kind, len(core), BudgetBoilerplate)
		}
	}
}

// A cove that speaks the structured turn end (TurnProtocol 2) is told its
// final text is its reply and how to keep a process alive; a legacy one
// (0) gets exactly today's boilerplate.
func TestBoilerplateStructuredTurns(t *testing.T) {
	for _, f := range []SessionFacts{
		{Kind: KindStanding, Name: "bot", Project: "acme", Role: "r", TurnProtocol: 2},
		{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "r", TurnProtocol: 2},
		{Project: "acme", Role: "r", Unit: "AET-9", TurnProtocol: 2},
	} {
		core := Boilerplate(f).Core
		for _, w := range []string{"End your turn with your reply", "`keep_start`"} {
			if !strings.Contains(core, w) {
				t.Errorf("%q: missing %q in\n%s", f.Kind, w, core)
			}
		}
		if strings.Contains(core, "Background processes you start die") {
			t.Errorf("%q: still says background processes die", f.Kind)
		}
		// agentrun: claude exits when a turn ends idle, and is held open (up
		// to BackgroundWait) only while its background tasks run.
		if strings.Contains(core, "each turn is one `claude -p` run") || !strings.Contains(core, "`claude` then exits") || !strings.Contains(core, "up to 30 min") {
			t.Errorf("%q: the turns line misstates when claude exits:\n%s", f.Kind, core)
		}
		if strings.Contains(core, "comment on your ticket") {
			t.Errorf("%q: final text must go where the session was last messaged, not the ticket", f.Kind)
		}
		if len(core) > BudgetBoilerplate {
			t.Errorf("%q: boilerplate %d bytes > budget %d", f.Kind, len(core), BudgetBoilerplate)
		}
	}
	// The legacy boilerplate, pinned: these hashes are the output before the
	// structured turn end existed, but for the background-process sentence
	// corrected since (processes outlive the turn; the pause freezes them) and
	// the mission line widened since to the status line (mission and focus),
	// the ticket session told to wait rather than exit (uniform sessions),
	// and send without to answering where it was last messaged (no session
	// has a channel of its own).
	for i, c := range []struct {
		f    SessionFacts
		hash string
	}{
		{SessionFacts{Kind: KindStanding, Name: "bot", Project: "acme", Role: "r", Previews: true}, "70750b0f6b0ab1d8ae3529599be579b6621c035a0e23a28c52f8996c7d7b8853"},
		{SessionFacts{Kind: KindPersonal, Owner: "alice", Project: "acme", Role: "r"}, "649740f1d47be1a83cb0387698450ecaf1f744aa2bbe72f533f0c921401b3528"},
		{SessionFacts{Project: "acme", Role: "r", Unit: "AET-9"}, "497bc630aecfb733a0bbe2a38a2a75c74f926f536d76c166c1aa06fbd01af8df"},
		{SessionFacts{Project: "acme", Role: "r"}, "ca06d96527d0c50ad886ebb489fe2246bbfd14010fbfd370cfa51b498f768e21"},
	} {
		core := Boilerplate(c.f).Core
		if !strings.Contains(core, legacyBackground) {
			t.Errorf("legacy case %d lacks the corrected background-process sentence", i)
		}
		core = strings.Replace(core, legacyBackground, "Background processes you start die when the turn ends — finish work within the turn.", 1)
		core = strings.Replace(core, statusLine, legacyMissionLine, 1)
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(core))); got != c.hash {
			t.Errorf("legacy case %d changed (hash %s):\n%s", i, got, Boilerplate(c.f).Core)
		}
	}
}

// A role's cache.ttl rides in the bundle for the cove's harness, outside the
// core and the fingerprint (it is no text the agent reads).
func TestBundleCarriesCacheTTL(t *testing.T) {
	f := SessionFacts{Kind: KindStanding, Name: "n", Project: "p", Role: "r", CacheTTL: "1h"}
	on := Compile(Inputs{Session: f})
	if on.CacheTTL != "1h" {
		t.Errorf("bundle.CacheTTL = %q", on.CacheTTL)
	}
	f.CacheTTL = ""
	off := Compile(Inputs{Session: f})
	if off.CacheTTL != "" || off.Fingerprint != on.Fingerprint || off.Core != on.Core {
		t.Errorf("unset: %q; fingerprint or core changed with the ttl", off.CacheTTL)
	}
}
