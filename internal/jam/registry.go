package jam

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/ident"
)

// Status is a registry entity's lifecycle state. Removal is a tombstone: a
// removed entity keeps its id and still resolves (for history), but no name,
// login or account lookup finds it, and its name is free for a new entity.
type Status string

const (
	StatusLive    Status = "live"
	StatusRemoved Status = "removed"
)

// User is a person registered with Jam who talks to agents (as opposed to an
// operator, who configures Jam). Users are Jam-wide. Logins are admin
// OperatorIDs (OIDC sub, or "local"); OIDC binds browser identities.
type User struct {
	ID     ident.ID       `json:"id"`
	Name   string         `json:"name"`
	Status Status         `json:"status"`
	Logins []string       `json:"logins,omitempty"`
	OIDC   []OIDCIdentity `json:"oidc,omitempty"`
	// OperatorNotes is free markdown for operators only.
	OperatorNotes string `json:"operator_notes,omitempty"`
}

// Connection is one configured instance of an external service (a Linear
// workspace, a Discord bot). CredName names the credential Jam uses for it;
// the value never enters the registry.
type Connection struct {
	ID       ident.ID `json:"id"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	CredName string   `json:"cred_name,omitempty"`
	// WebhookCred names the credential holding the tracker webhooks'
	// signing secret (requisitioner.md#webhooks-and-the-backstop-poll); "" = no webhooks.
	WebhookCred string `json:"webhook_cred,omitempty"`
	Status      Status `json:"status"`
	// OperatorNotes is free markdown for operators only.
	OperatorNotes string `json:"operator_notes,omitempty"`
}

// ConnectionKinds are the services a connection may be.
var ConnectionKinds = []string{"linear", "discord", "github", "gitlab", AccessKind}

// RoomKinds are the connection kinds a room may bind: every kind but
// cloudflare-access, which only reads a project's team site.
var RoomKinds = []string{"linear", "discord", "github", "gitlab"}

// AccessKind is the connection kind whose credential holds a Cloudflare
// Access service token, <client id>:<client secret>: a project's team-site
// connection.
const AccessKind = "cloudflare-access"

// TrackerKinds are the connection kinds a Requisitioner's tracker may be.
var TrackerKinds = []string{"linear", "github", "gitlab"}

// TrackerConnection is the tracker connection ticket bindings, room refs
// and @-handles default to: the github or gitlab tracker serve resolved
// (recorded by SetTrackerRepo) when it is a live connection of store, else
// the linear one, else the github one, else the gitlab one.
func TrackerConnection(store Store) (Connection, bool) {
	var resolved Connection
	trackerRepos.Range(func(k, _ any) bool {
		c, ok := store.GetConnection(k.(ident.ID))
		if ok && c.Status == StatusLive && keyedKind(c.Kind) {
			resolved = c
			return false
		}
		return true
	})
	if resolved.ID != "" {
		return resolved, true
	}
	for _, k := range TrackerKinds {
		if c, ok := store.ConnectionOfKind(k); ok {
			return c, true
		}
	}
	return Connection{}, false
}

// TrackerFor is the tracker connection a project's tickets are on, by
// project id (ok=false: the project has none).
type TrackerFor func(project ident.ID) (ident.ID, bool)

// projectTrackers holds each project's tracker connection, as serve's
// per-project tracker lookup holds it (SetProjectTracker), by project id.
var projectTrackers sync.Map // ident.ID → ident.ID

// SetProjectTracker records conn as project's (by id, or name) tracker
// connection ("" forgets it). Serve sets it for each project its tracker
// lookup holds.
func SetProjectTracker(project, conn ident.ID) {
	if conn == "" {
		projectTrackers.Delete(project)
		return
	}
	projectTrackers.Store(project, conn)
}

// ProjectTracker is project's (by id) tracker connection: the one serve set
// for it (SetProjectTracker, by id, or by name while the project didn't
// exist), when it is a live connection of store. A project serve set none
// for has none, while serve set one for any project; while it set none at all
// (no Requisitioner), every project's is TrackerConnection.
func ProjectTracker(store Store, project ident.ID) (Connection, bool) {
	set := false
	var conn ident.ID
	projectTrackers.Range(func(k, v any) bool {
		set = true
		if id, ok := ProjectIDOf(store, string(k.(ident.ID))); k.(ident.ID) == project || ok && id == project {
			conn = v.(ident.ID)
			return false
		}
		return true
	})
	if !set {
		return TrackerConnection(store)
	}
	c, ok := store.GetConnection(conn)
	if conn == "" || !ok || c.Status != StatusLive {
		return Connection{}, false
	}
	return c, true
}

// trackerRepos holds the repo (github) or project (gitlab) each keyed
// tracker connection serve resolved is on (requisitioner.github.repo,
// requisitioner.gitlab.project), by connection id.
var trackerRepos sync.Map // ident.ID → string

// SetTrackerRepo records that github or gitlab tracker connection conn is on
// repo ("owner/name", or a GitLab project's full path "group/sub/name"; ""
// forgets it). Serve sets it once it resolves the Requisitioner's
// connection: only that repo's or project's issues are deliverable, so a
// binding to, or a ticket on, any other is refused (ticketkey.ErrOtherRepo).
func SetTrackerRepo(conn ident.ID, repo string) {
	if repo == "" {
		trackerRepos.Delete(conn)
		return
	}
	trackerRepos.Store(conn, strings.ToLower(repo))
}

// onTrackerRepo reports whether canonical github or gitlab key
// ("path#<n>") is on conn's repo or project (true when none is recorded for
// conn: nothing to scope by).
func onTrackerRepo(conn ident.ID, key string) bool {
	repo, ok := trackerRepos.Load(conn)
	if !ok {
		return true
	}
	path, _, found := strings.Cut(key, "#")
	return found && path == repo.(string)
}

// Account is an identity on a connection's service. ServiceUID is the
// service's immutable user id; Handle its mention handle; either may be
// learned later, but one is required. An account with no UserID is an
// external sender not (yet) linked to a Jam user.
type Account struct {
	ID           ident.ID `json:"id"`
	ConnectionID ident.ID `json:"connection_id"`
	ServiceUID   string   `json:"service_uid,omitempty"`
	Handle       string   `json:"handle,omitempty"`
	Label        string   `json:"label,omitempty"`
	UserID       ident.ID `json:"user_id,omitempty"`
	Status       Status   `json:"status"`
}

// Membership makes a user a member of a project. Delivery holds the user's
// per-project delivery addresses (Service and Address; the service account
// itself is an Account).
type Membership struct {
	ProjectID ident.ID          `json:"project_id"`
	UserID    ident.ID          `json:"user_id"`
	Delivery  []DeliveryProfile `json:"delivery,omitempty"`
}

// Entry is what Resolve knows about any id: enough to render it.
type Entry struct {
	ID     ident.ID
	Kind   ident.Kind
	Name   string
	Status Status
}

// Label renders the entry for people: its name, marked when removed (or, for
// a channel, archived).
func (e Entry) Label() string {
	switch e.Status {
	case StatusRemoved, StatusArchived:
		return e.Name + " (" + string(e.Status) + ")"
	}
	return e.Name
}

// ErrAccountLinked refuses binding a service identity (a tracker handle, a
// Discord user id) that already belongs to another user.
var ErrAccountLinked = errors.New("account is linked to another user")

var (
	ErrInvalidName        = errors.New("invalid name")
	ErrNameTaken          = errors.New("name already in use")
	ErrLoginTaken         = errors.New("login already bound to another user")
	ErrIdentityTaken      = errors.New("oidc identity already bound to another user")
	ErrUserNotFound       = errors.New("user not found")
	ErrConnectionNotFound = errors.New("connection not found")
	ErrAccountNotFound    = errors.New("account not found")
	ErrConnectionInUse    = errors.New("connection is still referenced")
	ErrRemoved            = errors.New("entity has been removed")
	ErrMembershipNotFound = errors.New("membership not found")
)

// ValidateEntityName checks a registry name. Names are labels addressed as
// "<kind>:<name>" (and "chat:<a>,<b>", "ticket:<connection>/<key>"), so they
// exclude whitespace, address and glob metacharacters, and anything that
// parses as an id — every edge accepts "a name or an id", which must not be
// ambiguous.
func ValidateEntityName(name string) error {
	if name == "" || len(name) > 64 {
		return fmt.Errorf("%w: %q must be 1-64 characters", ErrInvalidName, name)
	}
	if strings.ContainsAny(name, ":,*?[]\\/ \t\r\n") {
		return fmt.Errorf("%w: %q must not contain whitespace or any of : , * ? [ ] \\ /", ErrInvalidName, name)
	}
	if _, err := ident.Parse(name); err == nil {
		return fmt.Errorf("%w: %q looks like an id", ErrInvalidName, name)
	}
	return nil
}

// Directory is the registry's read side: resolve any id for display, and map
// names, logins and service identities to live entities.
type Directory interface {
	// Resolve finds any registry id, removed ones included.
	Resolve(id ident.ID) (Entry, bool)
	// LookupName finds the live entity of kind k named name (User and
	// Connection in this slice).
	LookupName(k ident.Kind, name string) (ident.ID, bool)
	UserByLogin(login string) (User, bool)
	UserByOIDC(issuer, subject string) (User, bool)
	AccountByUID(conn ident.ID, uid string) (Account, bool)
	AccountByHandle(conn ident.ID, handle string) (Account, bool)
	IsMember(project, user ident.ID) bool
	// LegacyHumanAlias maps a pre-registry roster human (project name, human
	// name) to the user it became. Frozen at migration; read-only.
	LegacyHumanAlias(project, name string) (ident.ID, bool)
}

// RegistryStore is the Store's registry: users, connections and accounts.
// Create* mint the id when it is empty. Get* include removed entities; List*
// return live ones sorted by name (accounts: by id). Returned values are copies.
type RegistryStore interface {
	Directory

	CreateUser(u User) (User, error)
	RenameUser(id ident.ID, name string) error
	SetUserLogins(id ident.ID, logins []string) error
	SetUserOIDC(id ident.ID, ids []OIDCIdentity) error
	// RemoveUser tombstones the user, frees their logins and OIDC bindings,
	// unlinks their accounts and ends their memberships.
	RemoveUser(id ident.ID) error
	GetUser(id ident.ID) (User, bool)
	ListUsers() []User

	CreateConnection(c Connection) (Connection, error)
	RenameConnection(id ident.ID, name string) error
	// SetConnectionCred names the credential Jam uses for the connection.
	// Naming it demands it; the config plan checks that a secret store has
	// it (credentials.md#demand-and-supply), not here.
	SetConnectionCred(id ident.ID, cred string) error
	// RemoveConnection tombstones the connection; ErrConnectionInUse while any
	// account belongs to it or a project uses it as its chat service.
	RemoveConnection(id ident.ID) error
	GetConnection(id ident.ID) (Connection, bool)
	ListConnections() []Connection
	// ConnectionOfKind is the live connection named k if any, else the
	// lowest-id live connection of kind k.
	ConnectionOfKind(k string) (Connection, bool)

	// UpsertAccount finds the account by (ConnectionID, ServiceUID), else by
	// (ConnectionID, Handle), and fills in what it learned (a missing uid, a
	// new handle or label); otherwise it creates one. The service uid is
	// authoritative: a handle held by an account with another uid (or claimed
	// by the uid's account) moves to the uid's account, and the stale holder
	// gives it up. Two accounts are never merged.
	UpsertAccount(a Account) (Account, error)
	// LinkAccount links the account to a live user; userID "" unlinks.
	LinkAccount(id, userID ident.ID) error
	GetAccount(id ident.ID) (Account, bool)
	ListAccounts(conn ident.ID) []Account

	// AddMember makes a live user a member of a project (a no-op if already).
	AddMember(project, user ident.ID) error
	// PutMembership adds or replaces a membership, delivery included.
	PutMembership(m Membership) error
	GetMembership(project, user ident.ID) (Membership, bool)
	// RemoveMember ends a membership (ErrMembershipNotFound if there is none).
	RemoveMember(project, user ident.ID) error
	// ListMembers returns a project's member user ids; ListMemberships a
	// user's project ids. Both sorted.
	ListMembers(project ident.ID) []ident.ID
	ListMemberships(user ident.ID) []ident.ID
}

// ImportersFor is the roles, by name, whose sessions may import project's
// (by name or id) books into Jam: its books.importers. A project that isn't
// live has none.
func ImportersFor(store Store, project string) []string {
	p, ok := store.GetProject(project)
	if !ok || p.Status == StatusRemoved {
		return nil
	}
	return p.Books.Importers
}
