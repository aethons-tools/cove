package jam

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
)

// memState is the in-memory representation of the control plane, shared by
// MemStore and PostgresStore. It owns the maps, all read methods (RLock-guarded
// and promoted to the embedding store), lock-free read/validation helpers, and
// pure apply* mutators. Persistence is the embedding store's job:
//
//   - MemStore does: Lock; validate; compute; apply (nothing persisted).
//   - PostgresStore does: Lock; validate; compute; SQL; apply (commit then cache).
//
// The apply* mutators and the compute helpers never lock and never persist; the
// caller holds mu.Lock(). Read methods take mu.RLock(). sync.RWMutex is not
// re-entrant, so a mutator that needs to read uses a lock-free helper (e.g.
// kitExists, actorByID), never a public read method.
type memState struct {
	mu        sync.RWMutex
	roles     map[ident.ID]map[string]Role // project id → name → role
	actors    map[string]Actor             // keyed by TokenHash
	dests     map[string]Destination       // keyed by Name
	specs     map[string]ModelSpec         // keyed by Name; values are owned deep copies
	aspecs    map[string]AssistantSpec     // assistant specs, keyed by Name; values are owned deep copies
	kits      map[string]Kit               // keyed by Name
	kitTrees  map[string]kittree.Tree      // kit tree sha256 → tree (kit_objects.go)
	kitBlobs  map[string][]byte            // blob sha256 → bytes
	kitDrafts map[string]KitDraft          // kit name → its open draft (kit_drafts.go)
	instances map[string]Instance          // keyed by ActorID
	projects  map[string]Project           // live projects, keyed by Name
	// removedProjects are tombstones, keyed by id (their names are free).
	removedProjects map[ident.ID]Project
	// users, connections and accounts are the identity registry, keyed by id;
	// removed entities stay (tombstones). See registry_state.go.
	users       map[ident.ID]User
	connections map[ident.ID]Connection
	accounts    map[ident.ID]Account
	// members is the project memberships: project id → user id → membership.
	members map[ident.ID]map[ident.ID]Membership
	// aliases maps a pre-registry roster human (project name → human name) to
	// the user it became (legacy_human_aliases); written only by the migration.
	aliases map[string]map[string]ident.ID
	// standing maps a declared standing session to its session id
	// (standing_sessions.go).
	standing map[standingKey]standingEntry
	// grants is the studio share grants: session id → user id → grant
	// (sharegrants.go).
	grants map[string]map[ident.ID]ShareGrant
	// pushSubs is the Web Push subscriptions by endpoint (push_subscriptions.go).
	pushSubs map[string]PushSubscription
	// appTokens is the app tokens by id, appTokenByHash their ids by hash
	// (app_tokens.go).
	appTokens      map[ident.ID]AppToken
	appTokenByHash map[string]ident.ID
	// sessionColors is each session id's color (session_colors.go); never
	// dropped, so an ended session's messages keep it.
	sessionColors map[string]string
	// pluginRevs is each plugin's latest resolution (plugin_revs.go); never
	// dropped.
	pluginRevs map[string]PluginRev
	// ended is the ended sessions' records by actor id (ended_sessions.go);
	// never dropped.
	ended map[string]Instance
	// railOrders is each person's saved rail order per section
	// (rail_orders.go).
	railOrders map[ident.ID]map[RailSection][]string
	// appScopes is each person's app scope (app_scopes.go).
	appScopes map[ident.ID]appScope
	// addedCreds is the credential names added from the Credentials page
	// (added_credentials.go).
	addedCreds map[string]bool
	// managers is the Studio Manager registry by name (managers_store.go).
	managers map[string]ManagerRecord
	// setup is the per-instance setup snapshots: actor id → part → snapshot
	// (setup_snapshot.go). Dropped with the instance.
	setup map[string]map[string]SetupSnapshot
	// records is the kept records of torn-down standing sessions, by
	// session id (session_record.go).
	records map[string]SessionRecord
	// channels is the channel registry, keyed by id (archived ones stay), and
	// chanMembers each channel's membership rows (channel_registry.go).
	channels    map[ident.ID]Channel
	chanMembers map[ident.ID][]ChannelMember
	// reads is the /app/user unread cursor on the channel log: participant →
	// channel → last-read seq (forward only).
	reads map[ident.ID]map[ident.ID]int64
	// jamContext is the Jam-wide authored session-context layer; zero = none.
	jamContext sessionctx.Layer
	// jamNotes is the Jam's operator notes (jam.yml operator-notes); "" = none.
	jamNotes string
	// specSchema records which one-time model-spec store migrations have run
	// (ModelSpecSchemaVersion); 0 = none.
	specSchema int
	// marks is the config-in-git managed marks (config_marks.go).
	marks map[ConfigKey]ConfigMark
	// configSource is the tracked config source (config_marks.go); nil = none.
	configSource *ConfigSource
	// shorts numbers the things with short ids, for a MemStore only
	// (short_ids.go); nil elsewhere.
	shorts *shortIDs
}

func newMemState() *memState {
	return &memState{
		roles:           map[ident.ID]map[string]Role{},
		actors:          map[string]Actor{},
		dests:           map[string]Destination{},
		specs:           map[string]ModelSpec{},
		aspecs:          map[string]AssistantSpec{},
		kits:            map[string]Kit{},
		kitTrees:        map[string]kittree.Tree{},
		kitBlobs:        map[string][]byte{},
		kitDrafts:       map[string]KitDraft{},
		instances:       map[string]Instance{},
		projects:        map[string]Project{},
		removedProjects: map[ident.ID]Project{},
		users:           map[ident.ID]User{},
		connections:     map[ident.ID]Connection{},
		accounts:        map[ident.ID]Account{},
		members:         map[ident.ID]map[ident.ID]Membership{},
		aliases:         map[string]map[string]ident.ID{},
		standing:        map[standingKey]standingEntry{},
		grants:          map[string]map[ident.ID]ShareGrant{},
		pushSubs:        map[string]PushSubscription{},
		appTokens:       map[ident.ID]AppToken{},
		appTokenByHash:  map[string]ident.ID{},
		sessionColors:   map[string]string{},
		pluginRevs:      map[string]PluginRev{},
		ended:           map[string]Instance{},
		railOrders:      map[ident.ID]map[RailSection][]string{},
		appScopes:       map[ident.ID]appScope{},
		addedCreds:      map[string]bool{},
		managers:        map[string]ManagerRecord{},
		setup:           map[string]map[string]SetupSnapshot{},
		records:         map[string]SessionRecord{},
		channels:        map[ident.ID]Channel{},
		chanMembers:     map[ident.ID][]ChannelMember{},
		reads:           map[ident.ID]map[ident.ID]int64{},
		marks:           map[ConfigKey]ConfigMark{},
	}
}

// ---- reads (RLock; promoted to the embedding Store) ----

// GetJamContext returns a copy of the Jam-wide authored context layer.
func (m *memState) GetJamContext() sessionctx.Layer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return sessionctx.Layer{Core: m.jamContext.Core, Leaves: slices.Clone(m.jamContext.Leaves)}
}

// GetJamNotes returns the Jam's operator notes: markdown for operators
// only, never part of any session's context.
func (m *memState) GetJamNotes() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.jamNotes
}

// ModelSpecSchema returns the recorded model-spec schema (0 = pre-COV-242).
func (m *memState) ModelSpecSchema() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.specSchema
}

// applySetJamContext replaces the cached layer. Caller holds mu.Lock().
func (m *memState) applySetJamContext(l sessionctx.Layer) {
	m.jamContext = sessionctx.Layer{Core: l.Core, Leaves: slices.Clone(l.Leaves)}
}

func (m *memState) Lookup(tokenHash string) (Actor, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.actors[tokenHash]
	return a, ok
}

func (m *memState) ListActors() []Actor {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Actor, 0, len(m.actors))
	for _, a := range m.actors {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Actor) int { return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.TokenHash, b.TokenHash)) })
	return out
}

func (m *memState) GetRole(project, name string) (Role, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.resolveProject(project)
	if !ok {
		return Role{}, false
	}
	r, ok := m.roles[p.ID][name]
	return r, ok
}

func (m *memState) ListRoles(project string) []Role {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.resolveProject(project)
	if !ok {
		return []Role{}
	}
	out := make([]Role, 0, len(m.roles[p.ID]))
	for _, r := range m.roles[p.ID] {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Role) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// ListProjects lists the project records, sorted. Roles and grants can only
// name a recorded project, so this is every project in use.
func (m *memState) ListProjects() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.projects))
	for p := range m.projects {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (m *memState) GetKit(name string) (Kit, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	k, ok := m.kits[name]
	if !ok {
		return Kit{}, false
	}
	return copyKit(k), true
}

func (m *memState) ListKits() []Kit {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Kit, 0, len(m.kits))
	for _, k := range m.kits {
		out = append(out, copyKit(k))
	}
	slices.SortFunc(out, func(a, b Kit) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (m *memState) RoleReferencingKit(name string) (string, string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.roleReferencingKit(name)
}

func (m *memState) GetInstance(actorID string) (Instance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.instances[actorID]
	return i, ok // Instance has no reference fields; value copy is a full copy
}

func (m *memState) ListInstances() []Instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Instance, 0, len(m.instances))
	for _, i := range m.instances {
		out = append(out, i)
	}
	slices.SortFunc(out, func(a, b Instance) int { return cmp.Compare(a.ActorID, b.ActorID) })
	return out
}

func (m *memState) ListDestinations() []Destination {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Destination, 0, len(m.dests))
	for _, d := range m.dests {
		out = append(out, copyDestination(d))
	}
	slices.SortFunc(out, func(a, b Destination) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// GetModelSpec returns a deep copy of the named model-spec.
func (m *memState) GetModelSpec(name string) (ModelSpec, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ms, ok := m.specs[name]
	if !ok {
		return ModelSpec{}, false
	}
	c, err := cloneModelSpec(ms)
	return c, err == nil
}

// PrincipalHeaderRules returns the named model-spec's claude provider and a
// copy of its principal.headers (plain strings, so a slice clone is deep).
func (m *memState) PrincipalHeaderRules(name string) (string, []ModelHeaderRule, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ms, ok := m.specs[name]
	if !ok {
		return "", nil, false
	}
	provider := ""
	if ms.Type == HarnessClaude && ms.Claude != nil {
		provider = ms.Claude.Provider
	}
	return provider, slices.Clone(ms.Principal.Headers), true
}

// ListModelSpecs returns deep copies of every model-spec, sorted by name.
func (m *memState) ListModelSpecs() []ModelSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ModelSpec, 0, len(m.specs))
	for _, ms := range m.specs {
		if c, err := cloneModelSpec(ms); err == nil {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b ModelSpec) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// GetAssistantSpec returns a deep copy of the named assistant spec.
func (m *memState) GetAssistantSpec(name string) (AssistantSpec, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.aspecs[name]
	if !ok {
		return AssistantSpec{}, false
	}
	c, err := cloneAssistantSpec(a)
	return c, err == nil
}

// ListAssistantSpecs returns deep copies of every assistant spec, sorted by name.
func (m *memState) ListAssistantSpecs() []AssistantSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]AssistantSpec, 0, len(m.aspecs))
	for _, a := range m.aspecs {
		if c, err := cloneAssistantSpec(a); err == nil {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b AssistantSpec) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (m *memState) Match(sub, reqPath string) (Destination, Endpoint, bool) {
	return Config{Destinations: m.ListDestinations()}.Match(sub, reqPath)
}

// GetProject finds a project by reference: its id, or its name ("" is
// DefaultProject).
func (m *memState) GetProject(ref string) (Project, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.resolveProject(ref)
	if !ok {
		return Project{}, false
	}
	return copyProject(p), true
}

// resolveProject finds a project by reference: a prj_ id, else a name ("" is
// DefaultProject). Caller holds mu.
func (m *memState) resolveProject(ref string) (Project, bool) {
	if ref == "" {
		ref = DefaultProject
	}
	if id, err := ident.Parse(ref); err == nil && id.Kind() == ident.Project {
		return m.projectByID(id)
	}
	p, ok := m.projects[ref]
	return p, ok
}

// canonicalProject is the stored form of a project reference: the project's
// id when it is known, else the reference as given. Caller holds mu.
func (m *memState) canonicalProject(ref string) string {
	if p, ok := m.resolveProject(ref); ok && p.ID != "" {
		return string(p.ID)
	}
	if ref == "" {
		return DefaultProject
	}
	return ref
}

// ---- lock-free read/validation helpers (caller holds the lock) ----

// actorByID finds the actor with the given id and returns its map key
// (TokenHash), a copy of the record, and whether it was found.
func (m *memState) actorByID(id string) (tokenHash string, a Actor, ok bool) {
	for h, rec := range m.actors {
		if rec.ID == id {
			return h, rec, true
		}
	}
	return "", Actor{}, false
}

func (m *memState) actorIDExists(id string) bool {
	_, _, ok := m.actorByID(id)
	return ok
}

func (m *memState) kitExists(name string) bool {
	_, ok := m.kits[name]
	return ok
}

func (m *memState) roleReferencingKit(name string) (string, string, bool) {
	for project, roles := range m.roles {
		for _, r := range roles {
			if r.Kit == name {
				return m.projectLabel(project), r.Name, true
			}
		}
	}
	return "", "", false
}

// projectNameOf is a project reference's name (the reference itself when
// unknown; "" is DefaultProject). Caller holds mu.
func (m *memState) projectNameOf(ref string) string {
	if p, ok := m.resolveProject(ref); ok {
		return p.Name
	}
	return orDefaultProject(ref)
}

// projectLabel is a project id's name for messages (the id when unknown).
// Caller holds mu.
func (m *memState) projectLabel(id ident.ID) string {
	if p, ok := m.projectByID(id); ok {
		return p.Name
	}
	return string(id)
}

// newProject is a fresh project record: name plus a newly minted id. Every
// path that creates a project record uses it.
func newProject(name string) Project {
	return Project{ID: ident.New(ident.Project), Name: name}
}

// requireProject resolves the project a write targets ("" means
// DefaultProject): the stored record (no copy), or — for DefaultProject only — a
// fresh record the caller must persist along with its write (created reports
// that). Any other unknown name is ErrProjectNotFound.
func (m *memState) requireProject(name string) (p Project, created bool, err error) {
	if name == "" {
		name = DefaultProject
	}
	if p, ok := m.resolveProject(name); ok && p.Status != StatusRemoved {
		return p, false, nil
	}
	if name == DefaultProject {
		return newProject(name), true, nil
	}
	return Project{}, false, fmt.Errorf("%w: %q (add the project to the config repo first)", ErrProjectNotFound, name)
}

// grantProjects resolves every project a's grants name, returning the records
// the caller must persist first (at most the materialized DefaultProject).
// It rewrites a's grants to name their projects by id.
func (m *memState) grantProjects(a *Actor) ([]Project, error) {
	var created []Project
	a.Grants = slices.Clone(a.Grants)
	for i, g := range a.Grants {
		p, isNew, err := m.requireProject(g.Project)
		if err != nil {
			return nil, err
		}
		if isNew {
			if len(created) == 0 {
				created = append(created, p)
			} else {
				p = created[0]
			}
		}
		a.Grants[i].Project = string(p.ID)
	}
	return created, nil
}

// projectReference names a role or grant that still references project, for
// RemoveProject's in-use refusal.
func (m *memState) projectReference(project string) (string, bool) {
	id := m.projects[project].ID
	if n := len(m.members[id]); n > 0 {
		return fmt.Sprintf("%d member(s)", n), true
	}
	for k := range m.standing {
		if k.project == id && k.project != "" {
			return fmt.Sprintf("standing session %s/%s (its session is still being ended)", k.role, k.name), true
		}
	}
	for name := range m.roles[id] {
		return fmt.Sprintf("role %s/%s", project, name), true
	}
	for _, inst := range m.instances {
		if inst.Phase != PhaseGone && m.canonicalProject(inst.Project) == string(id) {
			return fmt.Sprintf("live session %s", inst.ActorID), true
		}
	}
	for _, a := range m.actors {
		for _, g := range a.Grants {
			if m.canonicalProject(g.Project) == string(id) {
				return fmt.Sprintf("actor %q's grant of %s/%s", a.ID, project, g.Role), true
			}
		}
	}
	return "", false
}

// checkCreateProject validates a CreateProject. Caller holds the lock.
func (m *memState) checkCreateProject(name string) error {
	if err := checkProjectName(name); err != nil {
		return err
	}
	if _, ok := m.projects[name]; ok {
		return fmt.Errorf("%w: %q", ErrProjectExists, name)
	}
	return nil
}

// checkRemoveProject validates a RemoveProject. Caller holds the lock.
// checkRemoveProject validates a RemoveProject of a live project by name or
// id, returning its name. Caller holds the lock.
func (m *memState) checkRemoveProject(ref string) (string, error) {
	p, ok := m.resolveProject(ref)
	if !ok || p.Status == StatusRemoved || ref == "" {
		return "", fmt.Errorf("%w: %q", ErrProjectNotFound, ref)
	}
	if ref, ok := m.projectReference(p.Name); ok {
		return "", fmt.Errorf("%w: %q is referenced by %s", ErrProjectInUse, p.Name, ref)
	}
	return p.Name, nil
}

// liveProjectByID finds a live project by id (never a tombstone): what a
// write into a project requires. Caller holds mu.
func (m *memState) liveProjectByID(id ident.ID) (Project, bool) {
	p, ok := m.projectByID(id)
	if !ok || p.Status == StatusRemoved {
		return Project{}, false
	}
	return p, true
}

// backfillProjects gives every project named by a role or grant a record, so a
// store written before projects were first-class loads with no dangling
// references. Construction time only (no lock).
func (m *memState) backfillProjects() {
	add := func(name string) {
		if name == "" {
			name = DefaultProject
		}
		if _, ok := m.projects[name]; !ok {
			m.projects[name] = newProject(name)
		}
	}
	for _, a := range m.actors {
		for _, g := range a.Grants {
			if id, err := ident.Parse(g.Project); err == nil && id.Kind() == ident.Project {
				continue // an id: its project is recorded
			}
			add(g.Project)
		}
	}
}

// ---- pure apply* mutators (caller holds mu.Lock(); no persistence) ----

func (m *memState) applyPutActor(a Actor) { m.actors[a.TokenHash] = a }

func (m *memState) applyRemoveActorByID(id string) bool {
	if h, _, ok := m.actorByID(id); ok {
		delete(m.actors, h)
		return true
	}
	return false
}

func (m *memState) applyPutRole(project ident.ID, r Role) {
	if m.roles[project] == nil {
		m.roles[project] = map[string]Role{}
	}
	m.roles[project][r.Name] = r
}

func (m *memState) applyRemoveRole(project ident.ID, name string) bool {
	if _, ok := m.roles[project][name]; !ok {
		return false
	}
	delete(m.roles[project], name)
	return true
}

// nextKitVersion returns the next version number for a kit (max existing + 1).
func nextKitVersion(k Kit) int {
	next := 0
	for _, v := range k.VersionNumbers() {
		next = max(next, v)
	}
	return next + 1
}

// applySetKitSource replaces the kit's tracked source (nil clears it).
func (m *memState) applySetKitSource(name string, src *KitSource) {
	k := m.kits[name]
	k.Source = copyKitSource(src)
	m.kits[name] = k
}

func (m *memState) applyPinKit(name string, version int) {
	k := m.kits[name]
	k.Current = version
	m.kits[name] = k
}

func (m *memState) applyRemoveKit(name string) bool {
	if _, ok := m.kits[name]; !ok {
		return false
	}
	delete(m.kits, name)
	delete(m.kitDrafts, name) // a kit's draft goes with it
	return true
}

func (m *memState) applyPutInstance(i Instance) {
	m.instances[i.ActorID] = i
	m.shorts.assign(ident.ID(i.ActorID), ident.Session)
}

func (m *memState) applyRemoveInstance(actorID string) bool {
	if _, ok := m.instances[actorID]; !ok {
		return false
	}
	delete(m.instances, actorID)
	delete(m.setup, actorID)
	return true
}

// applyAdvanceCommitCursor moves the instance's CommitSeq (the ordering key)
// and CommitCursor (the id echo, kept in lockstep) to upToSeq/upToID iff
// upToSeq is forward of the current CommitSeq; returns the (possibly
// unchanged) instance and whether the actor exists. Caller holds the write
// lock.
func (m *memState) applyAdvanceCommitCursor(actorID, upToID string, upToSeq int64) (Instance, bool) {
	i, ok := m.instances[actorID]
	if !ok {
		return Instance{}, false
	}
	if upToSeq > i.CommitSeq {
		i.CommitSeq = upToSeq
		i.CommitCursor = upToID
		m.instances[actorID] = i
	}
	return i, true
}

func (m *memState) applyPutDestination(d Destination) { m.dests[d.Name] = copyDestination(d) }

func (m *memState) applyRemoveDestination(name string) bool {
	if _, ok := m.dests[name]; !ok {
		return false
	}
	delete(m.dests, name)
	return true
}

// applyPutModelSpec caches ms, which the caller has already deep-copied
// (prepareModelSpec). Caller holds mu.Lock().
func (m *memState) applyPutModelSpec(ms ModelSpec) { m.specs[ms.Name] = ms }

// checkRemoveModelSpec validates a RemoveModelSpec: the spec exists and no
// role resolves to it (an unbound role resolves to DefaultModelSpec). Caller
// holds the lock.
func (m *memState) checkRemoveModelSpec(name string) error {
	if _, ok := m.specs[name]; !ok {
		return fmt.Errorf("model-spec %q not found", name)
	}
	for _, project := range slices.Sorted(maps.Keys(m.roles)) {
		for _, role := range slices.Sorted(maps.Keys(m.roles[project])) {
			if m.roles[project][role].ModelSpecName() == name {
				return fmt.Errorf("%w: %q is bound to role %s/%s", ErrModelSpecInUse, name, m.projectLabel(project), role)
			}
		}
	}
	return nil
}

func (m *memState) applyRemoveModelSpec(name string) bool {
	if _, ok := m.specs[name]; !ok {
		return false
	}
	delete(m.specs, name)
	return true
}

// applyPutAssistantSpec caches a, which the caller has already deep-copied
// (prepareAssistantSpec). Caller holds mu.Lock().
func (m *memState) applyPutAssistantSpec(a AssistantSpec) { m.aspecs[a.Name] = a }

// checkRemoveAssistantSpec validates a RemoveAssistantSpec: the spec exists
// and no model-spec names it. Caller holds the lock.
func (m *memState) checkRemoveAssistantSpec(name string) error {
	if _, ok := m.aspecs[name]; !ok {
		return fmt.Errorf("assistant spec %q not found", name)
	}
	if users := m.assistantSpecUsers(name); len(users) > 0 {
		return fmt.Errorf("%w: %q is named by model-spec %s", ErrAssistantSpecInUse, name, users[0])
	}
	return nil
}

// assistantSpecUsers are the model-specs naming assistant spec name, sorted.
// Caller holds the lock.
func (m *memState) assistantSpecUsers(name string) []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(m.specs)) {
		if m.specs[n].Assistant == name {
			out = append(out, n)
		}
	}
	return out
}

// AssistantSpecUsers lists the model-specs naming assistant spec name, sorted.
func (m *memState) AssistantSpecUsers(name string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.assistantSpecUsers(name)
}

func (m *memState) applyRemoveAssistantSpec(name string) bool {
	if _, ok := m.aspecs[name]; !ok {
		return false
	}
	delete(m.aspecs, name)
	return true
}

// prepareModelSpec checks a PutModelSpec's key and returns the owned copy to
// persist and cache.
func prepareModelSpec(ms ModelSpec) (ModelSpec, error) {
	if ms.Name == "" {
		return ModelSpec{}, fmt.Errorf("model-spec name is required")
	}
	return cloneModelSpec(ms)
}

func (m *memState) applyPutProject(p Project) { m.projects[p.Name] = p }

// applyRemoveProject tombstones a live project: it leaves the live set (its
// name is free) and its channels are archived.
func (m *memState) applyRemoveProject(name string) {
	p, ok := m.projects[name]
	if !ok {
		return
	}
	delete(m.projects, name)
	if p.ID == "" {
		return
	}
	m.applyArchiveProjectChannels(p.ID)
	p.Status = StatusRemoved
	m.removedProjects[p.ID] = p
}

// applyRenameProject moves live project p to name.
func (m *memState) applyRenameProject(p Project, name string) {
	delete(m.projects, p.Name)
	p.Name = name
	m.projects[name] = p
}

// checkRenameProject validates renaming project ref to name: it is live and
// not the default project, and name is a free, valid project name (never
// DefaultProject, which "" means). Caller holds mu.
func (m *memState) checkRenameProject(ref, name string) (Project, error) {
	p, ok := m.resolveProject(ref)
	if !ok || p.Status == StatusRemoved {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectNotFound, ref)
	}
	if p.Name == DefaultProject || name == DefaultProject {
		return Project{}, fmt.Errorf("%w: the %q project can't be renamed, nor another renamed to it", ErrInvalidName, DefaultProject)
	}
	if err := checkProjectName(name); err != nil {
		return Project{}, err
	}
	if _, taken := m.projects[name]; taken && name != p.Name {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectExists, name)
	}
	return p, nil
}

// checkNotListedByRepo refuses removing p in Jam while a config-repo
// project's accept-sessions-from lists it: the plan that merges the removal
// would be refused anyway, so the save fails early. Caller holds mu.
func (m *memState) checkNotListedByRepo(p Project) error {
	for _, n := range slices.Sorted(maps.Keys(m.projects)) {
		if _, managed := m.marks[ConfigKey{ConfigKindProject, n}]; managed && n != p.Name &&
			slices.Contains(m.projects[n].AcceptSessionsFrom, string(p.ID)) {
			return fmt.Errorf("%w: %q is listed by config-repo project %s's accept-sessions-from", ErrProjectInUse, p.Name, n)
		}
	}
	return nil
}

// ---- pure compute helpers for aggregate (doc) edits ----

// upsertGrant returns a with g upserted by (project, role); g.Project is
// already the project's id.
func upsertGrant(a Actor, g Grant) Actor {
	for i := range a.Grants {
		if a.Grants[i].Project == g.Project && a.Grants[i].Role == g.Role {
			a.Grants[i] = g
			return a
		}
	}
	a.Grants = append(a.Grants, g)
	return a
}

// removeGrantFrom returns a with the (project, role) grant removed, and whether
// it was present; project is the project's id.
func removeGrantFrom(a Actor, project, role string) (Actor, bool) {
	kept := a.Grants[:0]
	found := false
	for _, g := range a.Grants {
		if g.Project == project && g.Role == role {
			found = true
			continue
		}
		kept = append(kept, g)
	}
	a.Grants = kept
	return a, found
}

func setEscalation(p Project, category string, tiers []EscalationTier) Project {
	if category == "" {
		p.Escalation = tiers
		return p
	}
	if p.EscalationByCategory == nil {
		p.EscalationByCategory = map[string][]EscalationTier{}
	}
	p.EscalationByCategory[category] = tiers
	return p
}

// setProjectContext returns p with its authored context and resources replaced.
func setProjectContext(p Project, l sessionctx.Layer, rs []sessionctx.Resource) Project {
	p.Context = sessionctx.Layer{Core: l.Core, Leaves: slices.Clone(l.Leaves)}
	p.Resources = slices.Clone(rs)
	return p
}

// ---- copy helpers (defensive copies for reads) ----

// copyDestination deep-copies d's endpoints (their header specs and
// AllowPaths) and Env, so a store's copy never aliases a caller's, and
// normalizes it: a lone unnamed endpoint is named after the destination.
func copyDestination(d Destination) Destination {
	if d.Endpoints != nil {
		eps := make([]Endpoint, len(d.Endpoints))
		for i, e := range d.Endpoints {
			eps[i] = copyEndpoint(e)
		}
		d.Endpoints = eps
	}
	d.Env = maps.Clone(d.Env)
	d.normalize()
	return d
}

// copyEndpoint deep-copies e's header specs and AllowPaths.
func copyEndpoint(e Endpoint) Endpoint {
	if e.IdentityInSpec != nil {
		in := *e.IdentityInSpec
		in.Prefixes = slices.Clone(in.Prefixes)
		e.IdentityInSpec = &in
	}
	if e.ApplySpec != nil {
		out := *e.ApplySpec
		e.ApplySpec = &out
	}
	e.AllowPaths = slices.Clone(e.AllowPaths)
	return e
}

// checkKitDocs validates a PutKitDocs batch before anything is written.
func checkKitDocs(kits []Kit) error {
	for _, k := range kits {
		if k.Name == "" {
			return fmt.Errorf("kit name is required")
		}
	}
	return nil
}

func copyKit(k Kit) Kit {
	out := Kit{Name: k.Name, Current: k.Current, Versions: maps.Clone(k.Versions), Trees: maps.Clone(k.Trees),
		Broken: maps.Clone(k.Broken), Legacy: maps.Clone(k.Legacy), Source: copyKitSource(k.Source)}
	if k.Meta != nil {
		out.Meta = make(map[int]KitVersionMeta, len(k.Meta))
		for v, m := range k.Meta {
			out.Meta[v] = copyKitMeta(m)
		}
	}
	return out
}

func copyKitSource(s *KitSource) *KitSource {
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

func copyKitMeta(m KitVersionMeta) KitVersionMeta {
	m.Source = copyKitSource(m.Source)
	if m.Parent != nil {
		p := *m.Parent
		m.Parent = &p
	}
	return m
}

// copyHumans returns a deep copy of hs: the slice plus each Human's Delivery
// and Identity sub-slices, so a returned Human's sub-slices can't alias the
// store's state.
func copyHumans(hs []Human) []Human {
	out := append([]Human(nil), hs...)
	for i := range out {
		out[i].Delivery = append([]DeliveryProfile(nil), out[i].Delivery...)
		out[i].Identity = append([]OIDCIdentity(nil), out[i].Identity...)
	}
	return out
}

func copyProject(p Project) Project {
	p.Context.Leaves = slices.Clone(p.Context.Leaves)
	p.Resources = slices.Clone(p.Resources)
	p.Roster.Humans = copyHumans(p.Roster.Humans)
	p.Roster.Channels = append([]RosterChannel(nil), p.Roster.Channels...)
	p.Escalation = append([]EscalationTier(nil), p.Escalation...)
	for i := range p.Escalation {
		p.Escalation[i].Targets = append([]string(nil), p.Escalation[i].Targets...)
	}
	if p.EscalationByCategory != nil {
		mm := make(map[string][]EscalationTier, len(p.EscalationByCategory))
		for cat, tiers := range p.EscalationByCategory {
			cp := append([]EscalationTier(nil), tiers...)
			for i := range cp {
				cp[i].Targets = append([]string(nil), cp[i].Targets...)
			}
			mm[cat] = cp
		}
		p.EscalationByCategory = mm
	}
	p.Requisitioner = copyRequisitioner(p.Requisitioner)
	p.Repos = slices.Clone(p.Repos)
	p.AcceptSessionsFrom = slices.Clone(p.AcceptSessionsFrom)
	p.Books.Importers = slices.Clone(p.Books.Importers)
	if p.TeamSite != nil {
		ts := *p.TeamSite
		p.TeamSite = &ts
	}
	return p
}

// grantNotFoundErr / actorNotFoundErr keep the MemStore/PostgresStore error
// wording identical (the conformance suite checks that mutators error, not the
// exact text, but keeping one source avoids drift).
func actorNotFoundErr(id string) error { return fmt.Errorf("actor %q not found", id) }

// normalizeAcceptSessionsFrom checks an accept-sessions-from list's syntax:
// each entry (trimmed) is "*", a project id or a valid project name, listed
// once. An empty list comes back nil.
func normalizeAcceptSessionsFrom(from []string) ([]string, error) {
	var out []string
	for i, e := range from {
		e = strings.TrimSpace(e)
		if e != "*" && !isProjectID(e) {
			if err := checkProjectName(e); err != nil {
				return nil, fmt.Errorf("accept-sessions-from[%d]: %w", i, err)
			}
		}
		if slices.Contains(out, e) {
			return nil, fmt.Errorf("accept-sessions-from lists %s twice", e)
		}
		out = append(out, e)
	}
	return out, nil
}

// isProjectID reports whether ref parses as a project id.
func isProjectID(ref string) bool {
	id, err := ident.Parse(ref)
	return err == nil && id.Kind() == ident.Project
}

// resolveAcceptSessionsFrom is the stored form of project self's
// accept-sessions-from: "*", or each project by id, so a project that later
// takes a listed project's freed name gains nothing. A name must be a live
// project's. An id is kept as is, even one no project holds (a removed
// project's, as a config repo exports it): ids are never reused, so it
// grants nothing, and a stale entry doesn't block saving the rest. self and
// a project listed twice (by name and id) are refused. Caller holds mu.
func (m *memState) resolveAcceptSessionsFrom(self ident.ID, from []string) ([]string, error) {
	from, err := normalizeAcceptSessionsFrom(from)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range from {
		if e != "*" && !isProjectID(e) {
			p, ok := m.resolveProject(e)
			if !ok {
				return nil, fmt.Errorf("accept-sessions-from: %w: %q", ErrProjectNotFound, e)
			}
			e = string(p.ID)
		}
		if e == string(self) {
			return nil, fmt.Errorf("accept-sessions-from lists the project itself (%s)", m.acceptSessionsFromLabel(e))
		}
		if slices.Contains(out, e) {
			return nil, fmt.Errorf("accept-sessions-from lists %s twice", m.acceptSessionsFromLabel(e))
		}
		out = append(out, e)
	}
	return out, nil
}

// acceptSessionsFromLabel is a stored accept-sessions-from entry as shown:
// a live project's name, else the entry itself ("*", or a removed or
// unknown project's id). Caller holds mu.
func (m *memState) acceptSessionsFromLabel(e string) string {
	if !isProjectID(e) {
		return e
	}
	if p, ok := m.projectByID(ident.ID(e)); ok && p.Status != StatusRemoved {
		return p.Name
	}
	return e
}

// prepareSetAcceptSessionsFrom validates SetAcceptSessionsFrom: the project
// (DefaultProject materializes) and the list. It returns the project to
// write. Caller holds mu.
func (m *memState) prepareSetAcceptSessionsFrom(project string, from []string) (Project, error) {
	p, _, err := m.requireProject(project)
	if err != nil {
		return Project{}, err
	}
	if from, err = m.resolveAcceptSessionsFrom(p.ID, from); err != nil {
		return Project{}, err
	}
	p = copyProject(p)
	p.AcceptSessionsFrom = from
	return p, nil
}

// normalizeImporters checks a books.importers list's syntax: each role name
// (trimmed) non-empty and listed once. An empty list comes back nil.
func normalizeImporters(roles []string) ([]string, error) {
	var out []string
	for i, r := range roles {
		r = strings.TrimSpace(r)
		if r == "" {
			return nil, fmt.Errorf("books.importers[%d] is empty", i)
		}
		if slices.Contains(out, r) {
			return nil, fmt.Errorf("books.importers lists %s twice", r)
		}
		out = append(out, r)
	}
	return out, nil
}

// checkImporters refuses a books.importers entry that isn't a role of
// project p. Caller holds mu.
func (m *memState) checkImporters(p Project, roles []string) error {
	for _, r := range roles {
		if _, ok := m.roles[p.ID][r]; !ok {
			return fmt.Errorf("books.importers: %s is not a role of project %s", r, p.Name)
		}
	}
	return nil
}

// prepareSetProjectBooks validates SetProjectBooks: the project (a live
// one) and its importers, each a role of the project. It returns the
// project to write. Caller holds mu.
func (m *memState) prepareSetProjectBooks(project string, b ProjectBooks) (Project, error) {
	p, ok := m.resolveProject(project)
	if !ok || p.Status == StatusRemoved {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	roles, err := normalizeImporters(b.Importers)
	if err != nil {
		return Project{}, err
	}
	if err := m.checkImporters(p, roles); err != nil {
		return Project{}, err
	}
	p = copyProject(p)
	p.Books = ProjectBooks{Importers: roles}
	return p, nil
}

// checkProjectName validates a project name: required, and no "/" (project
// names appear in paths and project/role keys).
func checkProjectName(name string) error {
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	if id, err := ident.Parse(name); err == nil && id.Kind() == ident.Project {
		return fmt.Errorf("%w: project name %q looks like a project id", ErrInvalidName, name)
	}
	if strings.Contains(name, "/") {
		return fmt.Errorf("%w: project name %q may not contain \"/\"", ErrInvalidName, name)
	}
	if name == "*" {
		return fmt.Errorf("%w: project name %q is accept-sessions-from's every-project entry", ErrInvalidName, name)
	}
	return nil
}
