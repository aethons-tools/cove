package jam

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// Decision is the outcome of the three-question pipeline for one request.
// How the credential is applied is the matched endpoint's (Endpoint.Apply).
type Decision struct {
	Dest     Destination
	NeedCred bool
	CredName string
}

// EffectiveScope layers a grant's overrides over its role's scope. Each field is
// the override when set, else the role's. (Override replaces, never merges.)
func EffectiveScope(g Grant, r Role) Scope {
	s := r.Scope
	if g.Overrides != nil {
		if g.Overrides.Destinations != nil {
			s.Destinations = g.Overrides.Destinations
		}
		if g.Overrides.Addressing != nil {
			s.Addressing = g.Overrides.Addressing
		}
		if g.Overrides.Credentials != nil {
			s.Credentials = g.Overrides.Credentials
		}
	}
	return s
}

// CredentialFor is the credential name this scope injects for d: the scope's
// mapping when set, else the destination's default.
func (s Scope) CredentialFor(d Destination) string {
	if c := s.Credentials[d.Name]; c != "" {
		return c
	}
	return d.CredName
}

// Decide answers, for an actor and the effective scopes its grants resolve to,
// whether dest is permitted, and which credential to inject. It is additive
// across grants: a request passes iff SOME scope lists the destination. The
// credential comes from the authorizing scope; grants that authorize the
// destination but map it to different credentials deny rather than pick one.
// Repo reach is the injected credential's own scope, not broker policy.
// Fails closed.
func Decide(a Actor, scopes []Scope, dest Destination, now time.Time) (Decision, error) {
	if !a.Expiry.IsZero() && now.After(a.Expiry) {
		return Decision{}, fmt.Errorf("actor %q expired", a.ID)
	}
	cred, found := "", false
	for _, s := range scopes {
		if !slices.Contains(s.Destinations, dest.Name) {
			continue
		}
		c := s.CredentialFor(dest)
		if found && c != cred {
			return Decision{}, fmt.Errorf("actor %q: grants map destination %q to different credentials", a.ID, dest.Name)
		}
		cred, found = c, true
	}
	if !found {
		return Decision{}, fmt.Errorf("actor %q not authorized for destination %q", a.ID, dest.Name)
	}
	return Decision{Dest: dest, NeedCred: cred != "", CredName: cred}, nil
}

// ErrSendDenied means no grant's addressing authorizes the target's form (403);
// it never reveals whether the target exists. ErrSendUnresolved means the target
// was authorized-in-form but is absent from the roster of every authorizing
// grant's project (404).
// ErrNoWorker means a worker:<key> target's unit of work has no current
// worker (409 {"error": "no-worker"}): nothing is held for a later session.
// ErrSendNeedsTo means a send under the turn-end rule named no target (400).
var (
	ErrSendDenied     = errors.New("comms: send target not authorized")
	ErrSendUnresolved = errors.New("comms: send target not found")
	ErrNoWorker       = errors.New("comms: the unit of work has no current worker")
	ErrSendNeedsTo    = errors.New("send needs a `to`: a turn's first send names its conversation")
)

// normalizeGlob reads a pre-registry "human:" addressing glob as "user:".
func normalizeGlob(g string) string {
	if rest, ok := strings.CutPrefix(g, "human:"); ok {
		return "user:" + rest
	}
	return g
}

// anyAllowed reports whether some glob matches some of a target's forms (a
// person is "user:<name>" and "user:<usr_id>"; a channel "channel:<name>").
// An id form is matched only by that exact id, "user:*" or "*": a name glob
// never matches an id ("usr_…"), so it can't reach every member. A session
// ("session:<label|id>") is matched only by a session: glob — "*" predates
// session addressing and never reaches one.
func anyAllowed(forms []string, globs []string) bool {
	for _, g := range globs {
		g = normalizeGlob(g)
		for _, f := range forms {
			if strings.HasPrefix(f, "session:") && !strings.HasPrefix(g, "session:") {
				continue // sessions are reached only by an explicit session: glob, never "*"
			}
			if isIDForm(f) {
				if g == f || g == "user:*" || g == "*" {
					return true
				}
				continue
			}
			if globMatch(g, f) {
				return true
			}
		}
	}
	return false
}

// sessionAllowed reports whether some glob allows a session of project
// (name, id) whose label or id is one of refs, to a sender whose own project
// it is when own. A session is matched in each of its forms: bare
// (session:<ref>, the sender's own project's sessions only) and
// session:<project>/<ref>, with its project's name or id. A glob's project
// part reaches the id only when it is that exact id or "*", as a name glob
// never reaches a person's id; "*" never crosses the "/", so session:*
// reaches the sender's own project only. name or id may be "" (unknown).
func sessionAllowed(own bool, name string, id ident.ID, refs []string, globs []string) bool {
	var forms []string
	for _, r := range refs {
		if own {
			forms = append(forms, "session:"+r)
		}
		if name != "" {
			forms = append(forms, "session:"+name+"/"+r)
		}
	}
	if anyAllowed(forms, globs) {
		return true
	}
	if id == "" {
		return false
	}
	for _, g := range globs {
		rest, ok := strings.CutPrefix(g, "session:")
		gp, gr, scoped := strings.Cut(rest, "/")
		if !ok || !scoped || (gp != string(id) && gp != "*") {
			continue
		}
		for _, r := range refs {
			if ok, _ := path.Match(gr, r); ok {
				return true
			}
		}
	}
	return false
}

// everySessionGlobs returns the session globs of globs whose ref part (after
// "session:" and any "<project>/") is exactly "*": those that allow every
// session of a project they reach. A glob such as session:? matches the ref
// "*" as written, yet allows no session whose label is longer.
func everySessionGlobs(globs []string) []string {
	var out []string
	for _, g := range globs {
		rest, ok := strings.CutPrefix(g, "session:")
		if _, ref, scoped := strings.Cut(rest, "/"); scoped {
			rest = ref
		}
		if ok && rest == "*" {
			out = append(out, g)
		}
	}
	return out
}

// acceptsSessionsFrom reports whether project to takes new sends from the
// sessions of project from: its own, or a project its accept-sessions-from
// lists (stored by id, so never a later project with a listed one's old
// name), or "*" (read live, at send time).
func acceptsSessionsFrom(to, from Project) bool {
	if sameProject(to, from) {
		return true
	}
	return slices.ContainsFunc(to.AcceptSessionsFrom, func(e string) bool {
		return e == "*" || e == string(from.ID)
	})
}

// sameProject reports whether two looked-up projects are the same one.
func sameProject(a, b Project) bool { return a.ID == b.ID && a.Name == b.Name }

// globMatch matches a target form against an addressing glob (path.Match).
// A GitHub ticket key holds a '/' (owner/repo#<n>) that path.Match's '*'
// never crosses. So a GitHub ticket form also matches with every '/' read
// as an ordinary character: ticket:* and * reach every ticket, and
// ticket:acme/* reaches every ticket of acme's repos. Other forms, Linear
// tickets included, match exactly as before.
//
// GitHub keys are case-insensitive and number-canonical, so against a
// GitHub ticket form a glob is too: it and the form are lowercased, and a
// glob's #<n> loses its leading zeros (ticket:Acme/* reaches acme/board#7;
// ticket:acme/board#?? does not reach #07, which is #7).
func globMatch(g, f string) bool {
	if ok, _ := path.Match(g, f); ok {
		return true
	}
	if !isGitHubTicketForm(f) {
		return false
	}
	// The form's key is already canonical; a connection name is
	// case-sensitive. A bare form (ticket:owner/repo#n) is matched by the
	// canonical glob; a scoped one (ticket:<conn>/owner/repo#n) by the glob
	// with its first segment (the connection) kept as written.
	gg := canonicalGlob(g)
	if rest, ok := strings.CutPrefix(f, "ticket:"); ok && strings.Count(rest, "/") > 1 {
		if gr, ok := strings.CutPrefix(g, "ticket:"); ok {
			conn, tail, _ := strings.Cut(gr, "/")
			gg = "ticket:" + conn + "/" + strings.TrimPrefix(canonicalGlob("ticket:"+tail), "ticket:")
		} else {
			gg = g
		}
	}
	for _, x := range []string{g, gg} {
		if ok, _ := path.Match(x, f); ok {
			return true
		}
		if ok, _ := path.Match(strings.ReplaceAll(x, "/", "\x00"), strings.ReplaceAll(f, "/", "\x00")); ok {
			return true
		}
	}
	return false
}

// leadingZeros matches a #<n>'s leading zeros (not a lone #0).
var leadingZeros = regexp.MustCompile(`#0+([0-9])`)

// canonicalGlob is glob g with its GitHub-shaped parts canonical:
// lowercased, and each #<n> without leading zeros.
func canonicalGlob(g string) string {
	return leadingZeros.ReplaceAllString(strings.ToLower(g), "#$1")
}

// isGitHubTicketForm reports a ticket form whose key is GitHub-shaped: it
// holds a '#', which no Linear key does. That covers "ticket:owner/repo#<n>",
// bare or scoped to a connection, and a malformed GitHub key too — so the
// addressing check runs before the key's shape is refused (403 before 404).
func isGitHubTicketForm(f string) bool {
	rest, ok := strings.CutPrefix(f, "ticket:")
	return ok && strings.Contains(rest, "#")
}

// isIDForm reports whether a target form names a person by user id.
func isIDForm(f string) bool {
	ref, ok := strings.CutPrefix(f, "user:")
	if !ok {
		return false
	}
	id, err := ident.Parse(ref)
	return err == nil && id.Kind() == ident.User
}

// Target is one address a session may send to: a person ("user", by name),
// a room ("channel"), a session ("session", by label, or by id when its
// label is shared; "<project>/<label|id>" for another project's), a unit of
// work's log ("work", by its key) or the dm with its current worker
// ("worker"), in the project of the grant that allows it (another project's
// session: that project).
type Target struct {
	Kind    string // "user" | "channel" | "session" | "work" | "worker"
	Name    string
	Project string
}

// ListTargets returns the actor's allowed-and-resolvable targets: the members,
// rooms, other live sessions, and units of work (their logs, and the workers
// of those that have one) of each grant's project its addressing allows
// (dedup by kind:name, grant then name order); then the live sessions of
// other projects that the addressing allows and that accept the grant's
// project (session:<project>/<label|id>). An expired actor has none.
func ListTargets(store Store, a Actor, now time.Time) []Target {
	if !a.Expiry.IsZero() && now.After(a.Expiry) {
		return nil
	}
	seen := map[string]bool{}
	var out []Target
	for _, g := range a.Grants {
		role, ok := store.GetRole(g.Project, g.Role)
		if !ok {
			continue
		}
		globs := EffectiveScope(g, role).Addressing
		p, ok := store.GetProject(orDefaultProject(g.Project))
		if !ok {
			continue
		}
		for _, m := range MembersOf(store, p.ID) {
			key := "user:" + m.User.Name
			if !seen[key] && anyAllowed([]string{key, "user:" + string(m.User.ID)}, globs) {
				seen[key] = true
				out = append(out, Target{Kind: "user", Name: m.User.Name, Project: g.Project})
			}
		}
		for _, c := range store.ListChannels(p.ID, SourceRoom) {
			key := "channel:" + c.Key
			if !seen[key] && anyAllowed([]string{key}, globs) {
				seen[key] = true
				out = append(out, Target{Kind: "channel", Name: c.Key, Project: g.Project})
			}
		}
		for _, c := range store.ListChannels(p.ID, SourceWork) {
			if !anyAllowed([]string{"ticket:" + c.Label}, globs) {
				continue
			}
			if key := "work:" + c.Label; !seen[key] {
				seen[key] = true
				out = append(out, Target{Kind: "work", Name: c.Label, Project: g.Project})
			}
			w, ok := store.GetInstance(string(c.Worker))
			if key := "worker:" + c.Label; ok && w.Phase != PhaseGone && w.ActorID != a.ID && !seen[key] {
				seen[key] = true
				out = append(out, Target{Kind: "worker", Name: c.Label, Project: g.Project})
			}
		}
		for _, inst := range liveSessionsOf(store, p.Name) {
			if inst.ActorID == a.ID {
				continue
			}
			name := sessionAddressName(store, inst)
			key := "session:" + name
			if !seen[key] && sessionAllowed(true, p.Name, p.ID, []string{sessionLabel(inst), inst.ActorID}, globs) {
				seen[key] = true
				out = append(out, Target{Kind: "session", Name: name, Project: g.Project})
			}
		}
	}
	for _, g := range a.Grants {
		role, ok := store.GetRole(g.Project, g.Role)
		if !ok {
			continue
		}
		globs := EffectiveScope(g, role).Addressing
		p, ok := store.GetProject(orDefaultProject(g.Project))
		if !ok {
			continue
		}
		for _, pname := range store.ListProjects() {
			q, ok := store.GetProject(pname)
			if !ok || sameProject(q, p) || !acceptsSessionsFrom(q, p) {
				continue
			}
			for _, inst := range liveSessionsOf(store, q.Name) {
				name := q.Name + "/" + sessionAddressName(store, inst)
				key := "session:" + name
				if !seen[key] && sessionAllowed(false, q.Name, q.ID, []string{sessionLabel(inst), inst.ActorID}, globs) {
					seen[key] = true
					out = append(out, Target{Kind: "session", Name: name, Project: q.Name})
				}
			}
		}
	}
	return out
}

// liveSessionsOf lists the live sessions of the project named project, by id.
func liveSessionsOf(store Store, project string) []Instance {
	var out []Instance
	for _, inst := range store.ListInstances() {
		if inst.Phase != PhaseGone && SameProject(store, inst.Project, project) {
			out = append(out, inst)
		}
	}
	slices.SortFunc(out, func(a, b Instance) int { return strings.Compare(a.ActorID, b.ActorID) })
	return out
}

// sessionAddressName is how a session:<name> address names inst: its label
// when no other live session of its project shares it, else its id.
func sessionAddressName(store Store, inst Instance) string {
	label := sessionLabel(inst)
	for _, other := range liveSessionsOf(store, inst.Project) {
		if other.ActorID != inst.ActorID && sessionLabel(other) == label {
			return inst.ActorID
		}
	}
	return label
}
