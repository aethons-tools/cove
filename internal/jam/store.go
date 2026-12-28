package jam

import (
	"errors"

	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
)

// ErrNotFound reports that a named record (e.g. a kit) does not exist.
var ErrNotFound = errors.New("not found")

// Store records enrolled actors (by token hash), roles (by project+name), and the
// destination table, and the model-spec table.
type Store interface {
	RegistryStore
	StandingSessionStore
	ChannelStore
	ShareGrantStore
	PushSubscriptionStore
	AppTokenStore
	SessionColorStore
	EndedSessionStore
	RailOrderStore
	UserPrefStore
	ScopeStore
	AddedCredentialStore
	ManagerStore
	SetupSnapshotStore
	SessionRecordStore
	PluginRevStore
	ShortIDStore

	AddActor(a Actor) error // error if the id already exists or a grant names an unknown project
	Lookup(tokenHash string) (Actor, bool)
	RemoveActor(id string) error
	ListActors() []Actor

	AddGrant(actorID string, g Grant) error // upsert by (project,role); error if actor or project absent
	RemoveGrant(actorID, project, role string) error

	PutRole(project string, r Role) error // upsert; ErrProjectNotFound for an unknown project
	GetRole(project, name string) (Role, bool)
	RemoveRole(project, name string) error
	ListRoles(project string) []Role

	// CreateProject records a new, empty project (ErrProjectExists if present).
	// RemoveProject deletes one, refusing with ErrProjectInUse while a role or
	// grant references it. ListProjects lists the records. Project-scoped
	// writes (roles, grants, roster, escalation, chat service) require the
	// project to exist, except DefaultProject, which they materialize.
	CreateProject(name string) error
	RemoveProject(name string) error
	// RenameProject renames a live project (by name or id): one record
	// changes, as everything refers to it by id. ErrProjectExists for a taken
	// name; the default project is never renamed.
	RenameProject(ref, name string) error
	ListProjects() []string

	// PushKit records config as the next version: a one-file tree (kit.yml),
	// without the push-time checks — seeding and tests; operator pushes go
	// through jam.PushKitFiles.
	PushKit(name, config string) (int, error)
	// PushKitVersion records tree as the kit's next version (current), with
	// meta and, when track is non-nil, the tracked source. objs are written
	// in the same transaction; tree must be among them or already stored, and
	// a tree whose blobs are neither, or a blob that is not its sha256, refuses
	// the call with nothing written.
	PushKitVersion(name, tree string, objs KitObjects, meta KitVersionMeta, track *KitSource) (int, error)
	// SetKitSource sets (or, when nil, clears) a kit's tracked source;
	// ErrNotFound for an unknown kit.
	SetKitSource(name string, src *KitSource) error
	// PutKitDocs replaces each named kit's whole doc (versions, meta, source,
	// current) in one atomic step: every kit is written or none is. An empty
	// name refuses the whole call. The store does not enforce version
	// immutability; the caller (jam) owns that, building each doc from copyKit
	// of the current one plus new versions. objs (the trees and blobs the
	// docs reference) are written in the same step; a doc naming a tree that
	// is neither written nor stored refuses the call.
	PutKitDocs(kits []Kit, objs KitObjects) error
	GetKit(name string) (Kit, bool)
	// KitTree and KitBlob read a stored tree or blob by sha256 (copies).
	KitTree(sha string) (kittree.Tree, bool)
	KitBlob(sha string) ([]byte, bool)
	// GCKitObjects deletes the trees no kit version or draft references and the blobs
	// no remaining tree names, reporting how many of each went.
	GCKitObjects() (KitGC, error)
	// GetKitDraft, PutKitDraft and RemoveKitDraft hold the kits' drafts, at
	// most one per kit (kit_drafts.go). PutKitDraft upserts d with objs in
	// one atomic step: d.Kit must exist (ErrNotFound) with version d.Base,
	// objs must pass the file rules (a draft may lack kit.yml), and d.Tree
	// must be written or stored. RemoveKitDraft wraps ErrNotFound when there
	// is no draft; RemoveKit (and a config apply's RemoveKits) drops the
	// kit's draft. A draft's tree is referenced for GCKitObjects. Drafts are
	// never in ExportConfig.
	GetKitDraft(kit string) (KitDraft, bool)
	PutKitDraft(d KitDraft, objs KitObjects) error
	RemoveKitDraft(kit string) error
	PinKit(name string, version int) error
	ListKits() []Kit
	RemoveKit(name string) error
	RoleReferencingKit(name string) (project, role string, ok bool)

	PutInstance(i Instance) error
	GetInstance(actorID string) (Instance, bool)
	ListInstances() []Instance
	RemoveInstance(actorID string) error
	AdvanceCommitCursor(actorID, upToID string, upToSeq int64) (Instance, error) // monotonic forward on upToSeq; no-op if upToSeq <= current CommitSeq; error if actor absent

	AddDestination(d Destination) error
	RemoveDestination(name string) error
	ListDestinations() []Destination
	// Match is the endpoint that serves reqPath on the host sub names ("" for
	// the Jam host), and its destination (Config.Match).
	Match(sub, reqPath string) (Destination, Endpoint, bool)
	// PutModelSpec upserts a model-spec by name (validation is the caller's:
	// see ValidateModelSpec); GetModelSpec / ListModelSpecs return copies, the
	// list sorted by name; RemoveModelSpec errors for an absent name and
	// refuses with ErrModelSpecInUse while a role resolves to it.
	PutModelSpec(m ModelSpec) error
	GetModelSpec(name string) (ModelSpec, bool)
	// PrincipalHeaderRules returns a copy of the named model-spec's
	// principal.headers and its claude provider ("" without a claude body) —
	// the broker's per-request read, without copying the whole spec.
	PrincipalHeaderRules(name string) (provider string, rules []ModelHeaderRule, ok bool)
	ListModelSpecs() []ModelSpec
	RemoveModelSpec(name string) error
	// PutAssistantSpec upserts an assistant spec by name (validation is the
	// caller's: see ValidateAssistantSpec); GetAssistantSpec /
	// ListAssistantSpecs return copies, the list sorted by name;
	// RemoveAssistantSpec errors for an absent name and refuses with
	// ErrAssistantSpecInUse while a model-spec names it.
	PutAssistantSpec(a AssistantSpec) error
	GetAssistantSpec(name string) (AssistantSpec, bool)
	ListAssistantSpecs() []AssistantSpec
	RemoveAssistantSpec(name string) error
	// ExportConfig snapshots the config aggregates (actors, roles, kits,
	// destinations, model-specs, assistant specs, projects); it never reads
	// instances or unread cursors.
	ExportConfig() ConfigSnapshot
	// configSnapshot is ExportConfig sharing the stored blob slices: the
	// read-only input of in-process scratch state (planner, drift, export
	// tree), never handed out.
	configSnapshot() ConfigSnapshot
	// ImportConfig restores a snapshot into an EMPTY store, fail-closed: it
	// returns ErrConfigNotEmpty (writing nothing) if any config aggregate has
	// entries, or ErrUnsupportedConfigVersion for a bad version.
	ImportConfig(s ConfigSnapshot) error

	GetProject(name string) (Project, bool)
	SetEscalationPolicy(project, category string, tiers []EscalationTier) error
	// SetChatService sets project's chat service to a connection, by id or
	// name, or by chat kind for its implicit connection ("" clears).
	SetChatService(project, ref string) error
	// SetAcceptSessionsFrom replaces project's accept-sessions-from list:
	// project names or ids, or "*" (empty: no other project's sessions).
	SetAcceptSessionsFrom(project string, from []string) error
	// SetProjectBooks replaces project's books settings: its writers
	// and reviewer (roles of the project) and its approvers.
	SetProjectBooks(project string, b ProjectBooks) error
	// CheckProjectBooks is the error SetProjectBooks would refuse b with,
	// without writing it.
	CheckProjectBooks(project string, b ProjectBooks) error
	// SetProjectWork replaces project's work block: its key prefix ("" =
	// none), which no other project has. Whether another project's units
	// have keys with it is CheckKeyPrefix's.
	SetProjectWork(project string, w ProjectWork) error
	// SetProjectRequisitioner replaces project's requisitioner block (nil
	// removes it), unchecked: SetRequisitioner checks it first.
	SetProjectRequisitioner(project string, r *ProjectRequisitioner) error
	// SetProjectContext replaces a project's authored session context and
	// resources (ErrProjectNotFound for an unknown project).
	SetProjectContext(project string, l sessionctx.Layer, rs []sessionctx.Resource) error
	// GetJamContext / SetJamContext read and replace the Jam-wide authored
	// session-context layer; an empty layer clears it.
	GetJamContext() sessionctx.Layer
	SetJamContext(l sessionctx.Layer) error
	// GetJamNotes reads the Jam's operator notes (written only by a config
	// apply: ConfigWrite.JamNotes).
	GetJamNotes() string
	// ModelSpecSchema / SetModelSpecSchema read and record which one-time
	// model-spec store migrations have run (ModelSpecSchemaVersion; 0 = none,
	// a store written before COV-242). See MigrateModelSpecs.
	ModelSpecSchema() int
	SetModelSpecSchema(v int) error

	// ListConfigMarks lists the config-in-git managed marks, sorted by kind,
	// then name. ApplyConfig writes one config apply's whole set: every
	// record or none.
	ListConfigMarks() []ConfigMark
	ApplyConfig(w ConfigWrite) error
	// GetConfigSource / SetConfigSource read and replace the Jam's tracked
	// config source (nil clears). ApplyConfig also writes it, with the apply
	// (ConfigWrite.ConfigSource).
	GetConfigSource() (ConfigSource, bool)
	SetConfigSource(src *ConfigSource) error
}
