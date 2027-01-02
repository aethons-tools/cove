package sessionctx

import (
	"fmt"
	"strings"
)

// Boilerplate is the always-present first layer: who this session is, the
// sandbox and turn model, and the intercom rules for its kind. It owns the
// facts the old per-kind preambles (standing.Prompt, personalPrompt) carried,
// and — for a Jam session — the sandbox rules the image's fallback SANDBOX.md
// gives a session without a bundle (COV-246). That file's guard tells a Jam session
// (CORE.md present) to ignore it, so these are the rules the session follows.
func Boilerplate(f SessionFacts) Layer {
	const lastMessaged = "`send` without `to` answers where you were last messaged (else your ticket's log): everyone in it hears you. Pass `to` to reach anyone else (`list_targets` shows who you may message). "
	var who, comms, turns string
	turns = "- Turns: each turn is one `claude -p` run. " + legacyBackground
	structured := f.TurnProtocol == TurnProtocolStructured || f.TurnProtocol == TurnProtocolTurnRule
	switch f.TurnProtocol {
	case TurnProtocolStructured:
		turns = structuredTurns
	case TurnProtocolTurnRule:
		turns = turnRuleTurns
	}
	// Under the turn rule, send has no home default: a turn's first send
	// names its conversation.
	rule := f.TurnProtocol == TurnProtocolTurnRule
	switch f.Kind {
	case KindStanding:
		who = fmt.Sprintf("the standing session %q for role %s in project %s", f.Name, f.Role, f.Project)
		comms = lastMessaged + "A message to you wakes you. You run until an operator removes you."
		if rule {
			comms = namedTo + "A message to you wakes you. You run until an operator removes you."
		}
		if !structured {
			turns += " Ending your turn is how you wait."
		}
	case KindPersonal:
		who = fmt.Sprintf("a personal session for %s (role %s, project %s)", f.Owner, f.Role, f.Project)
		comms = fmt.Sprintf("You were started by %[1]s: `send` without `to` answers where you were last messaged (at first, your DM with %[1]s), and their reply wakes you. "+
			"Pass `to` to reach anyone else (`list_targets`). You stay open until %[1]s releases you.", f.Owner)
		if rule {
			comms = fmt.Sprintf("You were started by %[1]s: `send` with `to: user:%[1]s` reaches them, and their reply wakes you. "+
				"`list_targets` shows who else you may message. You stay open until %[1]s releases you.", f.Owner)
		}
		if !structured {
			turns += " Ending your turn is how you wait."
		}
	default:
		who = fmt.Sprintf("an ephemeral worker session for role %s in project %s", f.Role, f.Project)
		if !structured {
			turns += " Ending your turn is how you wait."
		}
		comms = strings.TrimSpace(lastMessaged)
		if rule {
			comms = strings.TrimSpace(namedTo)
			if f.Unit != "" {
				comms += fmt.Sprintf(" Your ticket's log is `work:%s`; `report` posts there.", f.Unit)
			}
		}
		if f.Unit != "" {
			turns += "\n- " + ticketLine
		}
	}
	status := "- Status: when you get a task, set `mission` to its end goal; set `focus` to what you are on now whenever that changes. Both show on your status card."
	if f.AssistantFocus {
		status = "- Status: when you get a task, set `mission` to its end goal. It shows on your status card."
	}
	lines := []string{
		"You are " + who + ", running in a Jam studio.",
		"- Sandbox: isolated filesystem; network egress is allow-listed through an in-cove proxy (`http(s)_proxy=http://127.0.0.1:3128`) and nftables drops the rest. A connection or proxy error to a host means it is not allowed — not a transient fault: don't retry or hunt for mirrors. Only /home/agent/workspace and /agent-data (your `CLAUDE_CONFIG_DIR`: settings, history, login) persist; installed packages and env tweaks reset when the cove is rebuilt.",
		turns,
		"- Intercom: `send` messages people, `read` fetches your inbox, `commit` marks messages handled. " + comms,
		status,
		"- Changing the sandbox (a domain, a tool) is human-gated: you cannot rebuild your own cove and must never weaken the hardening. How: boilerplate/changing-the-kit.md; what no one can change from inside: boilerplate/hardening-limits.md.",
	}
	if f.Previews {
		lines = append(lines, "- Previews: `expose(port, name)` makes a port you serve reachable by your collaborators at a URL — post the link where you were asked; `unexpose`/`exposures` manage them. A studio restart clears them: expose again.")
	}
	if f.Observe {
		lines = append(lines, "- Observing: your role reads other sessions, read-only: `observe_sessions` lists them, `observe_activity` pages one's messages, `observe_streams` and `observe_events` its captured events, `observe_timeline` where it spent its time. You can't message, steer, or end them through these.")
	}
	core := strings.Join(lines, "\n")
	return Layer{Core: core, Leaves: []Leaf{{
		Name:     "changing-the-kit.md",
		ReadWhen: "you need an egress domain, tool or env var the sandbox lacks",
		Body:     changingTheKit,
	}, {
		Name:     "hardening-limits.md",
		ReadWhen: "a request or setting is blocked and you are about to work around the proxy, nftables, sshd or a sealed setting",
		Body:     hardeningLimits,
	}}}
}

// TurnProtocolStructured is SessionFacts.TurnProtocol for a cove that speaks
// the structured turn end and posts its final text for it (an older
// jam-studio-agent).
const TurnProtocolStructured = 2

// TurnProtocolTurnRule is SessionFacts.TurnProtocol for a cove that speaks
// the turn-end rule (agentrun.TurnProtocol): nothing is posted for the agent,
// and a turn that sent nothing is returned.
const TurnProtocolTurnRule = 3

// namedTo is the intercom line's word on send under the turn-end rule.
const namedTo = "`send` posts where its `to` says (`list_targets` shows who you may message; you may always reply where you were messaged); a turn's later sends default to its last `to`. "

// legacyBackground is the legacy turns line's word on background processes.
const legacyBackground = "Background processes you start outlive the turn but freeze while the studio is paused as you wait — finish work within the turn."

// structuredTurns replaces the legacy turns line for a cove that speaks the
// structured turn end. When claude exits is agentrun's episode rule: stdin
// closes when a turn ends with nothing queued and no background task, else
// after BackgroundWait (30 min). Claude Code kills a background task 10 min
// after the turn ends, so the context says 10 min, not agentrun's longer hold.
const structuredTurns = "- Turns: ending your turn is how you wait; `claude` then exits (MCP servers restart) unless your background tasks run (up to 10 min). New messages arrive in your prompt. End your turn with your reply — your final text is posted for you (where you were last messaged unless `turn_end` names another recipient); end with no text when there is nothing to say, and don't also `send` it. Text before a tool call is posted as you go; don't `send` it either. It doesn't wake other sessions: to get one to act, `send` to it. Ending your turn marks the messages you were shown as handled; `turn_end` changes that, what wakes you, or what happens next (compact, end). Background processes you start outlive your turn but freeze while the studio is paused as you wait. To keep something running, use `keep_start`: the studio isn't paused while it runs, it wakes you if it exits, and it stops with your session; agree with the person how long it should run and set a `wake_at` to ask them then."

// turnRuleTurns is the turns line for a cove that speaks the turn-end rule
// (TurnProtocolTurnRule): text is thinking unless it is sent.
const turnRuleTurns = "- Turns: ending your turn is how you wait; `claude` then exits unless your background tasks run (up to 10 min). New messages arrive in your prompt. " +
	"Text is thinking unless you send it: nothing is posted for you. Answer with `send`, `ask` or `report`, or end with `turn_end` and a `to`, which posts your final text there; each message shows its reply `to`. " +
	"When no message is needed, end with no text or with `turn_end` `no_reply: true`. A turn that ends with text and sent nothing is returned to you once. " +
	"Ending your turn marks the messages you were shown handled; `turn_end` changes that, what wakes you, or what happens next (compact, end). " +
	"Background processes outlive your turn but freeze while the studio is paused. To keep something running, use `keep_start`: the studio isn't paused while it runs, it wakes you if it exits, and it stops with your session; agree with the person how long it should run and set a `wake_at` to ask them then."

// ticketLine is a ticket session's extra: it keeps its ticket current and
// ends only once its work has landed — when it can't, it waits for help.
const ticketLine = "Your ticket: keep it current with `report` (in-review + PR link, needs-input, blocked, done). `end` only once your work has landed; if it can't, report why, `call_in` who can help, and wait."

const changingTheKit = `# Changing the kit

You cannot rebuild your own cove or widen its access. When you need something the sandbox lacks:

1. Work out the exact change: an egress domain, a tool and version, an env var.
2. Message a human (who started you, or a project contact) with the change and why. Name where it goes: the role's studio kit ` + "`kit.yml`" + ` (` + "`egress:`" + `, ` + "`build-args:`" + `, ` + "`base:`" + `), or the role's egress policy (the role file's ` + "`scope.egress`" + `). Both live in the config repo, which an operator changes.
3. It takes effect once the change is committed to the config repo (on a branch in the admin console, or by hand) and Jam applies it: a kit change when the cove is re-raised, an egress-policy change in a running cove within a reconcile pass.

A one-off install or ` + "`export`" + ` in this session is fine for now but will not survive a rebuild.`

const hardeningLimits = `# What no one changes from inside

Your cove is built kit base → harness → hardening. The hardening layer is applied last, is a security boundary, and always wins; neither you nor the kit can alter what it owns:

- **Egress**: the proxy and the nftables rules. Your effective allow-list is your role's egress policy (the role file's ` + "`scope.egress`" + ` in the config repo, operator-managed) inside the kit's ceiling; it is applied as root before you start and may be re-applied while you run. You cannot change it from inside.
- **sshd, the entrypoint and the git credential helper.**
- **The managed agent settings** (` + "`/etc/claude-code/managed-settings.json`" + `).
- **The sealed environment**: ` + "`CLAUDE_CONFIG_DIR`" + ` (always /agent-data) and the proxy variables.

The docs and skills under /agent-data come from the kit's image, not the hardening, and this session context comes from Jam.

If you believe the hardening itself must change, stop and explain why to a human — it is not something a kit change or an egress policy can grant.`
