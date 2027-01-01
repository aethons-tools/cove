package adminui

import (
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// memberRow is a project member: their user and their tracker handle.
type memberRow struct {
	UserID ident.ID
	Name   string
	Handle string
}

// targetView is one escalation target; Unknown marks one that names nobody on
// the project's roster (flagged, never blocked).
type targetView struct {
	Text    string
	Unknown bool
}

type tierView struct {
	Targets []targetView
	Timeout string
}

// chainView is one escalation chain with its tiers in the editor's syntax.
type chainView struct {
	Category string // "" = the default chain
	Tiers    []tierView
	Spec     string // one targets@timeout per line
}

func lines[T any](xs []T, f func(T) string) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return strings.Join(out, "\n")
}

// knownTargets is the set of escalation targets that name someone in a
// project: user:<name|id> for each member (human: is the pre-registry alias).
// Tiers are people only — the engine skips a room — so a channel: is unknown.
func knownTargets(members []jam.Member) map[string]bool {
	known := map[string]bool{}
	for _, m := range members {
		for _, k := range []string{"user:", "human:"} {
			known[k+m.User.Name], known[k+string(m.User.ID)] = true, true
		}
	}
	return known
}

func chain(category string, tiers []jam.EscalationTier, known map[string]bool) chainView {
	c := chainView{Category: category, Spec: lines(tiers, jam.FormatEscalationTierSpec)}
	for _, t := range tiers {
		tv := tierView{Timeout: fmtDur(t.Timeout)}
		for _, x := range t.Targets {
			tv.Targets = append(tv.Targets, targetView{Text: x, Unknown: !known[x]})
		}
		c.Tiers = append(c.Tiers, tv)
	}
	return c
}

// splitSpecLines returns the non-blank, trimmed lines of a textarea.
func splitSpecLines(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// putMember adds user to project's members (a no-op for a member). A
// delivery (the edit form's lines) is refused: Jam delivers a member's
// messages in the app and by push.
func putMember(store jam.Store, project, user, deliverySpec string) error {
	if len(splitSpecLines(deliverySpec)) > 0 {
		return badRequest("delivery: Jam no longer delivers outside the app but by push; leave it empty")
	}
	uid, err := jam.ResolveRegistryRef(store, ident.User, strings.TrimSpace(user))
	if err != nil {
		return registryErr(err)
	}
	p, _ := store.GetProject(project)
	return registryErr(store.AddMember(p.ID, uid))
}

// removeMember removes user (a name or id) from project.
func removeMember(store jam.Store, project, user string) error {
	uid, err := jam.ResolveRegistryRef(store, ident.User, user)
	if err != nil {
		return registryErr(err)
	}
	p, _ := store.GetProject(project)
	return registryErr(store.RemoveMember(p.ID, uid))
}

// putRoom adds a room to project. A connection or ref is refused: a room
// lives only in Jam.
func putRoom(store jam.Store, project, name, connection, ref string) error {
	if strings.TrimSpace(connection) != "" || strings.TrimSpace(ref) != "" {
		return badRequest("a room binds nothing; it lives only in Jam: give only its name")
	}
	if name = strings.TrimSpace(name); name == "" {
		return badRequest("room name is required")
	}
	_, _, err := jam.AddRoom(store, project, name)
	return registryErr(err)
}

// setEscalation sets project's chain for category ("" = the default) from
// the editor's lines (targets@timeout, tier 0 first).
func setEscalation(store jam.Store, project, category, tiersSpec string) error {
	var tiers []jam.EscalationTier
	for _, l := range splitSpecLines(tiersSpec) {
		t, err := jam.ParseEscalationTierSpec(l)
		if err != nil {
			return badRequest(err.Error())
		}
		tiers = append(tiers, t)
	}
	if len(tiers) == 0 {
		return badRequest("a chain needs at least one tier (targets@timeout); use Clear to remove it")
	}
	return store.SetEscalationPolicy(project, strings.TrimSpace(category), tiers)
}
