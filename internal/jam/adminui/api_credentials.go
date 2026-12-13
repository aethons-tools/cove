package adminui

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// The Credentials page's API (metafore/books/architecture/usage/jam/ui-credentials.md):
// every demanded credential and the store that supplies it, and a write-only
// save to a writable store. No route returns a value, and no log line holds
// one. Saves are live, like credentials themselves: not a branch path.

// CredentialSource is what the Credentials page reads and writes: Jam's
// secret stores and its demanded credentials (serve wires it).
type CredentialSource interface {
	// Stores is the secret stores, in the order Jam asks them.
	Stores() []SecretStore
	// Credentials looks each demanded name, and each name of extra that
	// nothing demands, up in the stores. Never a value.
	Credentials(ctx context.Context, extra []string) []Credential
	// Put adds a version of name to the writable store named store, and
	// returns the version; its error names the credential, never the value.
	Put(ctx context.Context, store, name string, value []byte) (version string, err error)
}

// SecretStore is one secret store, as the page shows it.
type SecretStore struct {
	Name     string
	Kind     string // SecretStoreFile or SecretStoreGCP
	Where    string // the file's path, or the project and the prefix
	Prefix   string // a gcp store's secret-id prefix
	Writable bool   // the console may add versions (a writable gcp store)
	// FileMissing is a file store whose file was not found when it last
	// checked: it is an empty store.
	FileMissing bool
}

// The kinds of secret store.
const (
	SecretStoreFile = "file"
	SecretStoreGCP  = "gcp"
)

// Credential is one credential's lookup: the store that supplies it, or the
// store that failed it, and what names it.
type Credential struct {
	Name       string
	Store      string // the supplying (or failing) store; "" = no store has it
	Failed     bool   // Store failed the lookup
	Version    string
	Updated    time.Time
	SinceStart bool   // a startup consumer holds it: a new version needs a restart
	Exchange   string // the demand's exchange, e.g. "gcp"
	Required   bool   // listed under the serve config's credentials:, which serve needs at startup
	UsedBy     []CredentialUse
}

// The kinds of CredentialUse.
const (
	// UseServe is a serve-config key, such as store-postgres.password-cred
	// (not the credentials: list): the console never writes its name.
	UseServe         = "serve-config"
	UseDestination   = "destination"
	UseRole          = "role" // Name is project/role
	UseConnection    = "connection"
	UseModelSpec     = "model-spec"
	UseAssistantSpec = "assistant-spec"
)

// The credential statuses (CredentialRow.Status).
const (
	credOK      = "ok"
	credMissing = "missing"
	credFailing = "failing"
	credUnused  = "unused"
)

// maxCredentialValue bounds a saved value (ui-credentials.md).
const maxCredentialValue = 64 << 10

// credentialName is a name the console may add: letters, digits, - and _,
// the names a gcp store can hold.
var credentialName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// maxGCPSecretID is the longest gcp secret id (its prefix and the name).
const maxGCPSecretID = 255

// WithCredentials turns on the Credentials page (Config › Credentials) over
// src, and makes the console's credential suggestions its names.
func WithCredentials(src CredentialSource) Option {
	return func(o *options) { o.credentials = src }
}

// credentialPage is the page's source and where it keeps added names.
type credentialPage struct {
	src   CredentialSource
	added jam.AddedCredentialStore
	conds *condition.Tracker
}

// list is every credential row, sorted by name: the demanded ones, the
// ones added from the page, and extra.
func (c credentialPage) list(ctx context.Context, extra ...string) ([]CredentialRow, map[string]SecretStore) {
	stores := map[string]SecretStore{}
	anyWritable := false
	for _, s := range c.src.Stores() {
		stores[s.Name] = s
		anyWritable = anyWritable || s.Writable
	}
	seen := map[string]bool{}
	out := []CredentialRow{}
	for _, cr := range c.src.Credentials(ctx, append(c.added.AddedCredentials(), extra...)) {
		if seen[cr.Name] {
			continue
		}
		seen[cr.Name] = true
		out = append(out, credentialRow(cr, stores, anyWritable))
	}
	slices.SortFunc(out, func(a, b CredentialRow) int { return cmp.Compare(a.Name, b.Name) })
	return out, stores
}

// credentialRow is cr as the page shows it.
func credentialRow(cr Credential, stores map[string]SecretStore, anyWritable bool) CredentialRow {
	row := CredentialRow{Name: cr.Name, Store: cr.Store, Version: cr.Version, SinceStart: cr.SinceStart, Exchange: cr.Exchange, UsedBy: []CredentialUse{}}
	if !cr.Updated.IsZero() {
		row.Updated = cr.Updated.UTC().Format(time.RFC3339)
	}
	serve := false
	for _, u := range cr.UsedBy {
		row.UsedBy = append(row.UsedBy, u)
		serve = serve || u.Kind == UseServe
	}
	switch {
	case cr.Failed:
		row.Status = credFailing
	case cr.Store == "":
		row.Status = credMissing
	case len(cr.UsedBy) == 0 && !cr.Required:
		row.Status = credUnused
	default:
		row.Status = credOK
	}
	switch {
	case serve:
	case cr.Store == "":
		row.Writable = !cr.Failed && anyWritable
	default:
		row.Writable = stores[cr.Store].Writable
	}
	return row
}

// storeRows is the stores as the page shows them, each with its open
// secret-store condition.
func (c credentialPage) storeRows() []CredentialStoreRow {
	out := []CredentialStoreRow{}
	for _, s := range c.src.Stores() {
		row := CredentialStoreRow{Name: s.Name, Kind: s.Kind, Where: s.Where, Writable: s.Writable, FileMissing: s.FileMissing}
		if c.conds != nil {
			if cd, ok := c.conds.Get(condition.Key("secret-store", s.Name)); ok {
				row.Condition = &StoreCondition{Severity: string(cd.Severity), Summary: cd.Summary, Fix: cd.Fix}
			}
		}
		out = append(out, row)
	}
	return out
}

// names is every credential name on the page: the console's credential
// suggestions.
func (c credentialPage) names(ctx context.Context) []string {
	rows, _ := c.list(ctx)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

// apiCredentials mounts the Credentials page's routes.
func apiCredentials(api *http.ServeMux, c credentialPage, log *slog.Logger) {
	api.HandleFunc("GET "+apiPrefix+"credentials", func(w http.ResponseWriter, r *http.Request) {
		rows, _ := c.list(r.Context())
		writeJSON(w, http.StatusOK, CredentialsResponse{Stores: c.storeRows(), Credentials: rows})
	})
	api.HandleFunc("POST "+apiPrefix+"credentials/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		var f CredentialSave
		if !decodeSecret(w, r, &f) {
			return
		}
		value := []byte(f.Value)
		f.Value = ""
		defer clear(value)
		demanded, status, msg := c.check(r.Context(), name, f.Store, value)
		if status != 0 {
			writeAPIError(w, status, apiCode(status), msg)
			return
		}
		version, err := c.src.Put(r.Context(), f.Store, name, value)
		if err != nil {
			log.Warn("ui credential save failed", "operator", jam.OperatorID(r), "name", name, "store", f.Store, "err", err)
			writeAPIError(w, http.StatusBadGateway, "bad_gateway", "store "+f.Store+": "+err.Error())
			return
		}
		log.Info("ui credential saved", "operator", jam.OperatorID(r), "name", name, "store", f.Store, "version", version)
		if !demanded {
			// Kept so the page lists it, as unused, until the config names it.
			if err := c.added.AddCredentialName(name); err != nil {
				log.Error("ui credential name not recorded", "name", name, "err", err)
			}
		}
		writeJSON(w, http.StatusOK, CredentialSaved{Version: version})
	})
}

// check checks a save of name to store (ui-credentials.md): whether a
// lookup names it, and 0, or the status and message that refuse the save.
func (c credentialPage) check(ctx context.Context, name, store string, value []byte) (demanded bool, status int, msg string) {
	switch {
	case len(value) == 0:
		return false, http.StatusBadRequest, "the value is empty"
	case len(value) > maxCredentialValue:
		return false, http.StatusBadRequest, "the value is over 64 KiB"
	case !credentialName.MatchString(name):
		return false, http.StatusBadRequest, "credential " + name + ": a name can have letters, digits, - and _"
	}
	// name is looked up too, so a name nothing demands or added yet still
	// stays in the store that has it.
	rows, stores := c.list(ctx, name)
	s, ok := stores[store]
	if !ok || !s.Writable {
		return false, http.StatusConflict, "store " + store + " isn't writable"
	}
	if s.Kind == SecretStoreGCP && len(s.Prefix)+len(name) > maxGCPSecretID {
		return false, http.StatusBadRequest, "credential " + name + ": the name is too long for store " + store
	}
	i := slices.IndexFunc(rows, func(r CredentialRow) bool { return r.Name == name })
	if i < 0 {
		return false, 0, ""
	}
	row := rows[i]
	demanded = len(row.UsedBy) > 0
	for _, u := range row.UsedBy {
		if u.Kind == UseServe {
			return demanded, http.StatusConflict, "credential " + name + " is named by the serve config (" + u.Name + "): the person who runs the Jam sets it"
		}
	}
	if row.Store != "" && row.Store != store {
		return demanded, http.StatusConflict, "credential " + name + " is supplied by store " + row.Store + ", not " + store
	}
	if !row.Writable {
		return demanded, http.StatusConflict, "credential " + name + " isn't writable"
	}
	return demanded, 0, ""
}

// decodeSecret is decodeJSON for a body holding a secret: its refusal never
// quotes the body.
func decodeSecret(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "bad_request", "send JSON (Content-Type: application/json)")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return false
	}
	return true
}
